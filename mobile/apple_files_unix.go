//go:build ios || darwin || (linux && !android)

package mobile

// Only the native iOS shell exposes these helpers. The portable part also
// builds on Darwin and Linux so their filesystem invariants can be exercised
// with real file descriptors before the simulator and device runs.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
	"offlinebridge/internal/syncplan"
)

const (
	appleMirror      = "AppleSync"
	appleStaging     = "AppleStaging"
	appleExports     = "AppleExports"
	appleCopyReserve = 128 << 20
	activeCopyLimit  = 16
)

var (
	errAppleEntry     = errors.New("selected private entry is unsafe, unavailable or changed")
	errAppleCollision = errors.New("a file already uses that name; nothing was replaced")
	errAppleSpace     = errors.New("not enough free space to make a verified copy")
)

func hexID(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func importStageName(s string) bool {
	const prefix, suffix = ".offlinebridge-import-", ".part"
	return strings.HasPrefix(s, prefix) && strings.HasSuffix(s, suffix) &&
		hexID(strings.TrimSuffix(strings.TrimPrefix(s, prefix), suffix))
}

func openAppleAt(dir *os.File, component string, flags int, mode uint32) (*os.File, error) {
	// All lookups are relative to a held parent. Reject any embedded separator,
	// even if this helper is accidentally reused without the path validator.
	if component == "" || component == "." || component == ".." || strings.ContainsAny(component, "/\\\x00") {
		return nil, errAppleEntry
	}
	fd, err := unix.Openat(int(dir.Fd()), component, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), component), nil
}

