package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/seven"
	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
)

const extendedLimit = 2 << 20

// One independent check on the verified endpoint. Never stitch revisions.
// Even a failed second request leaves the original structural evidence intact.
func (s *session) checkSmall(a *attempt, r resource, first receipt, part []byte) error {
	key := "small-" + r.ID
	rec, b, err := s.get(key, first.URL, extendedLimit, resource{})
	if err != nil {
		return err
	}
	a.Receipts = append(a.Receipts, rec)
	switch {
	case rec.Problem != "" || !rec.Complete:
		a.Reason = "incomplete_second_read"
	case !bytes.HasPrefix(b, part):
		a.Reason = "prefix_changed"
	case a.Format == "gpkg":
		a.Level, a.Observed, a.Reason = fileprobe.GeoPackage(b)
	case a.Format == "application/x-7z-compressed":
		a.Level, a.Observed, a.Reason = fileprobe.Archive(b, a.Format, true)
		if a.Level != "structure" || !strings.HasSuffix(r.Name, ".7z") {
			return nil
		}
		f, e := os.Open(filepath.Join(s.dir, key+".bin"))
		if e != nil {
			return e
		}
		defer f.Close()
		var count int
		_, err = seven.Sample(f, strings.TrimSuffix(r.Name, ".7z")+".csv", func(rd io.Reader) error {
			n, e := sampleCSV(rd)
			count = n
			return e
		})
		if err != nil {
			a.Reason = "7z_member_unverified"
		} else {
			a.Level, a.Observed, a.Reason = "rows", count, "7z_csv_records"
		}
	}
	return nil
}

// Capture only complete leading records. Stream the remainder into the
// checksum verifier with an independent expansion ceiling and no extraction.
func sampleCSV(rd io.Reader) (int, error) {
	b, e := io.ReadAll(io.LimitReader(rd, prefix+1))
	if e != nil {
		return 0, e
	}
	level, count, _ := fileprobe.Records(b[:min(prefix, len(b))], "csv", len(b) <= prefix)
	if level != "rows" {
		return 0, invalid
	}
	const maxExpanded = 128 << 20
	n, e := io.Copy(io.Discard, io.LimitReader(rd, int64(maxExpanded+1-len(b))))
	if e != nil || n+int64(len(b)) > maxExpanded {
		return 0, invalid
	}
	return count, nil
}
