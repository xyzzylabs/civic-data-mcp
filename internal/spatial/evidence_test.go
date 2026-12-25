package spatial

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func code(t *testing.T, err error, want string) {
	t.Helper()
	var e *snapshot.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("expected %s, got %v", want, err)
	}
}

func TestEvidenceScope(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"", "wx1.a", "ev1.b", "ds1.bad", "geo1.abc", "cmp1.invalid", "jn1.invalid", "geo1." + strings.Repeat("x", 2044)} {
		_, err := GetEvidence(t.Context(), root, Lookup{id})
		code(t, err, "evidence_unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := GetEvidence(ctx, root, Lookup{"geo1.invalid"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
