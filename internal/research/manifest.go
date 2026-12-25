package research

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const Schema = "civic-research/v1"

// PanelVersion tracks the source-to-panel transformation independently of
// downstream operator tools. Bump when changing panel semantics or bytes.
const PanelVersion = "0.23.0"
const zone = "Europe/Madrid"
const boundaryFile = "BarcelonaCiutat_Districtes.json"
const registerFile = "XarxaSoroll_EquipsMonitor_Soroll.csv"
const maxManifest = 2 << 20
const maxInput = 128 << 20
const maxTable = 384 << 20

type Input struct {
	File       string `json:"file"`
	SHA        string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	URL        string `json:"url"`
	Catalogue  string `json:"catalogue"`
	AccessDate string `json:"access_date"`
}
type Month struct {
	Name    string            `json:"month"`
	Noise   *Input            `json:"noise"`
	Status  *Input            `json:"bicing_status"`
	Info    *Input            `json:"bicing_info"`
	Missing map[string]string `json:"missing,omitempty"`
}
type Plan struct {
	Schema   string  `json:"schema"`
	Boundary Input   `json:"boundary"`
	Register Input   `json:"equipment"`
	Months   []Month `json:"months"`
}

func problem(code, msg string) error { return &snapshot.Error{Code: code, Message: msg} }
func invalid(msg string) error       { return problem("invalid_request", msg) }
func mismatch() error {
	return problem("digest_mismatch", "research input or output differs from its pinned size or SHA-256")
}
func fileReader(path string, limit int64) (*os.File, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, problem("missing_file", "required research file unavailable")
	}
	if !st.Mode().IsRegular() || st.Size() < 1 || st.Size() > limit {
		return nil, problem("unsupported_format", "expected a bounded regular research file")
	}
	return os.Open(path)
}
func readFile(path string, limit int64) ([]byte, error) {
	f, e := fileReader(path, limit)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, mismatch()
	}
	return b, e
}
func fileHash(path string, limit int64) (string, int64, error) {
	f, e := fileReader(path, limit)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, limit+1))
	if n > limit {
		return "", 0, mismatch()
	}
	return hex.EncodeToString(h.Sum(nil)), n, e
}
func (p Input) verify(root string) error {
	h, n, e := fileHash(filepath.Join(root, p.File), maxInput)
	if e != nil {
		return e
	}
	if n != p.Bytes || h != p.SHA {
		return mismatch()
	}
	return nil
}
func (p Input) valid() bool {
	_, err := time.Parse(time.DateOnly, p.AccessDate)
	return err == nil && p.Bytes > 0 && p.Bytes <= maxInput && snapshot.DigestPattern.MatchString(p.SHA) && strings.HasPrefix(p.URL, "https://opendata-ajuntament.barcelona.cat/") && strings.HasPrefix(p.Catalogue, "https://")
}

var channelPatterns = []*regexp.Regexp{
	regexp.MustCompile("^[A-Za-z]{3}_XarxaSoroll_EqMonitor_Dades_1Min[.]zip$"),
	regexp.MustCompile("^_[A-Za-z]+_BicingNou_ESTACIONS[.]7z$"),
	regexp.MustCompile("^_[A-Za-z]+_BicingNou_INFORMACIO[.]7z$"),
}

func (p Plan) validate() error {
	if p.Schema != Schema || len(p.Months) < 1 || len(p.Months) > 24 || !p.Boundary.valid() || p.Boundary.File != boundaryFile || !p.Register.valid() || p.Register.File != registerFile {
		return invalid("expected civic-research/v1 with boundary, equipment and 1..24 months")
	}
	prev := ""
	for _, m := range p.Months {
		start, end, err := snapshot.Month(m.Name, zone)
		if err != nil || prev != "" && m.Name != prev {
			return invalid("research months must be consecutive, including gaps")
		}
		prev = end.Format("2006-01")
		prefix := start.Format("2006_01")
		if (m.Status == nil) != (m.Info == nil) {
			return invalid("Bicing requires both status and station metadata or an explicit gap for both")
		}
		absent := 0
		for i, in := range []*Input{m.Noise, m.Status, m.Info} {
			if in == nil {
				k := []string{"noise", "bicing_status", "bicing_info"}[i]
				if strings.TrimSpace(m.Missing[k]) == "" || len(m.Missing[k]) > 240 {
					return invalid("explicit reason required for each missing monthly source")
				}
				absent++
				continue
			}
			if !in.valid() || !strings.HasPrefix(in.File, prefix) || !channelPatterns[i].MatchString(strings.TrimPrefix(in.File, prefix)) {
				return invalid("invalid source role, month, digest or provenance")
			}
		}
		if absent != len(m.Missing) {
			return invalid("unexpected missing source declaration")
		}
	}
	return nil
}
func loadPlan(file string) (Plan, error) {
	var p Plan
	b, e := readFile(file, maxManifest)
	if e != nil {
		return p, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(new(any)) != io.EOF {
		return p, invalid("invalid research manifest")
	}
	return p, p.validate()
}
func (m Month) verify(root string) error {
	for _, p := range []*Input{m.Noise, m.Status, m.Info} {
		if p != nil {
			if err := p.verify(root); err != nil {
				return fmt.Errorf("%s: %w", p.File, err)
			}
		}
	}
	return nil
}
func loadMonth(ctx context.Context, root string, m Month) (time.Time, [2]Channel, error) {
	start, end, _ := snapshot.Month(m.Name, zone)
	var c [2]Channel
	if err := m.verify(root); err != nil {
		return start, c, err
	}
	var err error
	if m.Noise != nil {
		c[0], err = Noise(ctx, filepath.Join(root, m.Noise.File), filepath.Join(root, registerFile), start, end)
		if err != nil {
			return start, c, err
		}
	} else {
		c[0].UnknownReason = "missing_noise_archive"
	}
	if m.Status != nil && m.Info != nil {
		c[1], err = Bikes(ctx, filepath.Join(root, m.Status.File), filepath.Join(root, m.Info.File), start, end)
		if err != nil {
			return start, c, err
		}
	} else {
		c[1].UnknownReason = "missing_bicing_pair"
	}
	return start, c, m.verify(root)
}
