//go:build darwin && !ios

// Package applepath checks local macOS desktop directory grants. iOS uses
// native app-private roots; untrusted peer paths never enter this API.
package applepath

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var errPath = errors.New("select a real, existing folder without symbolic links")

// macOS exposes system temporary directories through /var or /tmp. Admit
// only these fixed root-owned aliases, with exactly their expected targets,
// not a general EvalSymlinks shortcut. All other components must be real.
func systemPath(path string) (string, error) {
	if !filepath.IsAbs(path) || len(path) > 8192 {
		return "", errPath
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", errPath
		}
	}
	p := filepath.Clean(path)
	for _, base := range []string{"var", "tmp"} {
		prefix := "/" + base
		if p != prefix && !strings.HasPrefix(p, prefix+"/") {
			continue
		}
		i, err := os.Lstat(prefix)
		if err != nil {
			return "", err
		}
		if i.Mode()&os.ModeSymlink == 0 {
			return p, nil
		}
		st, ok := i.Sys().(*syscall.Stat_t)
		to, err := os.Readlink(prefix)
		if !ok || st.Uid != 0 || err != nil || to != "private/"+base && to != "/private/"+base {
			return "", errPath
		}
		return "/private" + p, nil
	}
	return p, nil
}

func walk(path string, match fs.FileInfo) (*os.Root, string, bool, error) {
	p, err := systemPath(path)
	if err != nil {
		return nil, "", false, err
	}
	r, err := os.OpenRoot("/")
	if err != nil {
		return nil, "", false, err
	}
	found := false
	for _, part := range strings.Split(p, "/") {
		if part == "" {
			continue
		}
		i, e := r.Lstat(part)
		if e != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
			r.Close()
			if e != nil {
				return nil, "", false, e
			}
			return nil, "", false, errPath
		}
		sub, e := r.OpenRoot(part)
		if e != nil {
			r.Close()
			return nil, "", false, e
		}
		here, e := sub.Stat(".")
		named, re := r.Lstat(part)
		r.Close()
		if e != nil || re != nil || !here.IsDir() || !named.IsDir() || named.Mode()&os.ModeSymlink != 0 || !os.SameFile(i, here) || !os.SameFile(here, named) {
			sub.Close()
			return nil, "", false, errPath
		}
		if match != nil && os.SameFile(match, here) {
			found = true
		}
		r = sub
	}
	return r, p, found, nil
}
func Open(path string) (*os.Root, string, error) { r, p, _, e := walk(path, nil); return r, p, e }

func Same(a, b string) bool {
	r, _, e := Open(a)
	if e != nil {
		return false
	}
	defer r.Close()
	s, _, e := Open(b)
	if e != nil {
		return false
	}
	defer s.Close()
	ri, e := r.Stat(".")
	si, se := s.Stat(".")
	return e == nil && se == nil && os.SameFile(ri, si)
}

// Contains is used only for denying overlapping grants. A case/Unicode
// alias is matched by object identity, not guessed by lowercasing paths.
// Fail closed whenever the kernel cannot identify an ancestry component.
func Contains(parent, child string) bool {
	p, _, err := Open(parent)
	if err != nil {
		return true
	}
	defer p.Close()
	info, err := p.Stat(".")
	if err != nil {
		return true
	}
	if filepath.Clean(parent) == "/" {
		return true
	}
	c, _, found, err := walk(child, info)
	if err != nil {
		return true
	}
	c.Close()
	return found
}
