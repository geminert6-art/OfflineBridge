package syncplan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestIndexLimitMessagesPreciseAndPathFree(t *testing.T) {
	for _, tc := range []struct {
		kind indexLimitKind
		want string
	}{{limitFiles, "16,384 included files"}, {limitEntries, "65,536 enumerated directory entries"}, {limitSingleFile, "64 GiB per included file"}, {limitTreeBytes, "16 TiB of included file content"}, {limitPathBytes, "4 MiB total UTF-8 relative path metadata"}, {limitDepth, "32 relative path components"}} {
		e := fmt.Errorf("secret /private/filename: %w", exceedsIndex(tc.kind))
		msg, ok := IndexLimitMessage(e)
		if !ok || !errors.Is(e, ErrLimit) || !strings.Contains(msg, tc.want) || !strings.Contains(msg, "matching exclusions on both devices") || strings.Contains(msg, "/private/filename") {
			t.Fatal(tc.kind, msg, ok)
		}
	}
	if _, ok := IndexLimitMessage(ErrChanged); ok {
		t.Fatal("nonlimit misclassified")
	}
}
