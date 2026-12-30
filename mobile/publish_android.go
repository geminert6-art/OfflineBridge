//go:build android

package mobile

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"offlinebridge/internal/syncplan"
)

// Android SELinux can prohibit private hard links. A held directory
// capability plus renameat2(RENAME_NOREPLACE) publishes a verified staged
// file without a replacing rename. Only the exclusive native mirror adapter
// can call this, and destinations are fixed app-private roots.
func publishPrivate(dir, stageBase, kind, relative string) error {
	if filepath.Base(stageBase) != stageBase || len(stageBase) > 160 ||
		!(strings.HasPrefix(stageBase, ".offlinebridge-import-") || strings.HasPrefix(stageBase, ".offlinebridge-history-")) ||
		!strings.HasSuffix(stageBase, ".part") {
		return errors.New("invalid private Android staging file")
	}
	if err := syncplan.ValidatePath(relative); err != nil {
		return err
	}
	var folder string
	switch kind {
	case "mirror":
		folder = "AndroidSync"
	case "history":
		folder = "AndroidMirrorHistory"
	default:
		return errors.New("invalid private Android publication destination")
	}
	stage, err := os.OpenRoot(filepath.Join(dir, "AndroidSafStaging"))
	if err != nil {
		return err
	}
	defer stage.Close()
	root, err := os.OpenRoot(filepath.Join(dir, folder))
	if err != nil {
		return err
	}
	defer root.Close()

	// Traverse only the validated relative parent path inside the held root,
	// rejecting links and checking identity before changing capabilities.
	parent := root
	var opened []*os.Root
	defer func() {
		for i := len(opened) - 1; i >= 0; i-- {
			_ = opened[i].Close()
		}
	}()
	for _, piece := range strings.Split(path.Dir(relative), "/") {
		if piece == "." || piece == "" {
			continue
		}
		info, e := parent.Lstat(piece)
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("private mirror parent is not a regular directory")
		}
		next, e := parent.OpenRoot(piece)
		if e != nil {
			return e
		}
		held, e := next.Stat(".")
		if e != nil || !os.SameFile(info, held) {
			_ = next.Close()
			return errors.New("private mirror parent changed")
		}
		opened = append(opened, next)
		parent = next
	}
	before, err := stage.Lstat(stageBase)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Mode()&os.ModeSymlink != 0 {
		return errors.New("private staged file is not regular")
	}
	file, err := stage.Open(stageBase)
	if err != nil {
		return err
	}
	defer file.Close()
	held, err := file.Stat()
	if err != nil || !os.SameFile(before, held) {
		return errors.New("private staged file changed")
	}
	// The staging file has already been hashed/fsynced by Android. Pin its
	// identity and check it again immediately before the atomic operation.
	sd, err := stage.Open(".")
	if err != nil {
		return err
	}
	defer sd.Close()
	pd, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer pd.Close()
	named, err := stage.Lstat(stageBase)
	if err != nil || !os.SameFile(named, held) {
		return errors.New("private staged file changed")
	}
	if err = unix.Renameat2(int(sd.Fd()), stageBase, int(pd.Fd()), path.Base(relative), unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return errors.New("private destination appeared; no file was replaced")
		}
		return err
	}
	if err = pd.Sync(); err != nil {
		return err
	}
	return sd.Sync()
}
