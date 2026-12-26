package permission

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func TestDecisionScopeAndValidity(t *testing.T) {
	r := storeRecord("one", "", "granted", "letter")
	r.Grant.Until = "2024-12-31"
	r.ImageSHA = snapshot.Hash([]byte("image"))
	r.ID = entryID(r.Entry)
	u := Use{Project: r.Project, Channel: "exhibition", Territory: "ES", Commercial: "noncommercial", Edits: []string{"unchanged"}, Appearances: 1, Release: r.Grant.Until}
	for _, now := range []string{r.Grant.From, r.Grant.Until} {
		if !validUse(u) || !assess(r, r.ID, now, &u).Packageable {
			t.Fatal(now)
		}
	}
	wrong := Use{"Other", "online", "worldwide", "commercial", []string{"crop"}, 2, "2025-01-01"}
	d := assess(r, r.ID, r.Date, &wrong)
	if d.Matches || d.Packageable || !slices.Equal(d.Reasons, []string{"project_mismatch", "channel_mismatch", "territory_mismatch", "commercial_mismatch", "appearance_limit", "outside_validity", "edit_mismatch"}) {
		t.Fatal(d)
	}
	for now, want := range map[string]string{"2024-05-31": "not_yet_valid", "2025-01-01": "expired"} {
		if d := assess(r, r.ID, now, &u); d.Packageable || d.State != want {
			t.Fatal(d)
		}
	}
	if assess(r, "other", r.Date, &u).State != "superseded" || assess(r, r.ID, r.Date, nil).Packageable {
		t.Fatal("requires latest record and explicit use")
	}
	r.Grant.Territories = []string{"worldwide"}
	r.Grant.Commercial = "both"
	r.Grant.Edits = []string{"crop", "resize"}
	u.Edits = []string{"resize", "crop"}
	u.Territory = "FR"
	u.Commercial = "commercial"
	if !assess(r, r.ID, r.Date, &u).Packageable {
		t.Fatal("allowed subset rejected")
	}
	r.ImageSHA = ""
	r.Grant.LocalCopy = false
	if d := assess(r, r.ID, r.Date, &u); !d.Matches || d.Packageable || !slices.Equal(d.Reasons, []string{"local_copy_not_allowed", "no_delivered_image"}) {
		t.Fatal(d)
	}
	for _, edits := range [][]string{nil, {"unchanged", "resize"}, {"crop", "crop"}, {"unknown"}} {
		u.Edits = edits
		if validUse(u) {
			t.Fatal(edits)
		}
	}
}

func TestRegisterAndRefusal(t *testing.T) {
	root, ctx := t.TempDir(), t.Context()
	file := filepath.Join(root, "letter")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reg := func(e Entry) (Decision, error) {
		t.Helper()
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		return Register(ctx, root, file, "", bytes.NewReader(b))
	}
	var prev string
	for _, stage := range []string{"draft", "submitted", "denied"} {
		write(stage)
		row := storeRecord("one", prev, stage, stage)
		d, err := reg(row.Entry)
		if err != nil || d.Packageable || d.State != stage || d.Record.ID == "" {
			t.Fatal(d, err)
		}
		prev = d.Record.ID
		if retry, err := reg(row.Entry); err != nil || retry.Record.ID != prev {
			t.Fatal(retry, err)
		}
	}
	page, err := list(ctx, root, Filter{Archive: "CITY ARCHIVE", Status: "denied"})
	if err != nil || page.Total != 1 || page.Rows[0].Record.ID != prev {
		t.Fatal(page, err)
	}
	history, err := list(ctx, root, Filter{History: true, Offset: 1, Limit: 1})
	if err != nil || history.Total != 3 || history.Next != 2 || history.Rows[0].State != "superseded" {
		t.Fatal(history, err)
	}
	for _, doc := range []string{"draft", "submitted", "denied"} {
		write(doc)
		_, err = reg(storeRecord("one", prev, "granted", doc).Entry)
		storeCode(t, err, "permission_conflict")
	}
	grant := storeRecord("one", prev, "granted", "reply")
	_, err = reg(grant.Entry)
	storeCode(t, err, "digest_mismatch")
	write("reply")
	grant.Grant.Reviewed = false
	_, err = reg(grant.Entry)
	storeCode(t, err, "invalid_request")
	grant.Grant.Reviewed = true
	raw, _ := json.Marshal(grant.Entry)
	for _, s := range []string{`"operator_verified":false,"operator_verified":true`, `"Operator_Verified":true`, `"operator_verified":true,"other":true`} {
		bad := bytes.Replace(raw, []byte(`"operator_verified":true`), []byte(s), 1)
		_, err = Register(ctx, root, file, "", bytes.NewReader(bad))
		storeCode(t, err, "invalid_request")
	}
	media := filepath.Join(root, "image")
	if err = os.WriteFile(media, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	grant.ImageSHA = snapshot.Hash([]byte("invalid"))
	raw, _ = json.Marshal(grant.Entry)
	_, err = Register(ctx, root, file, media, bytes.NewReader(raw))
	storeCode(t, err, "invalid_image")
	grant.ImageSHA = ""
	receipt, err := reg(grant.Entry)
	if err != nil || receipt.Packageable || receipt.State != "granted" {
		t.Fatal(receipt, err)
	}
	grant.PreviousID = receipt.Record.ID
	grant.Grant.MaxAppearances++
	_, err = reg(grant.Entry)
	storeCode(t, err, "permission_conflict")
}

func TestNoDocumentAsMedia(t *testing.T) {
	a := storeRecord("one", "", "granted", "grant")
	b := storeRecord("two", "", "draft", "scan")
	a.ImageSHA = b.DocumentSHA
	for _, rows := range [][]Record{{a, b}, {b, a}} {
		_, err := validateHistory(rows, today())
		storeCode(t, err, "permission_conflict")
	}
}
