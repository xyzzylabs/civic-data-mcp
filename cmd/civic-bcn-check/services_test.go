package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func serviceFixture(t *testing.T, code string, first *http.Response, replies ...*http.Response) (*session, catalog, replay) {
	t.Helper()
	for id, b := range servicesByID {
		if b.code != code {
			continue
		}
		r := example(id)
		r.Format = b.format
		c, p := fixture(r)
		c.Result.Results[0].Name = b.slug
		s := &session{dir: t.TempDir(), services: true}
		s.client = &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: trip(func(req *http.Request) (*http.Response, error) {
				s.next = time.Time{}
				if s.calls == 1 && req.URL.String() == r.URL {
					return first, nil
				}
				route := "https://w133.bcn.cat/" + code + "/service.svc/get?"
				if code == "proxy" {
					route = "https://geo.bcn.cat/mapproxy/service?"
				}
				i := s.calls - 2
				if i < 0 || i >= len(replies) || !strings.HasPrefix(req.URL.String(), route) || req.Method != "GET" || req.Header.Get("Range") != "" {
					t.Fatal("unexpected service request")
				}
				return replies[i], nil
			}),
		}
		return s, c, p
	}
	t.Fatal("missing service binding")
	return nil, catalog{}, replay{}
}

func blockedLink() *http.Response {
	r := response(302, "")
	r.Header.Set("Location", "https://unused.invalid/redirect")
	return r
}

// Exercise the operator's complete catalogue path, then replay without a client.
func serviceSample(t *testing.T, code string, replies ...*http.Response) (attempt, []url.Values) {
	t.Helper()
	s, c, p := serviceFixture(t, code, blockedLink(), replies...)
	raw, old := encode(c), encode(p)
	live, e := s.run(raw, old)
	if e != nil || !live.Services || live.Schema != "bcn-availability/v2" || len(live.Rows) != 1 || len(live.Rows[0].Attempts) != 2 ||
		s.calls != 1+len(replies) || bytes.Contains(encode(live), []byte("unused.invalid")) {
		t.Fatal(live, e)
	}
	a := live.Rows[0].Attempts[1]
	if a.Via != "geoportal" || len(a.Receipts) != len(replies) || live.Missing[a.Level] != 1 {
		t.Fatal(a)
	}
	var queries []url.Values
	for _, r := range a.Receipts {
		u, err := url.Parse(r.URL)
		if err != nil {
			t.Fatal(err)
		}
		queries = append(queries, u.Query())
	}
	if queries[0].Get("REQUEST") != "GetCapabilities" {
		t.Fatal(queries)
	}
	s.client = nil
	if offline, e := s.run(raw, old); e != nil || !reflect.DeepEqual(live, offline) {
		t.Fatal("offline replay differs", e)
	}
	last := a.Receipts[len(replies)-1]
	if last.Bytes > 0 {
		file := filepath.Join(s.dir, "geo-"+digest([]byte(last.URL))+".bin")
		if err := os.WriteFile(file, make([]byte, last.Bytes), 0600); err != nil {
			t.Fatal(err)
		}
		if _, e := s.run(raw, old); !errors.Is(e, invalid) {
			t.Fatal("accepted altered service sample", e)
		}
	}
	return a, queries[1:]
}

