package syncplan

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func addRetained(t *testing.T, root, p, old, next string) string {
	t.Helper()
	put(t, root, p, old)
	before := file(p, old)
	r, e := ApplyCopy(context.Background(), root, &before, file(p, next), strings.NewReader(next))
	if e != nil {
		t.Fatal(e)
	}
	return r.VersionID
}
func TestLocalHistoryInventorySearchPaginationScopeAndForget(t *testing.T) {
	root := t.TempDir()
	id, e := DirectoryIdentity(root)
	if e != nil {
		t.Fatal(e)
	}
	addRetained(t, root, "notes/α.md", "one", "two")
	last := addRetained(t, root, "notes/α.md", "two", "three")
	addRetained(t, root, "images/art.png", "x", "y")
	outside := t.TempDir()
	addRetained(t, outside, "not-ours", "outside", "other")
	symlinked := os.Symlink(outside, filepath.Join(root, "untrusted")) == nil
	put(t, root, "ordinary.txt", "not private history")
	put(t, root, ".offlinebridge-receipt-not-an-id.json", "invalid")
	// Copy an otherwise valid record into the wrong physical parent. Its paths
	// cannot cross directories or invent a local restorable record.
	raw, e := os.ReadFile(filepath.Join(root, "notes", journalName(last)))
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, journalName(last)), raw, 0600); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	first, e := HistoryPathsBound(ctx, root, id, "", "", 1)
	if e != nil || first.Total != 2 || len(first.Paths) != 1 || first.Paths[0].Path != "images/art.png" || !first.More || first.NextAfter != "images/art.png" {
		t.Fatal(first, e)
	}
	if symlinked && first.Skipped < 3 {
		t.Fatal("skipped records/links weren't reported", first)
	}
	next, e := HistoryPathsBound(ctx, root, id, "", first.NextAfter, 1)
	if e != nil || next.More || len(next.Paths) != 1 || next.Paths[0].Path != "notes/α.md" || next.Paths[0].Versions != 2 || next.Paths[0].PreviousBytes != 6 || next.Paths[0].Newest.IsZero() {
		t.Fatal(next, e)
	}
	filtered, e := HistoryPathsBound(ctx, root, id, "NOTES/", "", 10)
	if e != nil || filtered.Total != 1 || filtered.Paths[0].Unsettled != 0 {
		t.Fatal(filtered, e)
	}
	if e = ForgetVersionBound(ctx, root, id, "notes/α.md", last); e != nil {
		t.Fatal(e)
	}
	after, e := HistoryPathsBound(ctx, root, id, "notes", "", 0)
	if e != nil || after.Paths[0].Versions != 1 {
		t.Fatal(after, e)
	}
	if _, e = HistoryPathsBound(ctx, root, id, "", "../x", 3); e == nil {
		t.Fatal("invalid cursor accepted")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, e = HistoryPathsBound(canceled, root, id, "", "", 3); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e = HistoryPathsBound(ctx, root, "incorrect", "", "", 10); !errors.Is(e, ErrGrantReplaced) {
		t.Fatal(e)
	}
}
