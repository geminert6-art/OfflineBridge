// Package syncplan computes side-effect-free three-way previews for a pair of
// explicitly authorized folders. Plan never changes a file or touches a network.
package syncplan

import "errors"

const (
	// These limits bound work on both local trees and untrusted peer manifests.
	MaxFiles                   = 16384
	MaxTreeEntries             = 65536
	MaxPathBytes               = 1024
	MaxComponentBytes          = 240
	MaxDepth                   = 32
	MaxManifestPathBytes       = 4 << 20
	MaxFileSize          int64 = 64 << 30
	MaxTreeSize          int64 = 16 << 40
	MaxCheckpointBytes   int64 = 16 << 20
	CheckpointVersion          = 1
)

var (
	ErrUnsafePath      = errors.New("unsafe or nonportable synchronization path")
	ErrCollision       = errors.New("ambiguous path: case or file/folder collision")
	ErrLimit           = errors.New("synchronization limit exceeded")
	ErrInvalidManifest = errors.New("invalid synchronization manifest")
	ErrSpecialFile     = errors.New("links, reparse points and special files are not synchronized")
	ErrChanged         = errors.New("folder or file changed during scan; preview again")
	ErrCheckpoint      = errors.New("invalid synchronization checkpoint")
)

// File describes regular file content. Paths are slash-separated even on
// Windows; hashes are lowercase SHA-256 hex. Timestamps are never identity.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Snapshot is a complete, validated scan. Every key must equal File.Path.
// A partial listing must never be substituted for a Snapshot. Missing keys are
// semantically meaningful once a common baseline exists.
type Snapshot map[string]File

// Side names in an Action are relative to the caller that computed the plan.
const (
	Local              = "local"
	Remote             = "remote"
	KindSend           = "send"
	KindReceive        = "receive"
	KindConflict       = "conflict"
	KindReviewDelete   = "review-delete"
	KindDeleteConflict = "delete-conflict"
)

// Action is a preview; it grants no write, overwrite, or delete permission.
// Before, Local and Remote contain the exact content preconditions for a later
// apply. A nil pointer means absent. For review-only actions TargetPath is
// empty so a caller cannot mistake a preview for a write instruction.
type Action struct {
	Kind       string `json:"kind"`
	Path       string `json:"path"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	TargetPath string `json:"targetPath,omitempty"`
	Reason     string `json:"reason"`
	Bytes      int64  `json:"bytes"`
	Before     *File  `json:"before,omitempty"`
	Local      *File  `json:"local,omitempty"`
	Remote     *File  `json:"remote,omitempty"`
}

// Summary reports full changed-file payload bytes. This is file-granular
// incremental sync, not block-level differencing inside a changed file.
type Summary struct {
	Sends         int   `json:"sends"`
	Receives      int   `json:"receives"`
	Conflicts     int   `json:"conflicts"`
	DeleteReviews int   `json:"deleteReviews"`
	SendBytes     int64 `json:"sendBytes"`
	ReceiveBytes  int64 `json:"receiveBytes"`
}

func Summarize(actions []Action) (s Summary) {
	for _, a := range actions {
		switch a.Kind {
		case KindSend:
			s.Sends++
			s.SendBytes += a.Bytes
		case KindReceive:
			s.Receives++
			s.ReceiveBytes += a.Bytes
		case KindConflict, KindDeleteConflict:
			s.Conflicts++
		case KindReviewDelete:
			s.DeleteReviews++
		}
	}
	return s
}