func servicePNG(t *testing.T, size int, blank bool) *http.Response {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	if !blank {
		img.Set(1, 1, color.White)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return response(200, b.String())
}

const serviceWMS = `<WMS_Capabilities version="1.3.0"><Capability>
<Request><GetMap><Format>image/png</Format><OnlineResource href="https://unused.invalid/link"/></GetMap></Request>
<Layer><CRS>EPSG:25831</CRS><Layer><Name>Vialitat</Name></Layer></Layer></Capability></WMS_Capabilities>`

func TestServiceWMS(t *testing.T) {
	a, q := serviceSample(t, "WMSVIALITAT", response(200, serviceWMS), servicePNG(t, 512, true), servicePNG(t, 512, false))
	if a.Level != "map" || a.Observed != 1 || !slices.Equal(a.Service.Outcomes, []string{"transparent_map_image", "nonuniform_map_image"}) {
		t.Fatal(a)
	}
	for i, box := range []string{"430150,4582250,430250,4582350", "429900,4582000,430500,4582600"} {
		if q[i].Get("REQUEST") != "GetMap" || q[i].Get("LAYERS") != "Vialitat" || q[i].Get("CRS") != "EPSG:25831" || q[i].Get("BBOX") != box {
			t.Fatal(q)
		}
	}
}

func TestServiceWMTS(t *testing.T) {
	const caps = `<Capabilities xmlns="http://www.opengis.net/wmts/1.0" version="1.0.0">
 <OperationsMetadata><Operation name="GetTile"/></OperationsMetadata><Contents>
 <Layer><Identifier>Base_Guia</Identifier><Format>image/png</Format><Style><Identifier>base</Identifier></Style>
 <TileMatrixSetLink><TileMatrixSet>local</TileMatrixSet></TileMatrixSetLink></Layer>
 <TileMatrixSet><Identifier>local</Identifier><SupportedCRS>EPSG:3857</SupportedCRS>
 <TileMatrix><Identifier>near</Identifier><ScaleDenominator>35000</ScaleDenominator>
 <TopLeftCorner>220000 5085000</TopLeftCorner><TileWidth>256</TileWidth><TileHeight>256</TileHeight>
 <MatrixWidth>20</MatrixWidth><MatrixHeight>10</MatrixHeight></TileMatrix></TileMatrixSet>
 </Contents></Capabilities>`
	a, q := serviceSample(t, "WMTSBASEGUIA", response(200, caps), servicePNG(t, 256, false))
	want := url.Values{
		"REQUEST": {"GetTile"}, "LAYER": {"Base_Guia"}, "STYLE": {"base"},
		"SERVICE": {"WMTS"}, "VERSION": {"1.0.0"}, "FORMAT": {"image/png"},
		"TILEMATRIXSET": {"local"}, "TILEMATRIX": {"near"}, "TILECOL": {"8"}, "TILEROW": {"5"},
	}
	if a.Level != "map" || a.Observed != 1 || !reflect.DeepEqual(q[0], want) {
		t.Fatal(a, q)
	}
}

func TestServiceCSW(t *testing.T) {
	const caps = `<Capabilities xmlns="http://www.opengis.net/cat/csw/2.0.2" version="2.0.2"><OperationsMetadata><Operation name="GetRecords"/></OperationsMetadata></Capabilities>`
	const result = `<GetRecordsResponse xmlns="http://www.opengis.net/cat/csw/2.0.2" xmlns:dc="http://purl.org/dc/elements/1.1/">
 <SearchResults numberOfRecordsMatched="42"><BriefRecord><dc:identifier>x</dc:identifier></BriefRecord></SearchResults></GetRecordsResponse>`
	a, q := serviceSample(t, "CSWAJBCN", response(200, caps), response(200, result))
	if a.Level != "catalogue" || a.Observed != 1 || q[0].Get("request") != "GetRecords" || q[0].Get("maxRecords") != "2" ||
		q[0].Get("namespace") != "xmlns(csw=http://www.opengis.net/cat/csw/2.0.2)" {
		t.Fatal(a, q)
	}
	a, _ = serviceSample(t, "CSWAJBCN", response(200, caps), response(200, "<ExceptionReport/>"))
	if a.Level != "structure" || a.Observed != 0 || a.Reason != "invalid_catalogue_sample" {
		t.Fatal(a)
	}
}

func TestServiceRefusals(t *testing.T) {
	a, _ := serviceSample(t, "proxy", blockedLink())
	if a.Reason != "redirect_blocked" || a.Level != "review" {
		t.Fatal(a)
	}
	a, _ = serviceSample(t, "WMSVIALITAT", response(200, serviceWMS), response(403, ""))
	if a.Level != "structure" || a.Observed != 0 || a.Reason != "http" {
		t.Fatal(a)
	}

	cooldown := response(429, "")
	cooldown.Header.Set("Retry-After", "180")
	for _, tc := range []struct {
		name  string
		first *http.Response
		setup func(*session, *dataset)
		calls int
		level string
	}{
		{"off", blockedLink(), func(s *session, _ *dataset) { s.services = false }, 1, "review"},
		{"wrong slug", blockedLink(), func(_ *session, d *dataset) { d.Name = "other" }, 1, "review"},
		{"external URL", blockedLink(), func(_ *session, d *dataset) { d.Resources[0].URL = "https://unused.invalid/" }, 0, ""},
		{"restricted", blockedLink(), func(_ *session, d *dataset) { d.Resources[0].Token = "Yes" }, 0, "restricted"},
		{"forbidden", response(403, ""), nil, 1, "review"},
		{"cooldown", cooldown, nil, 1, "review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c, p := serviceFixture(t, "WMSVIALITAT", tc.first)
			if tc.setup != nil {
				tc.setup(s, &c.Result.Results[0])
			}
			out, e := s.run(encode(c), encode(p))
			if s.calls != tc.calls || tc.level == "" && !errors.Is(e, invalid) || tc.level != "" && (e != nil || out.Counts[tc.level] != 1) {
				t.Fatal(e, s.calls, out)
			}
		})
	}
}
