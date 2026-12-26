package explore

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

// First matching label wins. Topics are deterministic search aids, not
// official classifications or judgments of data compatibility.
type topic struct{ name, words string }

var topics = []topic{
	{"noise", "noise soroll ruido шум sonor sonores acustica acustic"},
	{"weather", "weather xema meteocat meteorologia meteorologiques meteorologica precipitation temperature meteo meteorological meteorologique temperatura погода"},
	{"air", "air aire pollution contaminants atmosferica contaminacio загрязнение"},
	{"education", "education educacio centreseducatius ensenyament escoles escola schools school educatius universitat centresdocents colegios школы"},
	{"mobility", "mobilitat movilidad mobility mitms trafico traffic transit transport bicing bikes bike bicycle bicycles bicicletes tren trens ferrocarrils viatges aforaments carreteres estacions renfe fgc incidencies trams bus tram railway vessels passengers vehicles транспорт"},
	{"energy", "electricity electricitat electricidad electric energia energy gas combustibles consum carburants"},
	{"geography", "districts district districtes carreter municipis carrers adreces barris geography boundary boundaries codis addresses landmarks streets territorial map mapa"},
	{"culture", "culture cultura concerts concert festivals festival agenda festivities festes holidays festius museus biblioteques bibliotecas sports esport"},
	{"population", "population poblacio demografia demographic habitants padro naixements defuncions residents"},
	{"housing", "habitatge habitatges vivienda housing lloguer rental cadastre"},
	{"health", "salut hospitals hospital health sanitat covid sanitaria"},
	{"economy", "pressupost economia economic economics ocupacio ocupados contractes atur treball salari renda empreses turisme subvencions industria"},
	{"environment", "medi ambient aigua water residus trees arbrat natura vegetation forests biodiversitat ambiental incendis parcs"},
}

var topicOrder = func() map[string]int {
	order := map[string]int{}
	for i, t := range topics {
		for _, term := range strings.Fields(t.words) {
			if _, known := order[term]; !known {
				order[term] = i
			}
		}
	}
	return order
}()

func classify(h Hit) string {
	choice := len(topics)
	for _, word := range strings.Fields(catalog.Normalize(strings.Join([]string{h.SourceKey, h.Title, h.DatasetID}, " "))) {
		if i, ok := topicOrder[word]; ok {
			choice = min(choice, i)
		}
	}
	if choice < len(topics) {
		return topics[choice].name
	}
	return "other"
}

func (f Filters) matches(h Hit) bool {
	return (f.City == "" || h.City == f.City) && (f.Month == "" || h.Month == f.Month) &&
		(f.Year == "" || h.Year == f.Year || h.Year == "" && strings.HasPrefix(h.Month, f.Year+"-")) &&
		(f.Origin == "" || h.Origin == f.Origin) && (f.Category == "" || h.Category == f.Category)
}

type Category struct {
	Name    string         `json:"category"`
	Count   int            `json:"entries"`
	Origins map[string]int `json:"by_origin"`
	Portals map[string]int `json:"by_portal"`
}
type CategoryPage struct {
	DirectoryID  string     `json:"directory_id,omitempty"`
	Total        int        `json:"entries"`
	PackReleases int        `json:"pack_releases"`
	PackSeries   int        `json:"pack_series_without_release"`
	CatalogID    string     `json:"catalog_id,omitempty"`
	Problems     int        `json:"unreadable_manifests,omitempty"`
	Categories   []Category `json:"categories"`
	Note         string     `json:"note"`
}

func (e engine) categories(ctx context.Context, root string, f Filters) (CategoryPage, error) {
	if err := f.normalize(); err != nil {
		return CategoryPage{}, err
	}
	idx, err := e.local(ctx, root, f)
	if err != nil {
		return CategoryPage{}, err
	}
	out := CategoryPage{DirectoryID: f.DirectoryID, CatalogID: idx.page.CatalogID, Problems: idx.page.Problems, Categories: []Category{}, Note: "Topics are inferred from names. Counts include separate editions and catalog entries, not distinct datasets. Installed pins are folded into their pack entry."}
	groups := map[string]*Category{}
	for _, v := range idx.rows {
		if !f.matches(v.Hit) {
			continue
		}
		out.Total++
		if v.Origin == "pack" {
			if v.SourceKey == "" {
				out.PackSeries++
			} else {
				out.PackReleases++
			}
		}
		c := groups[v.Category]
		if c == nil {
			c = &Category{Name: v.Category, Origins: map[string]int{}, Portals: map[string]int{}}
			groups[v.Category] = c
		}
		c.Count++
		c.Origins[v.Origin]++
		if v.Portal != "" {
			c.Portals[v.Portal]++
		}
	}
	for _, c := range groups {
		out.Categories = append(out.Categories, *c)
	}
	slices.SortFunc(out.Categories, func(a, b Category) int { return cmp.Compare(a.Name, b.Name) })
	return bounded(out)
}

