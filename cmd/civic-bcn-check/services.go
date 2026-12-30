package main

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/fileprobe"
)

// Reviewed bindings to the municipal geoportal. No redirect, XML link,
// catalogue field or caller argument chooses a network host or path.
type binding struct{ slug, format, code, layer string }

var servicesByID = map[string]binding{
	"aaa4c3f0-f839-4c41-a7fc-5976ca748dce": {"mapa-acustic-wms", "WMS", "WMSMAPAACUSTIC", "Mapa_acustic"},
	"b74bffeb-dd0c-4a2a-92b7-ca552023b093": {"mapa-base-de-vialitat", "WMS", "WMSVIALITAT", "Vialitat"},
	"28a5e3df-1b88-40ce-997c-2d72f28f89e0": {"mapa-base-guia", "WMTS", "WMTSBASEGUIA", "Base_Guia"},
	"ea17cb11-998a-4504-bd2c-2bf5a1d73a09": {"mapa-base-topografic", "WMS", "WMSTOPOGRAFIC", "Topografic"},
	"483d22f8-9eb4-441a-9f11-928c310a9ce3": {"mapa-construccions-poblament-wms", "WMS", "WMSCONSTRUCCIONS", "Construccions"},
	"c56b63f7-b3a6-4061-a50e-05c0aa3eb19f": {"mapa-energia-teleco-wms", "WMS", "WMSENERGIATELECO", "Energia_-_Telecomunicacions"},
	"037647f5-19f6-4417-8d44-4379936984f0": {"mapa-hidrografia-obres-wms", "WMS", "WMSHIDROGRAFIA", "Hidrografia"},
	"c92e568e-e26f-4be4-bc8e-c9fb60dc00cc": {"mapa-orografia-relleu-wms", "WMS", "WMSOROGRAFIA", "Orografia_-_Relleu6"},
	"c8dffe0d-fbb8-4809-bec2-9f3bd965c919": {"mapa-planol-ciutat-bcn-wms", "WMS", "proxy", "PLANOLBCN_WEB"},
	"aebb592b-8f79-4f90-96f1-6c0de76e2a91": {"mapa-serveis-publics-wms", "WMS", "WMSSERVEISPUBLICS", "Serveis_públics"},
	"2a027edc-c24d-46a5-9fc7-6506863df996": {"mapa-urbanistic", "WMS", "WMSURBANISME", "Urbanisme"},
	"c4aa483a-2450-43ce-98c1-e63e5fc0741d": {"mapa-vegetacio-wms", "WMS", "WMSVEGETACIO", "Vegetacio"},
	"c4b4886c-2356-4d7a-967e-81293d6f0a87": {"servei-cataleg-metadades-csw", "XML", "CSWAJBCN", ""},
}

func (b binding) endpoint() string {
	if b.code == "proxy" {
		return "https://geo.bcn.cat/mapproxy/service"
	}
	return "https://w133.bcn.cat/" + b.code + "/service.svc/get"
}

type serviceInfo struct {
	Version  string   `json:"version"`
	Layers   int      `json:"named_layers"`
	Layer    string   `json:"requested_layer,omitempty"`
	Outcomes []string `json:"sample_outcomes"`
}

type serviceQuery struct {
	query         string
	width, height int
}

