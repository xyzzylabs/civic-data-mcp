package tables

import (
	"encoding/json"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// Scope is the file-only subset of the original evidence envelope.
// Keep the field order stable so the same pinned query replays byte for byte.
type Scope struct {
	Tables    []TableInfo `json:"tables,omitempty"`
	Table     *TableInfo  `json:"table,omitempty"`
	Portal    string      `json:"portal"`
	DatasetID string      `json:"dataset_id"`
	Title     string      `json:"title"`
	Mode      string      `json:"mode"`
	Query     FileRequest `json:"first_request"`
	Pages     []struct{}  `json:"pages"`
	Rows      int         `json:"rows"`
	Complete  bool        `json:"complete_query"`
	More      bool        `json:"more"`
}

type FileRequest struct {
	Portal    string   `json:"portal"`
	DatasetID string   `json:"dataset_id,omitempty"`
	Columns   []string `json:"columns,omitempty"`
}

func fileScope(info TableInfo) Scope {
	p := info.Pin
	q := FileRequest{Portal: "file", DatasetID: p.DatasetID, Columns: p.Columns}
	return Scope{Portal: "file", DatasetID: p.DatasetID, Title: p.DatasetID, Mode: p.Format, Query: q, Pages: []struct{}{}, Rows: info.Rows, Complete: true, Table: &info}
}

func fail(code, detail string) error { return &snapshot.Error{Code: code, Message: detail} }
func invalid(detail string) error    { return fail("invalid_request", detail) }

const outputLimit = 512 << 10

func digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if len(b)+100 > outputLimit {
		return "", fail("budget_exceeded", "output exceeds 512 KiB. Reduce the projection, pages or result limit")
	}
	return snapshot.Hash(b), nil
}
