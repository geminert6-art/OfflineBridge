// Package transfer implements OfflineBridge's receiver-owned transfer inbox.
// It does not authenticate the transport. Callers MUST supply its authenticated
// peer ID, never an identity from JSON, for every peer-facing operation.
package transfer

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	MaxFiles               = 512
	MaxChunkSize     int64 = 4 << 20
	MaxFileSize      int64 = 64 << 30
	MaxOfferSize     int64 = 128 << 30
	MaxActive              = 32
	MaxActivePerPeer       = 8
	MaxHistory             = 192
	// Pinned receipts are protected by the local review/apply workflow,
	// not by sender preference. A separate cap avoids unbounded metadata.
	MaxPinnedReceipts = 32
	MaxRecords        = MaxHistory + MaxActive + MaxPinnedReceipts
	// Conservative reserved metadata, not process RSS. Budget includes each
	// manifest's potential journal/receipt growth and live map overhead.
	MaxUnpinnedMetadataBytes int64 = 24 << 20
	MaxTotalMetadataBytes    int64 = 64 << 20
	maxMetadataBytes               = 2 << 20
	maxManifestTextBytes           = 256 << 10

	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusCompleted = "completed"
	StatusRejected  = "rejected"
	StatusCancelled = "cancelled"
)

var (
	ErrInvalid       = errors.New("invalid transfer request")
	ErrNotFound      = errors.New("offer not found")
	ErrUnauthorized  = errors.New("offer not available to this peer")
	ErrState         = errors.New("offer is not in the required state")
	ErrOffset        = errors.New("chunk offset differs from committed offset")
	ErrIntegrity     = errors.New("file integrity check failed")
	ErrUnsafe        = errors.New("unsafe path or file type")
	ErrCapacity      = errors.New("transfer capacity exceeded")
	ErrStorage       = errors.New("storage unavailable")
	ErrAtomicPublish = errors.New("filesystem does not support safe no-overwrite publication")
)

type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Progress struct {
	Offset        int64  `json:"offset"`
	Done          bool   `json:"done"`
	PublishedPath string `json:"publishedPath,omitempty"`
}
type Offer struct {
	ID        string              `json:"id"`
	PeerID    string              `json:"peerId"`
	Status    string              `json:"status"`
	Files     []File              `json:"files"`
	Progress  map[string]Progress `json:"progress"`
	CreatedAt time.Time           `json:"createdAt"`
	UpdatedAt time.Time           `json:"updatedAt"`
}

func (o Offer) clone() Offer {
	o.Files = append([]File(nil), o.Files...)
	p := make(map[string]Progress, len(o.Progress))
	for k, v := range o.Progress {
		p[k] = v
	}
	o.Progress = p
	return o
}
func terminal(status string) bool {
	return status == StatusCompleted || status == StatusRejected || status == StatusCancelled
}

func peerOK(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
func lowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// ValidatePath rejects ambiguous Windows and POSIX names before they ever reach
// a filesystem operation. Paths on the wire are always slash-separated.
func ValidatePath(name string) error {
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || path.Clean(name) != name {
		return fmt.Errorf("%w: expected a clean relative path", ErrUnsafe)
	}
	parts := strings.Split(name, "/")
	if len(parts) > 32 {
		return fmt.Errorf("%w: too many path components", ErrUnsafe)
	}
	for _, s := range parts {
		if s == "" || s == "." || s == ".." || len(s) > 240 || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.ContainsAny(s, `<>:"\|?*`) {
			return fmt.Errorf("%w: ambiguous component", ErrUnsafe)
		}
		for _, r := range s {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' || r == 0xfffd {
				return fmt.Errorf("%w: hidden or invalid character", ErrUnsafe)
			}
		}
		up := strings.ToUpper(strings.TrimRight(strings.SplitN(s, ".", 2)[0], " "))
		if up == "CON" || up == "PRN" || up == "AUX" || up == "NUL" || up == "CONIN$" || up == "CONOUT$" || up == "CLOCK$" {
			return fmt.Errorf("%w: reserved device name", ErrUnsafe)
		}
		if len(up) > 3 && (strings.HasPrefix(up, "COM") || strings.HasPrefix(up, "LPT")) && strings.Contains("|0|1|2|3|4|5|6|7|8|9|¹|²|³|", "|"+up[3:]+"|") {
			return fmt.Errorf("%w: reserved device name", ErrUnsafe)
		}
		lo := strings.ToLower(s)
		if lo == ".offlinebridge" || (strings.HasPrefix(lo, ".offlinebridge-") || strings.HasPrefix(lo, ".offlinebridge.")) {
			return fmt.Errorf("%w: private application name", ErrUnsafe)
		}
	}
	return nil
}

// foldKey models case/normalization aliasing without rewriting user filenames.
func foldKey(s string) string {
	return norm.NFC.String(strings.Map(func(r rune) rune {
		min := r
		for n := unicode.SimpleFold(r); n != r; n = unicode.SimpleFold(n) {
			if n < min {
				min = n
			}
		}
		return min
	}, norm.NFC.String(s)))
}

// ValidateManifest returns normalized hash text in a new slice; peer-provided
// paths are never rewritten to silently mean a different destination.
func ValidateManifest(files []File) ([]File, error) {
	if len(files) == 0 || len(files) > MaxFiles {
		return nil, fmt.Errorf("%w: expected 1..%d files", ErrInvalid, MaxFiles)
	}
	type node struct {
		name   string
		isFile bool
	}
	tree := make(map[string]node)
	out := make([]File, 0, len(files))
	var total int64
	textBytes := 0
	for _, f := range files {
		if err := ValidatePath(f.Path); err != nil {
			return nil, err
		}
		f.SHA256 = strings.ToLower(f.SHA256)
		if !lowerHex(f.SHA256, 64) || f.Size == 0 && f.SHA256 != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" || f.Size < 0 || f.Size > MaxFileSize || f.Size > MaxOfferSize-total {
			return nil, fmt.Errorf("%w: invalid size or SHA-256", ErrInvalid)
		}
		total += f.Size
		textBytes += len(f.Path) + len(f.SHA256)
		if textBytes > maxManifestTextBytes {
			return nil, fmt.Errorf("%w: manifest text limit", ErrCapacity)
		}
		prefix := ""
		comps := strings.Split(f.Path, "/")
		for i, c := range comps {
			if prefix != "" {
				prefix += "/"
			}
			prefix += c
			key := foldKey(prefix)
			file := i == len(comps)-1
			if prev, ok := tree[key]; ok {
				if file || prev.isFile || prev.name != prefix {
					return nil, fmt.Errorf("%w: duplicate or conflicting paths", ErrInvalid)
				}
			} else {
				tree[key] = node{prefix, file}
			}
		}
		out = append(out, f)
	}
	return out, nil
}
