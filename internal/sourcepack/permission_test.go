package sourcepack

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/permission"
)

func TestDirectDeliveryAndWithdrawal(t *testing.T) {
	for _, mode := range []string{"standalone", "linked"} {
		t.Run(mode, func(t *testing.T) {
			ctx, root := t.Context(), t.TempDir()
			doc := filepath.Join(root, "private-letter")
			jpg := filepath.Join(root, "delivery")
			image := fixtureJPEG(t, 47)
			check(t, os.WriteFile(jpg, image, 0600))
			secret := []byte("Private correspondence: do not copy this letter.")
			check(t, os.WriteFile(doc, secret, 0600))
			approval := permission.Entry{Archive: "Port", CaseID: "review", Key: "harbor", Project: "Harbor", Date: "2024-01-02", Status: "granted",
				References: []string{"box 12", "box 13"}, DocumentSHA: snapshot.Hash(secret), ImageSHA: snapshot.Hash(image),
				Grant: &permission.Grant{Reference: "box 12", Title: "Pier", Credit: "Museum collection", Conditions: "Credit required", Channels: []string{"online"}, Territories: []string{"ES"}, Commercial: "noncommercial", Edits: []string{"resize", "crop"}, MaxAppearances: 2, From: "2024-01-02", Until: "perpetual", Reviewed: true, LocalCopy: true}}
			q := Request{}
			if mode == "linked" {
				approval.OriginalID = metadata(t, root, "Harbor", fixtureJPEG(t, 9), true)
				q.Images = map[string]string{approval.Key: approval.OriginalID}
			}
			receipt, err := permission.Register(ctx, root, doc, jpg, bytes.NewReader(encoded(t, approval)))
			check(t, err)
			selection := permission.Selection{Key: approval.Key, ID: receipt.Record.ID, Use: permission.Use{Project: approval.Project, Channel: "online", Territory: "ES", Commercial: "noncommercial", Edits: []string{"crop"}, Appearances: 2, Release: "2024-01-05"}}
			q.Permissions = []permission.Selection{selection}
			result, err := Writer().Run(root, encoded(t, q))
			check(t, err)
			out := result.(Result)
			item := out.Items[0]
			if !out.Complete || out.Direct != 1 || out.Assets != 1 || item.Direct == nil || item.Direct.OriginalID != approval.OriginalID || item.Kind != "permission_image" || item.License != "" || item.SHA != approval.ImageSHA {
				t.Fatal(out)
			}
			z, err := zip.OpenReader(filepath.Join(root, out.Path))
			check(t, err)
			defer z.Close()
			if len(z.File) != 3 {
				t.Fatal(len(z.File))
			}
			for _, name := range []string{"manifest.json", "CREDITS.txt", item.Asset} {
				data, err := fs.ReadFile(z, name)
				check(t, err)
				if bytes.Contains(data, secret) || bytes.Contains(data, []byte(doc)) {
					t.Fatal("correspondence disclosed")
				}
				if name == item.Asset {
					if !bytes.Equal(data, image) {
						t.Fatal("wrong delivery")
					}
					continue
				}
				for _, value := range []string{approval.DocumentSHA, approval.Grant.Credit, approval.Grant.Conditions, approval.Grant.Reference, approval.OriginalID, selection.Use.Release} {
					if !bytes.Contains(data, []byte(value)) {
						t.Fatal(name, value)
					}
				}
			}
			replay, err := read(ctx, root, Lookup{ID: out.ID})
			check(t, err)
			if !reflect.DeepEqual(replay, out) {
				t.Fatal("changed on replay")
			}
			q.Partial = true
			q.Permissions[0].Use.Appearances = 3
			_, err = build(ctx, root, q)
			want(t, err, "permission_required")
			q.Permissions[0] = selection
			if mode == "linked" {
				_, err = build(ctx, root, Request{Permissions: q.Permissions})
				want(t, err, "permission_required")
			}
			second := selection
			second.Key = "another"
			second.Use.Project = "Another project"
			if _, err = (Request{Permissions: []permission.Selection{selection, second}}).pins(); err == nil {
				t.Fatal("mixed projects")
			}
			withdrawal := []byte("Permission revoked")
			check(t, os.WriteFile(doc, withdrawal, 0600))
			approval.PreviousID = receipt.Record.ID
			approval.Status = "revoked"
			approval.Grant = nil
			approval.DocumentSHA = snapshot.Hash(withdrawal)
			approval.ImageSHA = ""
			_, err = permission.Register(ctx, root, doc, "", bytes.NewReader(encoded(t, approval)))
			check(t, err)
			_, err = read(ctx, root, Lookup{ID: out.ID})
			want(t, err, "permission_required")
			_, err = build(ctx, root, q)
			want(t, err, "permission_required")
		})
	}
}
