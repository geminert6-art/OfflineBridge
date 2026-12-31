package syncplan

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// The digest detects accidental truncation/corruption. It is not an
// authentication mechanism: checkpoint files belong in app-private state,
// never in the peer's shared folder.
type checkpoint struct {
	Version   int    `json:"version"`
	Algorithm string `json:"algorithm"`
	Digest    string `json:"digest"`
	Files     []File `json:"files"`
}

func sortedFiles(s Snapshot) []File {
	files := make([]File, 0, len(s))
	for _, f := range s {
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files
}

func digest(files []File) string {
	h := sha256.New()
	_, _ = h.Write([]byte("OfflineBridge common baseline v1\x00"))
	var n [8]byte
	for _, f := range files {
		binary.BigEndian.PutUint64(n[:], uint64(len(f.Path)))
		_, _ = h.Write(n[:])
		_, _ = io.WriteString(h, f.Path)
		binary.BigEndian.PutUint64(n[:], uint64(f.Size))
		_, _ = h.Write(n[:])
		_, _ = io.WriteString(h, f.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Fingerprint returns a deterministic, content-based ID for a complete
// snapshot; it is independent of filesystem timestamps and map insertion order.
func Fingerprint(s Snapshot) (string, error) {
	if e := Validate(s); e != nil {
		return "", e
	}
	return digest(sortedFiles(s)), nil
}

// LoadCheckpoint returns an empty baseline if the named checkpoint does not
// exist (first-run semantics). A malformed/corrupt existing checkpoint always
// returns an error instead of silently enabling first-run behavior.
func LoadCheckpoint(path string) (Snapshot, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: empty filename", ErrCheckpoint)
	}
	data, exists, e := readCheckpointData(path)
	if e != nil {
		return nil, e
	}
	if !exists {
		return Snapshot{}, nil
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var c checkpoint
	if e = d.Decode(&c); e != nil {
		return nil, fmt.Errorf("%w: %v", ErrCheckpoint, e)
	}
	if e = d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return nil, fmt.Errorf("%w: trailing data", ErrCheckpoint)
	}
	if c.Version != CheckpointVersion || c.Algorithm != "sha256" || c.Files == nil || !validHash(c.Digest) || len(c.Files) > MaxFiles {
		return nil, fmt.Errorf("%w: unsupported version, structure or bounds", ErrCheckpoint)
	}
	out := make(Snapshot, len(c.Files))
	prev := ""
	for _, f := range c.Files {
		if prev >= f.Path {
			return nil, fmt.Errorf("%w: duplicate or unsorted path %q", ErrCheckpoint, f.Path)
		}
		prev = f.Path
		out[f.Path] = f
	}
	if e = Validate(out); e != nil {
		return nil, fmt.Errorf("%w: %w", ErrCheckpoint, e)
	}
	if c.Digest != digest(c.Files) {
		return nil, fmt.Errorf("%w: digest mismatch", ErrCheckpoint)
	}
	return out, nil
}

// Release the read lock as soon as the complete bytes are read and the file
// closed, so JSON decoding never blocks a checkpoint replacement on Windows.
func readCheckpointData(path string) (data []byte, exists bool, err error) {
	unlock := lockCheckpointRead()
	defer unlock()
	var previous error
	err = retryCheckpointIO(func() error {
		var readErr error
		data, exists, readErr = readCheckpointOnce(path)
		if readErr == nil && !exists && previous != nil {
			// A denied read followed by disappearance is ambiguous, not a
			// proven first run. Never silently discard the common baseline.
			return fmt.Errorf("%w: checkpoint disappeared while retrying read: %v", ErrCheckpoint, previous)
		}
		previous = readErr
		return readErr
	})
	return data, exists, err
}

func readCheckpointOnce(path string) ([]byte, bool, error) {
	before, e := os.Lstat(path)
	if errors.Is(e, fs.ErrNotExist) {
		return nil, false, nil
	}
	if e != nil {
		return nil, false, fmt.Errorf("inspect checkpoint for reading: %w", e)
	}
	if !safeFileInfo(before) || before.Size() > MaxCheckpointBytes {
		return nil, false, fmt.Errorf("%w: invalid file or size", ErrCheckpoint)
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, false, fmt.Errorf("open checkpoint for reading: %w", e)
	}
	defer f.Close()
	got, e := f.Stat()
	if e != nil {
		return nil, false, fmt.Errorf("stat checkpoint for reading: %w", e)
	}
	if !safeFileInfo(got) || !os.SameFile(before, got) {
		return nil, false, fmt.Errorf("%w: changed file", ErrCheckpoint)
	}
	data, e := io.ReadAll(io.LimitReader(f, MaxCheckpointBytes+1))
	if e != nil {
		return nil, false, fmt.Errorf("read checkpoint bytes: %w", e)
	}
	if int64(len(data)) > MaxCheckpointBytes {
		return nil, false, fmt.Errorf("%w: size", ErrCheckpoint)
	}
	return data, true, nil
}

// SaveCheckpoint publishes a validated common baseline to app-private state.
// The old baseline is never truncated in place: sync a sibling temp file,
// replace on the same volume, then synchronize the parent where supported.
// The caller owns per-share coordination; concurrent saves are whole but the
// last replacing writer wins. Do not accept this filename from a peer.
func SaveCheckpoint(path string, s Snapshot) error {
	if path == "" {
		return fmt.Errorf("%w: empty filename", ErrCheckpoint)
	}
	if err := Validate(s); err != nil {
		return err
	}
	files := sortedFiles(s)
	c := checkpoint{Version: CheckpointVersion, Algorithm: "sha256", Digest: digest(files), Files: files}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if e := enc.Encode(c); e != nil {
		return e
	}
	if int64(b.Len()) > MaxCheckpointBytes {
		return fmt.Errorf("%w: checkpoint size", ErrLimit)
	}
	dir := filepath.Dir(path)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	tmp, e := os.CreateTemp(dir, ".offlinebridge-baseline-*.tmp")
	if e != nil {
		return e
	}
	name := tmp.Name()
	defer func() { _ = tmp.Close(); _ = os.Remove(name) }()
	if _, e = tmp.Write(b.Bytes()); e != nil {
		return e
	}
	if e = tmp.Sync(); e != nil {
		return e
	}
	if e = tmp.Close(); e != nil {
		return e
	}
	// The directory is trusted app-private state. Rename the entry itself,
	// not the contents of a destination that might have been swapped.
	unlock := lockCheckpointWrite()
	defer unlock()
	if e = retryCheckpointIO(func() error {
		// Revalidate the destination immediately before every retry. A delay
		// due to a transient denied access must not bypass the safety guard.
		if st, err := os.Lstat(path); err == nil && !safeFileInfo(st) {
			return fmt.Errorf("%w: refusing link or non-file destination", ErrCheckpoint)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("inspect checkpoint destination: %w", err)
		}
		if err := replaceCheckpoint(name, path); err != nil {
			return fmt.Errorf("replace checkpoint: %w", err)
		}
		return nil
	}); e != nil {
		return e
	}
	return syncDirectory(dir)
}
