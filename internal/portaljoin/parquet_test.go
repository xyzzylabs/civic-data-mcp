package portaljoin

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/parquet-go/parquet-go"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

func parquetBytes[T any](t *testing.T, rows []T, options ...parquet.WriterOption) []byte {
	t.Helper()
	var b bytes.Buffer
	writer := parquet.NewGenericWriter[T](&b, options...)
	if n, err := writer.Write(rows); err != nil || n != len(rows) {
		t.Fatal(n, err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func importParquet(t *testing.T, root, ds string, raw []byte, cols ...string) (TableInfo, error) {
	t.Helper()
	pin := TablePin{Format: "parquet", SHA256: snapshot.Hash(raw), AccessDate: "2024-01-02", URL: "https://example.org/a", DatasetID: ds, Columns: cols}
	b, err := json.Marshal(pin)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "source.parquet")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return ImportTable(root, path, bytes.NewReader(b))
}
func installParquet(t *testing.T, root, ds string, raw []byte, cols ...string) TableInfo {
	t.Helper()
	info, err := importParquet(t, root, ds, raw, cols...)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestParquetScalarContract(t *testing.T) {
	type sample struct {
		Key   string  `parquet:"site_id,dict"`
		N     int32   `parquet:"value"`
		U     uint64  `parquet:"large"`
		F     float64 `parquet:"fraction"`
		Open  bool    `parquet:"open"`
		Day   int32   `parquet:"event_date,date"`
		Time  int64   `parquet:"observed,timestamp(microsecond:utc)"`
		Local int64   `parquet:"local,timestamp(millisecond:local)"`
		Money int64   `parquet:"amount,decimal(2:12)"`
	}
	for _, v := range []int{1, 2} {
		root := t.TempDir()
		raw := parquetBytes(t, []sample{{"001", -7, math.MaxUint64, 0.125, true, 1, 123456, 123, -4}, {"002", 0, 17, 0, false, 2, 0, 0, 0}}, parquet.MaxRowsPerRowGroup(1), parquet.DataPageVersion(v), parquet.Compression(&parquet.Snappy))
		p := installParquet(t, root, "sample", raw)
		again := installParquet(t, root, "sample", raw)
		if !reflect.DeepEqual(p, again) || p.Rows != 2 || p.Bytes != len(raw) {
			t.Fatal(p, again)
		}
		data, err := readTable(t.Context(), root, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		expected := Row{"site_id": "001", "value": "-7", "large": "18446744073709551615", "fraction": "0.125", "open": "true", "event_date": "1970-01-02", "observed": "1970-01-01T00:00:00.123456Z", "local": "1970-01-01T00:00:00.123", "amount": "-0.04"}
		if !reflect.DeepEqual(data.rows[0], expected) {
			t.Fatalf("%+v", data.rows[0])
		}
	}
}

func TestParquetNullAndMixedJoins(t *testing.T) {
	type sample struct {
		Key    *string `parquet:"site_id,optional"`
		N      *int64  `parquet:"value,optional"`
		Hidden string  `parquet:"hidden"`
	}
	id, blank, zero := "001", "", int64(0)
	root := t.TempDir()
	raw := parquetBytes(t, []sample{{&id, nil, "x"}, {&id, &zero, "y"}, {nil, nil, "z"}, {&blank, &zero, "only"}})
	p := installParquet(t, root, "sites", raw, "site_id", "value")
	v, err := Aggregate(t.Context(), root, AggregateRequest{TableID: p.ID, GroupBy: []string{"site_id"}, Value: "value"})
	if err != nil || v.NullGroupRows != 1 || v.SelectedRows != 3 || v.FilteredRows != 0 || v.TotalGroups != 2 || v.Numeric.Missing != 1 || v.Numeric.Zeros != 2 || v.Numeric.Sum != "0" {
		t.Fatal(v, err)
	}
	x, err := Aggregate(t.Context(), root, AggregateRequest{TableID: p.ID, Filters: map[string]string{"site_id": ""}})
	if err != nil || x.SelectedRows != 1 {
		t.Fatal(x, err)
	}
	data, err := readTable(t.Context(), root, p.ID)
	if err != nil || data.rows[2]["site_id"] != nil || data.rows[3]["site_id"] != "" {
		t.Fatal(data, err)
	}
	if _, err := Aggregate(t.Context(), root, AggregateRequest{TableID: p.ID, GroupBy: []string{"hidden"}}); err == nil {
		t.Fatal("unselected column exposed")
	}
	b := installCSV(t, root, "other", "site_id,label\n001,yes\n1,no")
	q := Request{Left: Input{TableID: p.ID, MatchFields: []string{"site_id"}, Columns: []string{"value"}}, Right: Input{TableID: b.ID, MatchFields: []string{"site_id"}}}
	m, err := Join(t.Context(), root, q)
	if err != nil || m.TotalPairs != 2 || m.Left.Excluded["missing_key"] != 2 || m.Matches[0].LeftValues["value"] != nil || m.Matches[1].LeftValues["value"] != "0" {
		t.Fatal(m, err)
	}
	q.Left, q.Right = q.Right, q.Left
	m, err = Join(t.Context(), root, q)
	if err != nil || m.TotalPairs != 2 || m.Matches[0].RightValues["value"] != nil {
		t.Fatal(m, err)
	}
	if _, err := Aggregate(t.Context(), root, AggregateRequest{TableIDs: []string{p.ID, b.ID}}); err == nil {
		t.Fatal("mixed partition formats accepted")
	}
}

func TestParquetPartitionsProfile(t *testing.T) {
	root := t.TempDir()
	type first struct {
		Key  string `parquet:"site_id"`
		Year int64  `parquet:"year"`
	}
	type second struct {
		Year int64  `parquet:"year"`
		Key  string `parquet:"site_id"`
	}
	type third struct {
		Key  string `parquet:"site_id"`
		Year string `parquet:"year"`
	}
	a := installParquet(t, root, "years", parquetBytes(t, []first{{"a", 2023}}))
	b := installParquet(t, root, "years", parquetBytes(t, []second{{2024, "b"}}))
	c := installParquet(t, root, "years", parquetBytes(t, []third{{"c", "2024"}}))
	ids := []string{a.ID, b.ID}
	p, err := Profile(t.Context(), root, ProfileRequest{TableIDs: ids})
	if err != nil || p.Scope.Rows != 2 || p.Time.Selected == nil || p.Time.Selected.Kind != "year" {
		t.Fatal(p, err)
	}
	v, err := Aggregate(t.Context(), root, AggregateRequest{TableIDs: ids, GroupBy: []string{"site_id"}})
	if err != nil || v.TotalGroups != 2 || !slices.Equal(v.Groups[1].Key, []string{"b"}) {
		t.Fatal(v, err)
	}
	q := CompatibilityRequest{Mode: "shared_key", Request: Request{Left: Input{TableID: a.ID}, Right: Input{TableID: b.ID}}}
	checkedPair(t, root, q, "no_overlap")
	if _, err := Aggregate(t.Context(), root, AggregateRequest{TableIDs: []string{a.ID, c.ID}}); err == nil {
		t.Fatal("type drift accepted")
	}
}

func TestParquetInvalidAndTamper(t *testing.T) {
	root := t.TempDir()
	type scalar struct{ N float64 }
	raw := parquetBytes(t, []scalar{{1}})
	large := bytes.Clone(raw)
	binary.LittleEndian.PutUint32(large[len(large)-8:], math.MaxUint32)
	for _, data := range [][]byte{large, raw[:len(raw)-1], []byte("PAR1PAR1"), parquetBytes(t, []scalar{{math.NaN()}}), parquetBytes(t, []struct{ K string }{{"\x00"}}), parquetBytes(t, []struct{ K []string }{{[]string{"list"}}}), parquetBytes(t, []struct{ K []byte }{{[]byte("binary")}})} {
		if _, err := importParquet(t, root, "bad", data); err == nil {
			t.Fatal("bad file accepted")
		}
		if entries, err := os.ReadDir(filepath.Join(root, tableDir)); err != nil || len(entries) != 0 {
			t.Fatal(err, entries)
		}
	}
	a := installParquet(t, root, "good", raw)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Aggregate(ctx, root, AggregateRequest{TableID: a.ID}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	path := filepath.Join(root, tableDir, a.ID, "source")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := scanCSV(t.Context(), root, Input{TableID: a.ID}, func(_, row []string) error {
		return os.WriteFile(path, []byte("changed"), 0600)
	})
	if err == nil || err.(*snapshot.Error).Code != "digest_mismatch" || v.Rows != 0 {
		t.Fatal(v, err)
	}
	if _, err := Aggregate(t.Context(), root, AggregateRequest{TableID: a.ID}); err == nil || err.(*snapshot.Error).Code != "digest_mismatch" {
		t.Fatal(err)
	}
}

func TestParquetStreamingLargeProjection(t *testing.T) {
	// Cross the materialization ceiling and multiple row groups, deliberately
	// leaving an unsupported binary field outside the pinned projection.
	type sample struct {
		Hidden []byte `parquet:"internal"`
		Flag   bool   `parquet:"flag"`
		Key    string `parquet:"site_id,dict"`
	}
	const count = 500001
	rows := make([]sample, count)
	for i := range rows {
		rows[i].Flag = i%2 == 0
		rows[i].Key = "001"
	}
	raw := parquetBytes(t, rows, parquet.MaxRowsPerRowGroup(65536), parquet.Compression(&parquet.Snappy))
	root := t.TempDir()
	a := installParquet(t, root, "large", raw, "site_id", "flag")
	v, err := Aggregate(t.Context(), root, AggregateRequest{TableID: a.ID, GroupBy: []string{"site_id"}, Filters: map[string]string{"flag": "true"}})
	if err != nil || v.Scope.Rows != count || v.TotalGroups != 1 || v.SelectedRows != 250001 || v.FilteredRows != 250000 || v.Groups[0].Key[0] != "001" {
		t.Fatal(v, err)
	}
}
