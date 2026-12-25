package mobility

import (
	"errors"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestEvidenceID(t *testing.T) {
	q := struct {
		Limit int `json:"limit"`
	}{Limit: 1}
	id, err := ID("read_traffic", q, struct{}{})
	if err != nil || id != "mob1.read_traffic.eyJsaW1pdCI6MX0."+snapshot.Hash([]byte("{}")) {
		t.Fatal(id, err)
	}
	changed, err := ID("read_traffic", q, []int{1})
	if err != nil || changed == id {
		t.Fatal(changed, err)
	}
	var e *snapshot.Error
	if _, err := ID("read_traffic", strings.Repeat("x", 2048), nil); !errors.As(err, &e) || e.Code != "budget_exceeded" {
		t.Fatal("oversized locator", err)
	}
}