func score(r *record, words []string, text string, recommend bool) bool {
	if r.Origin == "live" {
		r.Reasons = []string{"publisher_search"}
		r.score = 35
		return true
	}
	if r.Status == "installed" || r.Status == "sampled" || r.Status == "local_pin" {
		r.score = 5
	}
	if text == "" {
		return true
	}
	if text == r.TableID || text == r.SnapshotID || text == r.CaptureID || text == catalog.Normalize(r.SourceKey) || text == catalog.Normalize(r.DatasetID) || text == catalog.Normalize(r.Title) {
		r.score += 1000
		r.Reasons = []string{"exact_identifier_or_title"}
		return true
	}
	n := 0
	for _, word := range words {
		if strings.Contains(r.terms, " "+word+" ") {
			n++
			r.Reasons = append(r.Reasons, "term:"+word)
		}
	}
	if n == 0 || !recommend && n != len(words) {
		if len(words) == 1 && len([]rune(text)) >= 3 && strings.Contains(r.terms, text) {
			r.score += 10
			r.Reasons = []string{"partial_term"}
			return true
		}
		return false
	}
	r.score += n * 20
	if strings.Contains(r.terms, " "+text+" ") {
		r.score += 25
	}
	return true
}

func (e engine) rank(ctx context.Context, root string, q SearchRequest, recommend bool) (Page, error) {
	if err := q.normalize(); err != nil {
		return Page{}, err
	}
	text := catalog.Normalize(q.Query)
	if text == "" && q.Query != "" {
		return Page{}, invalid("expected searchable text")
	}
	var words []string
	for _, w := range strings.Fields(text) {
		if recommend && strings.Contains(" and the in a of to for about show compare where when with de en la el i y los las dels del les un per et в и по с за на для ", " "+w+" ") {
			continue
		}
		if !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	if len(words) > 24 || recommend && len(words) == 0 {
		return Page{}, invalid("use up to 24 meaningful search terms")
	}
	idx, err := e.local(ctx, root, q.Filters)
	if err != nil {
		return Page{}, err
	}
	if err = e.live(ctx, root, q, &idx); err != nil {
		return Page{}, err
	}
	candidates := idx.rows[:0]
	for _, r := range idx.rows {
		if !q.matches(r.Hit) || !score(&r, words, text, recommend) {
			continue
		}
		if recommend {
			if r.SourceKey != "" {
				r.score++
				r.Reasons = append(r.Reasons, "selected_pack")
			}
			switch r.Status {
			case "installed", "sampled", "local_pin":
				r.Reasons = append(r.Reasons, "local_reference")
			case "blocked", "empty", "unscanned", "requires_territory":
				r.score -= 10
				r.Reasons = append(r.Reasons, "availability_unconfirmed")
			}
			if len(r.Modes) > 0 {
				r.score += 2
				r.Reasons = append(r.Reasons, "profiled_fields")
			}
		}
		candidates = append(candidates, r)
	}
	idx.rows = candidates
	if !recommend {
		if e.useArchives(q) {
			if err := idx.addArchives(ctx, root, q, text, words); err != nil {
				var cause *snapshot.Error
				if q.Origin != "" || !errors.As(err, &cause) || cause.Code != "budget_exceeded" {
					return Page{}, err
				}
				idx.rows = candidates
				idx.page.ArchiveError = cause.Code
			}
		}
		idx.page.ByOrigin = make(map[string]int)
		for _, r := range idx.rows {
			idx.page.ByOrigin[r.Origin]++
		}
	}
	if recommend {
		idx.rows = representatives(candidates)
	}
	idx.page.Note = "Titles and fields are untrusted. Topics and keyword matches are discovery hints. A local reference is not verified coverage."
	if idx.page.ArchiveError != "" {
		idx.page.Note += " Archive pages exceeded the scan limit and are omitted. Pin one archive_capture_id to inspect a page."
	}
	if idx.page.ByOrigin["archive"] > 0 {
		idx.page.Note += " Archive matches group saved descriptions by identifier. Pass archive_record to search_archive for the selected observation and rights. Dates and coverage labels do not establish event time or location."
	}
	if recommend {
		idx.page.Note += " One matching edition per dataset, city and portal. Use search for other editions."
	}
	if len(q.LivePortals) > 0 {
		idx.page.Note += " Includes only the initial publisher page per portal. See live for omitted pages and failures."
	}
	return idx.finish(q.Offset, q.Limit)
}

// A question about more than one topic should not be answered with ten
// releases of a single series. Within a score, prefer later declared editions.
func representatives(rows []record) []record {
	positions := map[[3]string]int{}
	out := rows[:0]
	for _, r := range rows {
		k := [3]string{r.Portal, r.DatasetID, r.City}
		i, ok := positions[k]
		if !ok {
			positions[k] = len(out)
			out = append(out, r)
			continue
		}
		v := out[i]
		if r.score > v.score || r.score == v.score && cmp.Or(r.Month, r.Year) > cmp.Or(v.Month, v.Year) {
			out[i] = r
		}
	}
	return out
}

func (idx index) finish(offset, limit int) (Page, error) {
	if limit == 0 {
		limit = 10
	}
	slices.SortStableFunc(idx.rows, func(a, b record) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.DatasetID, b.DatasetID), cmp.Compare(a.SourceKey, b.SourceKey), cmp.Compare(a.SnapshotID, b.SnapshotID))
	})
	if n := idx.page.ByOrigin["archive"]; n > 0 && n < len(idx.rows) {
		idx.interleave()
	}
	idx.page.Total = len(idx.rows)
	first := min(len(idx.rows), offset)
	end := min(len(idx.rows), first+limit)
	idx.page.Matches = []Hit{}
	for _, r := range idx.rows[first:end] {
		idx.page.Matches = append(idx.page.Matches, r.Hit)
	}
	if end < len(idx.rows) {
		idx.page.Next = &end
	}
	return bounded(idx.page)
}
