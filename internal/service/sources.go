package service

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

func JoinSources(root string, q fusion.Request) (fusion.Result, error) {
	r, err := joinReceipt(root, q)
	if err != nil {
		return fusion.Result{}, err
	}
	return *r.Join, nil
}

func joinReceipt(root string, q fusion.Request) (Receipt, error) {
	out, sources, err := fusion.Join(root, q)
	if err != nil {
		return Receipt{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return Receipt{}, fail("schema_changed", "invalid join values")
	}
	digest := snapshot.Hash(raw)
	encoded, _ := json.Marshal(out.Request)
	out.EvidenceID = "jn1." + base64.RawURLEncoding.EncodeToString(encoded) + "." + digest
	return Receipt{Version: "get_evidence/v1", SnapshotID: sources[0].ID, Source: sources[0].Source, Additional: sources[1:], EvidenceID: out.EvidenceID, ResultSHA256: digest, Join: &out}, nil
}

func joinEvidence(root, id string) (Receipt, error) {
	encoded, digest, ok := strings.Cut(strings.TrimPrefix(id, "jn1."), ".")
	invalid := fail("evidence_unavailable", "invalid join receipt")
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	var q fusion.Request
	if !ok || len(id) > 2048 || !snapshot.DigestPattern.MatchString(digest) || err != nil || json.Unmarshal(raw, &q) != nil {
		return Receipt{}, invalid
	}
	r, err := joinReceipt(root, q)
	if err != nil {
		return Receipt{}, err
	}
	if id != r.EvidenceID {
		return Receipt{}, invalid
	}
	return r, nil
}