func openAppleRoot(stateDir, child string) (*os.File, error) {
	if !filepath.IsAbs(stateDir) || filepath.Clean(stateDir) != stateDir || filepath.Dir(stateDir) == stateDir {
		return nil, errAppleEntry
	}
	fd, err := unix.Open(stateDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	priv := os.NewFile(uintptr(fd), stateDir)
	defer priv.Close()
	return openAppleAt(priv, child, unix.O_RDONLY|unix.O_DIRECTORY, 0)
}

func selectedParent(stateDir, child, relative string) (*os.File, string, error) {
	return selectedAppleParent(stateDir, child, relative, false)
}

func selectedAppleParent(stateDir, child, relative string, publishing bool) (*os.File, string, error) {
	if err := syncplan.ValidatePath(relative); err != nil {
		return nil, "", err
	}
	f, err := openAppleRoot(stateDir, child)
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(relative, "/")
	for _, part := range parts[:len(parts)-1] {
		if publishing {
			if e := checkAppleSiblings(f, part, true, syncplan.MaxTreeEntries); e != nil {
				f.Close()
				return nil, "", e
			}
		}
		next, e := openAppleAt(f, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		f.Close()
		if e != nil {
			return nil, "", e
		}
		f = next
	}
	return f, parts[len(parts)-1], nil
}

func appleRegular(dir *os.File, leaf string) (*os.File, unix.Stat_t, error) {
	var stat unix.Stat_t
	// O_NONBLOCK avoids hanging if a provider supplied a FIFO instead.
	file, err := openAppleAt(dir, leaf, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, stat, err
	}
	err = unix.Fstat(int(file.Fd()), &stat)
	if err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Size < 0 || stat.Size > syncplan.MaxFileSize {
		file.Close()
		return nil, stat, errAppleEntry
	}
	return file, stat, nil
}

func sameBytes(a, b *unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim && b.Nlink == 1 && b.Mode&unix.S_IFMT == unix.S_IFREG
}

func stillNamed(dir *os.File, name string, before *unix.Stat_t) bool {
	var stat unix.Stat_t
	return unix.Fstatat(int(dir.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW) == nil && sameBytes(before, &stat)
}

// Under the exclusive native mirror gate, enumerate bounded batches from the
// held directory. Exact names, case variants, NFC equivalents and file/folder
// aliases all block a new publication regardless of filesystem sensitivity.
// Ancestors must be spelled exactly and must not coexist with an alias. A
// kernel no-replace operation still protects the exact destination at rename.
func checkAppleSiblings(dir *os.File, want string, existingParent bool, limit int) error {
	key := syncplan.PortableNameKey(want)
	count := 0
	exact := false
	for {
		names, err := dir.Readdirnames(128)
		for _, got := range names {
			count++
			if count > limit || (!existingParent && count == limit) {
				return syncplan.ErrLimit
			}
			if got == want {
				exact = true
			}
			if syncplan.PortableNameKey(got) == key && (!existingParent || got != want) {
				return errAppleCollision
			}
		}
		if err == io.EOF {
			if existingParent && !exact {
				return errAppleEntry
			}
			// Reject aliases recognized only by the filesystem in addition to
			// portability collisions (actual rename still never replaces).
			if !existingParent {
				var st unix.Stat_t
				err = unix.Fstatat(int(dir.Fd()), want, &st, unix.AT_SYMLINK_NOFOLLOW)
				if err == nil {
					return errAppleCollision
				}
				if !errors.Is(err, unix.ENOENT) {
					return err
				}
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// The only import source is a staged file created by the local Files picker.
// Move it atomically to an *absent* leaf; never implement this as stat+rename.
func publishApplePrivate(dir, stageBase, kind, relative string) error {
	if kind != "mirror" || !importStageName(stageBase) {
		return errAppleEntry
	}
	stage, err := openAppleRoot(dir, appleStaging)
	if err != nil {
		return err
	}
	defer stage.Close()
	p, leaf, err := selectedAppleParent(dir, appleMirror, relative, true)
	if err != nil {
		return err
	}
	defer p.Close()
	src, before, err := appleRegular(stage, stageBase)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := checkAppleSiblings(p, leaf, false, syncplan.MaxTreeEntries); err != nil {
		return err
	}
	if !stillNamed(stage, stageBase, &before) {
		return errAppleEntry
	}
	if e := moveAppleExclusive(stage, stageBase, p, leaf); e != nil {
		if errors.Is(e, unix.EEXIST) || errors.Is(e, unix.ENOTEMPTY) {
			return errAppleCollision
		}
		return e
	}
	// A rename changes ctime. Verify the new name identifies the held file.
	var after, pinned unix.Stat_t
	if unix.Fstatat(int(p.Fd()), leaf, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || unix.Fstat(int(src.Fd()), &pinned) != nil ||
		!sameBytes(&pinned, &after) || before.Dev != pinned.Dev || before.Ino != pinned.Ino || before.Size != pinned.Size || before.Mtim != pinned.Mtim {
		return errAppleEntry
	}
	// If durability confirmation fails, do not unlink the newly published file.
	if err = p.Sync(); err != nil {
		return err
	}
	return stage.Sync()
}

// privateAppleCopies stores capabilities for copies created by the current
// process, never an arbitrary path supplied by the document provider.
var privateAppleCopies = struct {
	sync.Mutex
	active int
	live   map[string]*appleCopy
}{live: make(map[string]*appleCopy)}

type appleCopy struct {
	root, folder, file *os.File
	bucket, leaf       string
}

// remove unlinks only the exact held copy and its process-created directory.
func (c *appleCopy) remove() error {
	var s, dst, held, id unix.Stat_t
	if err := unix.Fstat(int(c.file.Fd()), &id); err != nil {
		return err
	}
	if err := unix.Fstatat(int(c.folder.Fd()), c.leaf, &s, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if id.Dev != s.Dev || id.Ino != s.Ino || s.Nlink != 1 || s.Mode&unix.S_IFMT != unix.S_IFREG {
		return errAppleEntry
	}
	if err := unix.Fstatat(int(c.root.Fd()), c.bucket, &dst, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if err := unix.Fstat(int(c.folder.Fd()), &held); err != nil {
		return err
	}
	if dst.Dev != held.Dev || dst.Ino != held.Ino || dst.Mode&unix.S_IFMT != unix.S_IFDIR {
		return errAppleEntry
	}
	if err := unix.Unlinkat(int(c.folder.Fd()), c.leaf, 0); err != nil {
		return err
	}
	return unix.Unlinkat(int(c.root.Fd()), c.bucket, unix.AT_REMOVEDIR)
}

func (c *appleCopy) close() { c.file.Close(); c.folder.Close(); c.root.Close() }

// No path argument is ever used for unlink. An exact in-memory token selects
// the file descriptors and names from the actual copy operation.
func releaseAppleCopy(out string) error {
	privateAppleCopies.Lock()
	defer privateAppleCopies.Unlock() // serializes cleanup with startup sweeping
	c := privateAppleCopies.live[out]
	delete(privateAppleCopies.live, out)
	if c == nil {
		return errors.New("unknown or expired export copy")
	}
	defer c.close()
	return c.remove()
}

type cancelInput struct {
	ctx  context.Context
	file *os.File
}

func (r cancelInput) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(b)
}

func copyAppleForExport(ctx context.Context, dir, kind, relative string) (string, error) {
	folder := map[string]string{"inbox": "Inbox", "mirror": appleMirror}[kind]
	if folder == "" {
		return "", errAppleEntry
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	privateAppleCopies.Lock()
	if len(privateAppleCopies.live)+privateAppleCopies.active >= activeCopyLimit {
		privateAppleCopies.Unlock()
		return "", errors.New("finish or cancel an existing export first")
	}
	privateAppleCopies.active++
	privateAppleCopies.Unlock()
	defer func() { privateAppleCopies.Lock(); privateAppleCopies.active--; privateAppleCopies.Unlock() }()
	parent, leaf, err := selectedParent(dir, folder, relative)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	src, before, err := appleRegular(parent, leaf)
	if err != nil {
		return "", err
	}
	defer src.Close()
	root, err := openAppleRoot(dir, appleExports)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			root.Close()
		}
	}()
	var disk unix.Statfs_t
	if err := unix.Fstatfs(int(root.Fd()), &disk); err != nil {
		return "", err
	}
	need := uint64(before.Size) + appleCopyReserve
	block := uint64(disk.Bsize)
	if block == 0 || uint64(disk.Bavail) < (need+block-1)/block {
		return "", errAppleSpace
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return "", err
	}
	bucket := hex.EncodeToString(nonce[:])
	if err = unix.Mkdirat(int(root.Fd()), bucket, 0700); err != nil {
		return "", err
	}
	sub, err := openAppleAt(root, bucket, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		_ = unix.Unlinkat(int(root.Fd()), bucket, unix.AT_REMOVEDIR)
		return "", err
	}
	defer func() {
		if !ok {
			sub.Close()
			_ = unix.Unlinkat(int(root.Fd()), bucket, unix.AT_REMOVEDIR)
		}
	}()
	out, err := openAppleAt(sub, leaf, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if !ok {
			out.Close()
			_ = unix.Unlinkat(int(sub.Fd()), leaf, 0)
		}
	}()
	// Enforce the snapshot's declared size rather than reading an unbounded
	// growing source. No temporary path is given to the picker on error.
	count, err := io.Copy(out, io.LimitReader(cancelInput{ctx, src}, before.Size+1))
	if err != nil {
		return "", err
	}
	if count != before.Size || !stillNamed(parent, leaf, &before) {
		return "", errAppleEntry
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = out.Sync(); err != nil {
		return "", err
	}
	var outID unix.Stat_t
	if err = unix.Fstat(int(out.Fd()), &outID); err != nil {
		return "", err
	}
	if err = out.Close(); err != nil {
		return "", err
	}
	// Hold a read-only FD for the picker copy. Even if the path is removed and
	// reused, an inode that is still open cannot be recycled for another file.
	pinned, pinnedID, err := appleRegular(sub, leaf)
	if err != nil {
		return "", err
	}
	if !sameBytes(&outID, &pinnedID) {
		pinned.Close()
		return "", errAppleEntry
	}
	if err = ctx.Err(); err != nil {
		pinned.Close()
		return "", err
	}
	abs := filepath.Join(dir, appleExports, bucket, leaf)
	privateAppleCopies.Lock()
	privateAppleCopies.live[abs] = &appleCopy{root: root, folder: sub, file: pinned, bucket: bucket, leaf: leaf}
	privateAppleCopies.Unlock()
	ok = true
	return abs, nil
}

// Purge only well-formed temporary names from previous terminated runs; never
// recurse into a user document, follow links, or remove a live Files export.
func sweepAppleTransient(dir string) error {
	privateAppleCopies.Lock()
	defer privateAppleCopies.Unlock()
	if privateAppleCopies.active > 0 {
		return nil
	}
	for _, kind := range []string{appleExports, appleStaging} {
		root, err := openAppleRoot(dir, kind)
		if err != nil {
			return err
		}
		err = sweepAppleRoot(root, dir, kind)
		root.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func sweepAppleRoot(root *os.File, dir, kind string) error {
	for {
		entries, err := root.ReadDir(64)
		for _, entry := range entries {
			name := entry.Name()
			if kind == appleStaging {
				if !importStageName(name) {
					continue
				}
				var st unix.Stat_t
				if unix.Fstatat(int(root.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFREG && st.Nlink == 1 {
					_ = unix.Unlinkat(int(root.Fd()), name, 0)
				}
				continue
			}
			if !hexID(name) {
				continue
			}
			bucket, e := openAppleAt(root, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
			if e != nil {
				continue
			}
			children, e := bucket.ReadDir(2)
			if (e == nil || e == io.EOF) && len(children) <= 1 {
				if len(children) == 0 {
					_ = unix.Unlinkat(int(root.Fd()), name, unix.AT_REMOVEDIR)
				} else {
					leaf := children[0].Name()
					if syncplan.ValidatePath(leaf) == nil && privateAppleCopies.live[filepath.Join(dir, kind, name, leaf)] == nil {
						if pinned, _, err := appleRegular(bucket, leaf); err == nil {
							c := appleCopy{root: root, folder: bucket, file: pinned, bucket: name, leaf: leaf}
							_ = c.remove()
							pinned.Close()
						}
					}
				}
			}
			bucket.Close()
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
