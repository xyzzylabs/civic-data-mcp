// Package noise implements the Barcelona monthly LAeq minute export.
package noise

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const (
	Zone    = "Europe/Madrid"
	Parser  = "bcn-laeq-minute/v1"
	Header  = "Timestamp_UTC,Timestamp_local,Id_Instal,Nivell_LAeq_1min"
	dataset = "919d1ce6-6d42-4feb-b2db-3a68ff065b7c"
)

type Manifest = snapshot.Manifest
type Hour = snapshot.Hour
type Error = snapshot.Error

var Profile = snapshot.Adapter{Zone: Zone, Describe: describe, Read: func(f *os.File, m *Manifest, start, end time.Time) (any, error) { return parse(f, m, start, end) }}

// Keep the original presence-only profile available for reproducible imports.
var LevelProfile = snapshot.Adapter{Zone: Zone, Read: Profile.Read, Describe: func(p snapshot.Pin, start time.Time) (Manifest, error) {
	m, err := describe(p, start)
	if err != nil {
		return m, err
	}
	m.Transform = snapshot.LevelTransform
	m.IndexSchema = "Elapsed hours with sorted reporting IDs, row counts and per-ID minute value ranges"
	m.Measurement = "Minute LAeq minima and maxima in source units (dB inferred). Scale and calibration unverified."
	return m, nil
}}

var namePattern = regexp.MustCompile(`^[0-9]{4}_[0-9]{2}[A-Za-z]{3}_XarxaSoroll_EqMonitor_Dades_1Min\.zip$`)
var resource = regexp.MustCompile(`^/data/dataset/` + dataset + `/resource/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/download$`)
var catalogue = regexp.MustCompile(`^/[a-z]{2}/catalogo/[a-z0-9-]+$`)

func describe(p snapshot.Pin, start time.Time) (Manifest, error) {
	if !namePattern.MatchString(p.File) || !strings.HasPrefix(p.File, start.Format("2006_01")) {
		return Manifest{}, fail("unsupported_edition", "expected a Barcelona minute LAeq ZIP for the requested month")
	}
	if p.Synthetic {
		return Manifest{
			Publisher: "Synthetic fixture", DatasetID: "synthetic-noise", DistributionID: "synthetic",
			Input:    snapshot.Pin{File: p.File, SHA256: p.SHA256, Synthetic: true},
			FinalURL: "not applicable", Rights: "Generated test inputs only.",
			Member: strings.TrimSuffix(p.File, ".zip") + ".csv", Columns: Header, Encoding: "UTF-8",
			Measurement: "Synthetic minute LAeq in dB", Parser: Parser,
		}, nil
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Scheme != "https" || u.Host != "opendata-ajuntament.barcelona.cat" || !resource.MatchString(u.Path) {
		return Manifest{}, fail("unsupported_edition", "expected a municipal noise distribution")
	}
	p.URL = "https://" + u.Host + u.Path
	if p.Catalogue != "" {
		c, e := url.Parse(p.Catalogue)
		if e != nil || len(c.Path) > 1024 || c.Scheme != "https" || c.Host != "datos.gob.es" || !catalogue.MatchString(c.Path) {
			return Manifest{}, fail("invalid_manifest", "unexpected catalogue reference")
		}
		p.Catalogue = "https://" + c.Host + c.Path
	}
	return Manifest{
		Publisher: "Ajuntament de Barcelona", DatasetID: dataset, DistributionID: resource.FindStringSubmatch(u.Path)[1],
		Input: p, FinalURL: "unknown", Rights: "Redistribution terms unverified. Local analysis only.",
		Member: strings.TrimSuffix(p.File, ".zip") + ".csv", Columns: Header, Encoding: "UTF-8",
		Measurement: "LAeq, 1 minute (dB inferred from field name). Numeric presence only. Scale and calibration unverified.",
		Parser:      Parser,
	}, nil
}

func fail(code, message string) error { return &snapshot.Error{Code: code, Message: message} }
func rowError(n int, detail string) error {
	return fail("schema_changed", fmt.Sprintf("CSV line %d: %s", n, detail))
}
func Month(month string) (time.Time, time.Time, error) { return snapshot.Month(month, Zone) }
