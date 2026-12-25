package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
)

const districtCount = 10

type district struct {
	code, name string
	polygon    geom.Geometry
	shape      geom.PreparedGeometry
	cells      int
}

type cell struct {
	id                string
	east, north       int
	owner, candidates int
	overlap           float64
	jointHours        int
}

func readBoundary(path, pin string) ([]district, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if err != nil || len(b) > 16<<20 || snapshot.Hash(b) != pin {
		return nil, errors.New("boundary digest or size mismatch")
	}
	var raw []struct {
		Code string `json:"Codi_Districte"`
		Name string `json:"nom_districte"`
		WKT  string `json:"geometria_etrs89"`
	}
	if json.Unmarshal(b, &raw) != nil || len(raw) != districtCount {
		return nil, errors.New("expected ten districts")
	}
	var out []district
	for _, r := range raw {
		p, e := geom.UnmarshalWKT(r.WKT)
		if e != nil || !(p.IsPolygon() || p.IsMultiPolygon()) || p.IsEmpty() || strings.TrimSpace(r.Name) == "" {
			return nil, errors.New("invalid district geometry or name")
		}
		prepared, e := geom.Prepare(p)
		if e != nil {
			return nil, e
		}
		out = append(out, district{code: r.Code, name: r.Name, polygon: p, shape: prepared})
	}
	slices.SortFunc(out, func(a, b district) int { return strings.Compare(a.code, b.code) })
	for i, d := range out {
		if d.code != fmt.Sprintf("%02d", i+1) {
			return nil, errors.New("invalid or duplicate district code")
		}
	}
	return out, nil
}

// Every P0 square has one owner even if the centre is outside Barcelona.
// Pick the largest overlap in projected square metres. Keep exact touches
// as candidates and resolve exact ties by the lower district code.
func assign(c *cell, districts []district) error {
	x, y := float64(c.east-125), float64(c.north-125)
	square := geom.NewSingleRingPolygonXY(x, y, x+250, y, x+250, y+250, x, y+250, x, y).AsGeometry()
	for i, d := range districts {
		hit, err := d.shape.Intersects(square)
		if err != nil {
			return err
		}
		if !hit {
			continue
		}
		full, err := d.shape.Covers(square)
		if err != nil {
			return err
		}
		area := 62500.0
		if !full {
			clipped, err := geom.Intersection(square, d.polygon)
			if err != nil {
				return err
			}
			area = clipped.Area()
			if !isArea(area) {
				return errors.New("invalid district overlap")
			}
		}
		if c.candidates == 0 || area > c.overlap || (area == c.overlap && d.code < districts[c.owner].code) {
			c.owner, c.overlap = i, area
		}
		c.candidates++
	}
	if c.candidates == 0 {
		return errors.New("grid cell outside the pinned districts")
	}
	districts[c.owner].cells++
	return nil
}

func isArea(a float64) bool {
	return !math.IsNaN(a) && a >= 0 && a <= 62500.001
}