func (b binding) samples(s fileprobe.Service) []serviceQuery {
	if b.format == "XML" {
		if !slices.Contains(s.Operations, "GetRecords") {
			return nil
		}
		// The service requires the namespace even for a brief csw:Record.
		return []serviceQuery{{"service=CSW&version=2.0.2&request=GetRecords&resultType=results&typeNames=csw:Record&namespace=xmlns(csw=http://www.opengis.net/cat/csw/2.0.2)&elementSetName=brief&maxRecords=2&startPosition=1", 0, 0}}
	}
	if !slices.Contains(s.Formats, "image/png") {
		return nil
	}
	q := url.Values{"SERVICE": {b.format}, "VERSION": {s.Version}, "FORMAT": {"image/png"}}
	if b.format == "WMTS" && slices.Contains(s.Operations, "GetTile") {
		for _, t := range s.TileSets {
			if t.Layer != b.layer {
				continue
			}
			q.Set("REQUEST", "GetTile")
			q.Set("LAYER", t.Layer)
			q.Set("STYLE", t.Style)
			q.Set("TILEMATRIXSET", t.Set)
			q.Set("TILEMATRIX", t.Matrix)
			q.Set("TILEROW", strconv.Itoa(t.Row))
			q.Set("TILECOL", strconv.Itoa(t.Column))
			return []serviceQuery{{q.Encode(), t.Width, t.Height}}
		}
	}
	if b.format != "WMS" || !slices.Contains(s.Operations, "GetMap") || !slices.ContainsFunc(s.Layers, func(l fileprobe.Layer) bool {
		return l.Name == b.layer && slices.Contains(l.CRS, "EPSG:25831")
	}) {
		return nil
	}
	q.Set("REQUEST", "GetMap")
	q.Set("LAYERS", b.layer)
	q.Set("STYLES", "")
	q.Set("TRANSPARENT", "TRUE")
	q.Set("CRS", "EPSG:25831")
	q.Set("WIDTH", "512")
	q.Set("HEIGHT", "512")
	// Projected metres, east then north. Include a second scale and a
	// waterfront window for sparse layers. Stop on the first nonblank image.
	windows := []string{"430150,4582250,430250,4582350", "429900,4582000,430500,4582600", "431400,4580000,432400,4581000"}
	var out []serviceQuery
	for _, box := range windows {
		q.Set("BBOX", box)
		out = append(out, serviceQuery{q.Encode(), 512, 512})
	}
	return out
}

func (s *session) checkService(row *observation, d dataset) error {
	if len(row.Attempts) == 0 || slices.ContainsFunc(row.Attempts, func(a attempt) bool { return a.Reason != "redirect_blocked" }) {
		return nil
	}
	for _, r := range d.Resources {
		b, ok := servicesByID[r.ID]
		if !ok || b.slug != d.Name || !public(r) || r.Format != b.format {
			continue
		}
		kind, version := b.format, "1.3.0"
		switch kind {
		case "XML":
			kind, version = "CSW", "2.0.2"
		case "WMTS":
			version = "1.0.0"
		}
		a := attempt{ID: r.ID, Format: strings.ToLower(kind), Via: "geoportal", Level: "review"}
		if err := s.sampleService(&a, b, kind, version); err != nil {
			return err
		}
		row.Attempts = append(row.Attempts, a)
		if a.Level != "review" {
			row.Level, row.Selected = a.Level, r.ID
		}
		break
	}
	return nil
}

func (s *session) sampleService(a *attempt, b binding, kind, version string) error {
	read := func(query string) ([]byte, string, error) {
		address := b.endpoint() + "?" + query
		rec, data, err := s.get("geo-"+digest([]byte(address)), address, 2<<20, resource{})
		if err != nil {
			return nil, "", err
		}
		a.Receipts = append(a.Receipts, rec)
		if rec.Problem != "" {
			return nil, rec.Problem, nil
		}
		if rec.Status != 200 || !rec.Complete {
			return nil, "incomplete_response", nil
		}
		return data, "", nil
	}
	raw, problem, err := read(fmt.Sprintf("SERVICE=%s&REQUEST=GetCapabilities&VERSION=%s", kind, version))
	if err != nil {
		return err
	}
	if problem != "" {
		a.Reason = problem
		return nil
	}
	caps, err := fileprobe.Capabilities(raw, a.Format)
	if err != nil || caps.Version != version {
		a.Reason = "invalid_capabilities"
		return nil
	}
	a.Service = &serviceInfo{Version: version, Layers: len(caps.Layers), Outcomes: []string{}}
	a.Level, a.Reason = "structure", "capabilities_only"
	for _, q := range b.samples(caps) {
		a.Service.Layer = b.layer
		data, reason, err := read(q.query)
		if err != nil {
			return err
		}
		if reason != "" {
			a.Service.Outcomes = append(a.Service.Outcomes, reason)
			a.Reason = reason
			break
		}
		if kind == "CSW" {
			n, e := fileprobe.CatalogueRecords(data)
			a.Reason = "invalid_catalogue_sample"
			if e == nil && n >= 1 && n <= 2 {
				a.Level, a.Observed, a.Reason = "catalogue", n, "catalogue_records"
			}
		} else {
			level, n, why := fileprobe.MapImage(data, q.width, q.height)
			a.Reason = why
			if level == "map" {
				a.Level, a.Observed = level, n
			}
			a.Service.Outcomes = append(a.Service.Outcomes, why)
			if level == "blank" {
				continue
			}
			break
		}
		a.Service.Outcomes = append(a.Service.Outcomes, a.Reason)
		break
	}
	return nil
}
