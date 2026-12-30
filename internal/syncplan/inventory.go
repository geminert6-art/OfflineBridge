package syncplan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

type HistoryPath struct {
	Path      string `json:"path"`
	Versions  int    `json:"versions"`
	Unsettled int    `json:"unsettled"`
	// Sum of independently frozen previous-file lengths, not physical usage.
	PreviousBytes int64     `json:"previousBytes"`
	Newest        time.Time `json:"newest"`
}
type HistoryPage struct {
	Paths     []HistoryPath `json:"paths"`
	Total     int           `json:"total"`
	More      bool          `json:"more"`
	NextAfter string        `json:"nextAfter,omitempty"`
	// Unportable, unreadable, malformed or linked entries were not traversed.
	Skipped int `json:"skipped"`
}

// HistoryPathsBound is a local directory inventory; it never sends names to a
// peer or opens normal document bytes. Only valid, same-directory private
// journals are summarized. Restoring remains a separate verified action.
func HistoryPathsBound(ctx context.Context, selected, rootID, query, after string, limit int) (HistoryPage, error) {
	blank := HistoryPage{Paths: []HistoryPath{}}
	if ctx == nil {
		return blank, errors.New("syncplan: nil history context")
	}
	if len(query) > 256 || len(after) > MaxPathBytes || limit < 0 {
		return blank, errors.New("invalid history search/page")
	}
	if after != "" {
		if e := ValidatePath(after); e != nil {
			return blank, e
		}
	}
	if limit == 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if e := ctx.Err(); e != nil {
		return blank, e
	}
	r, e := openSelectedBound(selected, rootID)
	if e != nil {
		return blank, e
	}
	defer r.Close()
	needle := strings.ToLower(strings.TrimSpace(query))
	all := map[string]HistoryPath{}
	shape := shapeNode{}
	seen, skipped := 0, 0
	var walk func(*os.Root, string) error
	walk = func(parent *os.Root, rel string) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		dir, e := parent.Open(".")
		if e != nil {
			return e
		}
		defer dir.Close()
		for {
			entries, er := dir.ReadDir(128)
			for _, de := range entries {
				if e = ctx.Err(); e != nil {
					return e
				}
				seen++
				if seen > MaxTreeEntries {
					return fmt.Errorf("%w: history directory-entry budget", ErrLimit)
				}
				name := de.Name()
				relative := name
				if rel != "" {
					relative = rel + "/" + name
				}
				if reservedInternal(name) {
					const prefix = ".offlinebridge-receipt-"
					const suffix = ".json"
					if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
						continue
					}
					id := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
					if !validID(id) {
						skipped++
						continue
					}
					rec, e := readRecord(parent, id)
					if e != nil {
						skipped++
						continue
					}
					expectedDir := path.Dir(rec.Path)
					if expectedDir == "." {
						expectedDir = ""
					}
					if expectedDir != rel {
						skipped++
						continue
					}
					if needle != "" && !strings.Contains(strings.ToLower(rec.Path), needle) {
						continue
					}
					item, ok := all[rec.Path]
					if !ok {
						if len(all) >= MaxFiles {
							return ErrLimit
						}
						if e = shape.add(rec.Path); e != nil {
							return e
						}
						item.Path = rec.Path
					}
					v := visibleVersion(parent, rec)
					item.Versions++
					if !v.Committed && !v.Recovered {
						item.Unsettled++
					}
					item.PreviousBytes += v.StoredBytes
					if rec.CreatedAt.After(item.Newest) {
						item.Newest = rec.CreatedAt
					}
					all[rec.Path] = item
					continue
				}
				if e := ValidatePath(relative); e != nil {
					skipped++
					continue
				}
				st, e := parent.Lstat(name)
				if e != nil {
					if errors.Is(e, fs.ErrPermission) {
						skipped++
						continue
					}
					return e
				}
				if safeFileInfo(st) {
					continue
				}
				if !safeDirInfo(st) {
					skipped++
					continue
				}
				child, e := openSub(parent, name, st)
				if e != nil {
					if errors.Is(e, fs.ErrPermission) {
						skipped++
						continue
					}
					return e
				}
				e = walk(child, relative)
				ce := child.Close()
				if e != nil {
					if errors.Is(e, fs.ErrPermission) {
						skipped++
						continue
					}
					return e
				}
				if ce != nil {
					return ce
				}
				after, e := parent.Lstat(name)
				if e != nil {
					return e
				}
				if !safeDirInfo(after) || !os.SameFile(st, after) {
					return ErrChanged
				}
			}
			if errors.Is(er, io.EOF) {
				break
			}
			if er != nil {
				return er
			}
		}
		return nil
	}
	if e = walk(r, ""); e != nil {
		return blank, e
	}
	// A replaced selected path never gains access through a stale folder grant.
	again, e := openSelectedBound(selected, rootID)
	if e != nil {
		return blank, e
	}
	defer again.Close()
	a, e := r.Stat(".")
	if e != nil {
		return blank, e
	}
	b, e := again.Stat(".")
	if e != nil {
		return blank, e
	}
	if !os.SameFile(a, b) {
		return blank, ErrGrantReplaced
	}
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	start := sort.Search(len(names), func(i int) bool { return names[i] > after })
	page := HistoryPage{Paths: []HistoryPath{}, Total: len(names), Skipped: skipped}
	end := min(start+limit, len(names))
	for _, name := range names[start:end] {
		page.Paths = append(page.Paths, all[name])
	}
	if end < len(names) {
		page.More = true
		page.NextAfter = names[end-1]
	}
	return page, nil
}
