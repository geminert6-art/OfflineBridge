package syncplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// UnmarshalJSON rejects duplicate file names and repeated/missing metadata
// fields. The usual JSON map/struct decoder would quietly accept the last
// duplicate, which is unsafe when absence means a deletion on a known path.
func (s *Snapshot) UnmarshalJSON(data []byte) error {
	if len(data) > 12<<20 {
		return fmt.Errorf("%w: wire manifest too large", ErrLimit)
	}
	d := json.NewDecoder(bytes.NewReader(data))
	first, e := d.Token()
	if e != nil || first != json.Delim('{') {
		return fmt.Errorf("%w: manifest must be an object", ErrInvalidManifest)
	}
	out := make(Snapshot)
	for d.More() {
		if len(out) >= MaxFiles {
			return ErrLimit
		}
		key, e := d.Token()
		if e != nil {
			return e
		}
		p, ok := key.(string)
		if !ok {
			return ErrInvalidManifest
		}
		if _, dup := out[p]; dup {
			return fmt.Errorf("%w: duplicate path", ErrInvalidManifest)
		}
		obj, e := d.Token()
		if e != nil || obj != json.Delim('{') {
			return ErrInvalidManifest
		}
		mask := byte(0)
		var f File
		for d.More() {
			key, e := d.Token()
			if e != nil {
				return e
			}
			var bit byte
			switch key {
			case "path":
				bit = 1
				e = d.Decode(&f.Path)
			case "size":
				bit = 2
				var n *int64
				e = d.Decode(&n)
				if e == nil && n == nil {
					return ErrInvalidManifest
				}
				if e == nil {
					f.Size = *n
				}
			case "sha256":
				bit = 4
				e = d.Decode(&f.SHA256)
			default:
				return ErrInvalidManifest
			}
			if e != nil {
				return e
			}
			if mask&bit != 0 {
				return fmt.Errorf("%w: duplicate file metadata", ErrInvalidManifest)
			}
			mask |= bit
		}
		if end, e := d.Token(); e != nil || end != json.Delim('}') || mask != 7 {
			return ErrInvalidManifest
		}
		out[p] = f
	}
	if end, e := d.Token(); e != nil || end != json.Delim('}') {
		return ErrInvalidManifest
	}
	if e = d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return ErrInvalidManifest
	}
	if e = Validate(out); e != nil {
		return e
	}
	*s = out
	return nil
}
