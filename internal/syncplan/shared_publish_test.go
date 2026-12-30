package syncplan

import (
	"errors"
	"os"
	"strings"
	"testing"

	"offlinebridge/internal/transfer"
)

func TestSharedVerifiedPublishOnlyAcceptsOwnedLeaves(t *testing.T) {
	root := t.TempDir()
	r, e := os.OpenRoot(root)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	id := strings.Repeat("a", 32)
	part := stagedName(id)
	f, e := createPinnedExclusive(r, part, func(f *os.File) error { _, e := f.WriteString("verified"); return e })
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	for _, tc := range [][2]string{
		{"ordinary", "leaf"}, {part, "../outside"}, {part, "child/leaf"}, {part, "NUL"}, {part, oldName(id)},
		{".offlinebridge-probe-from-" + id, "anything"}, {".offlinebridge-probe-from-" + id, ".offlinebridge-probe-to-" + strings.Repeat("b", 32)},
	} {
		if e = transfer.PublishNoReplace(r, tc[0], f, r, tc[1]); !errors.Is(e, transfer.ErrUnsafe) {
			t.Fatalf("%v: %v", tc, e)
		}
	}
	put(t, root, "occupied", "mine")
	if e = transfer.PublishNoReplace(r, part, f, r, "occupied"); !errors.Is(e, os.ErrExist) || contents(t, root, "occupied") != "mine" {
		t.Fatal(e)
	}
	if e = transfer.PublishNoReplace(r, part, f, r, "旅行.md"); e != nil || contents(t, root, "旅行.md") != "verified" {
		t.Fatal(e)
	}
}

func TestPublishedBytesModifiedBeforeReceiptRemainIndependentEdit(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	prev := file("notes", "before")
	next := file("notes", "incoming")
	put(t, root, prev.Path, "before")
	result, e := applyCopy(ctx, root, &prev, next, strings.NewReader("incoming"), func(at string) {
		if at == "after-publish" {
			put(t, root, prev.Path, "new local save")
		}
	})
	if !errors.Is(e, ErrRecovery) || !errors.Is(e, ErrPrecondition) || !result.Replaced || result.VersionID == "" || contents(t, root, prev.Path) != "new local save" {
		t.Fatal(result, e)
	}
	vs, e := ListVersions(ctx, root, prev.Path)
	if e != nil || len(vs) != 1 || vs[0].Committed {
		t.Fatal(vs, e)
	}
	if e = RecoverInterrupted(ctx, root, prev.Path, result.VersionID); !errors.Is(e, ErrPrecondition) || contents(t, root, prev.Path) != "new local save" {
		t.Fatal(e)
	}
	if _, e = RestoreVersion(ctx, root, prev.Path, result.VersionID, "frozen", nil); e != nil || contents(t, root, "frozen") != "before" {
		t.Fatal(e)
	}
}
