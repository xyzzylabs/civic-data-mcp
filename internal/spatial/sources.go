package spatial

import (
	"encoding/base64"
	"encoding/json"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	fusion "github.com/xyzzylabs/civic-data-mcp/internal/layers"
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
