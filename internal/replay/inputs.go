package replay

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/adapters/spain/rail"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/portaljoin"
	"github.com/xyzzylabs/civic-data-mcp/internal/portals"
	"github.com/xyzzylabs/civic-data-mcp/internal/service"
)

// Only content identifiers from the validated query and its verified
// manifests may select files. Never enumerate the entire operator store.
type file struct {
	Path   string `json:"path"`
	Digest string `json:"sha256"`
	root   string
}

type inputs struct {
	root, layers string
	files        map[string]file
}

func (in inputs) add(root, path, digest string) error {
	if !snapshot.DigestPattern.MatchString(digest) || !validPath(path) {
		return invalid("unknown dependency")
	}
	item := file{path, digest, root}
	if old, ok := in.files[path]; ok && old != item {
		return invalid("inconsistent dependency")
	}
	in.files[path] = item
	return nil
}

// Validate each directory before opening a file in a trusted, stationary
// store. Symlinks and special files are never portable dependencies.
func (v file) open() (*os.File, error) {
	dir := v.root
	for _, part := range strings.Split(v.Path, "/") {
		dir = filepath.Join(dir, part)
		s, err := os.Lstat(dir)
		if err != nil || s.Mode()&os.ModeSymlink != 0 || (!s.IsDir() && !s.Mode().IsRegular()) {
			return nil, invalid("missing or non-regular dependency")
		}
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if s, err := f.Stat(); err != nil || !s.Mode().IsRegular() || s.Size() > fileLimit(v.Path) {
		f.Close()
		return nil, invalid("invalid dependency file")
	}
	return f, nil
}

func (in inputs) metadata(root, path, id string, out any) error {
	if err := in.add(root, path, id); err != nil {
		return err
	}
	f, err := in.files[path].open()
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(b) > 64<<10 || snapshot.Hash(b) != id || json.Unmarshal(b, out) != nil {
		return invalid("invalid dependency manifest")
	}
	return nil
}

func (in inputs) measurement(id string) error {
	return in.snapshot("", id)
}

func (in inputs) snapshot(folder, id string) error {
	var m snapshot.Manifest
	prefix := folder + id + "/"
	if err := in.metadata(in.layers, prefix+"manifest.json", id, &m); err != nil {
		return err
	}
	raw, index := snapshot.Filenames(m)
	if err := in.add(in.layers, prefix+raw, m.Input.SHA256); err != nil {
		return err
	}
	return in.add(in.layers, prefix+index, m.IndexSHA256)
}

func (in inputs) table(id string) error {
	var p portaljoin.TablePin
	prefix := "portal-tables/" + id + "/"
	if err := in.metadata(in.root, prefix+"pin.json", id, &p); err != nil {
		return err
	}
	return in.add(in.root, prefix+"source", p.SHA256)
}

func (in inputs) blob(folder, id string) error {
	return in.add(in.root, folder+"/"+id+".json", id)
}

func (in inputs) sample(id string) error {
	_, h, err := portals.ReadSampleSet(context.Background(), in.root, id)
	if err != nil {
		return err
	}
	if h == nil {
		return in.blob("portal-samples", id)
	}
	if err := in.blob("portal-histories", id); err != nil {
		return err
	}
	for _, p := range h.Manifest.Pages {
		if err := in.blob("portal-history-bodies", p.Source.SHA256); err != nil {
			return err
		}
	}
	return in.blob("portal-samples", h.Manifest.BaseSampleID)
}

func (in inputs) schedule(id string) error {
	path := "gtfs-schedules/" + id + ".json"
	if _, ok := in.files[path]; ok {
		return nil
	}
	var e rail.Edition
	if err := in.metadata(in.root, path, id, &e); err != nil {
		return err
	}
	return in.add(in.root, "gtfs-archives/"+e.SHA256+".zip", e.SHA256)
}

func (in inputs) history(b []byte, reliability bool) error {
	var q rail.HistoryRequest
	if json.Unmarshal(b, &q) != nil {
		return invalid("bad history request")
	}
	entries, err := rail.ReplayEntries(context.Background(), in.root, q, reliability)
	if err != nil {
		return err
	}
	if len(entries) > 4096 {
		return invalid("narrow history to at most 4096 observations")
	}
	for _, e := range entries {
		if err := in.schedule(e.ScheduleID); err != nil {
			return err
		}
		if err := in.blob("gtfs-history", e.ID); err != nil {
			return err
		}
		if err := in.blob("portal-pages", e.CaptureID); err != nil {
			return err
		}
	}
	return nil
}

func (in inputs) refs(fields map[string]any) error {
	for k, item := range fields {
		var resolve func(string) error
		switch k {
		case "left", "right":
			if side, ok := item.(map[string]any); ok {
				if err := in.refs(side); err != nil {
					return err
				}
			}
			continue
		case "snapshot_id", "snapshot_ids", "before_snapshot_id", "after_snapshot_id", "noise_snapshot_id", "equipment_snapshot_id", "weather_snapshot_id", "district_snapshot_id", "info_snapshot_id", "status_snapshot_id":
			resolve = in.measurement
		case "bike_snapshot_id":
			resolve = func(id string) error { return in.add(in.layers, "rail-bikes/"+id+".json", id) }
		case "table_id", "table_ids", "territory_table_ids", "district_table_id":
			resolve = in.table
		case "sample_id", "left_sample_id", "right_sample_id", "history_id":
			resolve = in.sample
		case "capture_id", "capture_ids", "left_capture_id", "right_capture_id":
			resolve = func(id string) error { return in.blob("portal-pages", id) }
		case "schedule_id":
			resolve = in.schedule
		default:
			continue
		}
		ids, ok := item.([]any)
		if !ok {
			ids = []any{item}
		}
		for _, raw := range ids {
			id, _ := raw.(string)
			if !snapshot.DigestPattern.MatchString(id) {
				return invalid("expected a SHA-256 dependency ID")
			}
			if err := resolve(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// Mobility snapshots live in separate namespaces. Source IDs come from the
// validated typed reader results, never from arbitrary archive path fields.
func (in inputs) collect(value any, fields map[string]any) error {
	switch v := value.(type) {
	case service.FlowResult:
		id := v.Evidence.Query.SnapshotID
		prefix := "flows/" + id + "/"
		if err := in.add(in.root, prefix+"index.json", id); err != nil {
			return err
		}
		files, err := v.Evidence.Inputs.ReplayFiles()
		if err != nil {
			return err
		}
		for name, digest := range files {
			if err := in.add(in.root, prefix+name, digest); err != nil {
				return err
			}
		}
		return nil
	case service.GaugeResult:
		if err := in.snapshot("gauges/", v.Request.InventoryID); err != nil {
			return err
		}
		return in.snapshot("gauges/", v.Request.ProfileID)
	case service.TrafficResult:
		q := v.Evidence.Request
		for _, id := range []string{q.SnapshotID, q.MetadataID, q.GeometryID} {
			if id != "" {
				if err := in.snapshot("traffic/", id); err != nil {
					return err
				}
			}
		}
		return nil
	default:
		return in.refs(fields)
	}
}

func dependencies(root, layers, tool string, request []byte, value any) ([]file, error) {
	if layers == "" || tool != "join_gtfs_context" {
		layers = root
	}
	in := inputs{root, layers, map[string]file{}}
	var fields map[string]any
	if json.Unmarshal(request, &fields) != nil {
		return nil, invalid("invalid replay request")
	}
	if err := in.collect(value, fields); err != nil {
		return nil, err
	}
	if tool == "gtfs_route_reliability" || tool == "get_gtfs_history" {
		if err := in.history(request, tool == "gtfs_route_reliability"); err != nil {
			return nil, err
		}
	}
	if len(in.files) == 0 || len(in.files) > maxFiles {
		return nil, invalid("expected a nonempty bounded dependency list")
	}
	files := make([]file, 0, len(in.files))
	for _, v := range in.files {
		files = append(files, v)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}
