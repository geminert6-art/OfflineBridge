package transfer

import (
	"errors"
	"testing"
)

func TestManifestRejectsUnicodeAliasesWithoutRewritingLiterals(t *testing.T) {
	for _, p := range [][2]string{{"Café", "Cafe\u0301"}, {"Café/a", "Cafe\u0301/b"}, {"CAFÉ", "cafe\u0301/x"}} {
		if _, e := ValidateManifest([]File{mkfile(p[0], []byte("left")), mkfile(p[1], []byte("right"))}); !errors.Is(e, ErrInvalid) {
			t.Fatalf("aliased paths %q allowed: %v", p, e)
		}
		single := mkfile(p[1], []byte("only"))
		checked, e := ValidateManifest([]File{single})
		if e != nil || len(checked) != 1 || checked[0] != single {
			t.Fatalf("literal filename was rewritten: %v %v", checked, e)
		}
	}
}
