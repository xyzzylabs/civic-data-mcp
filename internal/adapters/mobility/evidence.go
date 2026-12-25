// Package mobility constructs deterministic, offline proof locators shared
// by independent mobility readers and the full service.
package mobility

import (
	"encoding/base64"
	"encoding/json"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// ID binds the tool, normalized input and entire result. Replay accepts
// only registered queries and verifies the result digest before returning.
func ID(tool string, query, result any) (string, error) {
	b, err := json.Marshal(query)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	id := "mob1." + tool + "." + base64.RawURLEncoding.EncodeToString(b) + "." + snapshot.Hash(out)
	if len(id) > 2048 {
		return "", &snapshot.Error{Code: "budget_exceeded", Message: "mobility evidence ID exceeds lookup budget"}
	}
	return id, nil
}
