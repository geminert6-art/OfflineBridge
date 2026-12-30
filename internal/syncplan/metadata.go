package syncplan

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"slices"
)

var ErrMetadataHintUnavailable = errors.New("filesystem cannot provide a stable metadata-only idle hint")

type metadataRow struct {
	path string
	// size, mode, high-resolution mtime, native stable object identity and
	// extra birth/change stamps if the filesystem makes them available.
	fields [9]uint64
}

// MetadataFingerprintBound is a negative scheduler hint, NOT a content
// digest, snapshot or basis for Plan/Common. It shares the safe complete-tree
// traversal and budgets with the real content scanner, but reads zero file
// bodies. Repeated stable stat metadata cannot prove content equality; the
// caller still needs periodic, forced and pre-effect full SHA-256 scans.
func MetadataFingerprintBound(ctx context.Context, path, rootID string, exclusions ...ExclusionSet) (string, error) {
	if ctx == nil || rootID == "" || len(exclusions) > 1 {
		return "", ErrMetadataHintUnavailable
	}
	if e := ctx.Err(); e != nil {
		return "", e
	}
	var filter ExclusionSet
	if len(exclusions) == 1 {
		filter = exclusions[0]
	}
	root, e := openSelectedBound(path, rootID)
	if e != nil {
		return "", e
	}
	defer root.Close()
	rows := make([]metadataRow, 0, 128)
	totalNameBytes := 0
	scan := scanner{ctx: ctx, options: ScanOptions{Exclusions: filter}, observe: func(parent *os.Root, dir *os.File, name, relative string, st fs.FileInfo) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		totalNameBytes += len(relative)
		if totalNameBytes > 2*MaxManifestPathBytes {
			return ErrLimit
		}
		native, e := metadataIdentity(parent, dir, name, st)
		if e != nil {
			return e
		}
		row := metadataRow{path: relative}
		row.fields[0] = uint64(st.Size())
		row.fields[1] = uint64(st.Mode())
		row.fields[2] = uint64(st.ModTime().Unix())
		row.fields[3] = uint64(st.ModTime().Nanosecond())
		copy(row.fields[4:], native[:])
		rows = append(rows, row)
		return nil
	}}
	if e = scan.dir(root, ""); e != nil {
		return "", e
	}
	if e = confirmSelected(path, rootID, root); e != nil {
		return "", e
	}
	if e = ctx.Err(); e != nil {
		return "", e
	}
	slices.SortFunc(rows, func(a, b metadataRow) int {
		if a.path < b.path {
			return -1
		}
		if a.path > b.path {
			return 1
		}
		return 0
	})
	// Length-prefixed path + fixed-width integers are unambiguous, including
	// arbitrary allowed Unicode. User path strings never leave this device.
	h := sha256.New()
	h.Write([]byte("OfflineBridge local stat hint v1\x00"))
	h.Write([]byte(rootID))
	h.Write([]byte{0})
	h.Write([]byte(filter.Digest()))
	h.Write([]byte{0})
	var fields [9 * 8]byte
	var l [4]byte
	for _, row := range rows {
		if e = ctx.Err(); e != nil {
			return "", e
		}
		binary.BigEndian.PutUint32(l[:], uint32(len(row.path)))
		h.Write(l[:])
		h.Write([]byte(row.path))
		for j, v := range row.fields {
			binary.BigEndian.PutUint64(fields[j*8:], v)
		}
		h.Write(fields[:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
