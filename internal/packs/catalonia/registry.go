// Package catalonia shares the reviewed municipal releases between acquisition
// and offline joins without depending on the acquisition or geometry engines.
package catalonia

import (
	"embed"
	"encoding/json"
	"reflect"
	"strings"
	"sync"

	"github.com/xyzzylabs/civic-data-mcp/internal/snapshot"
)

//go:embed *.json
var Files embed.FS

type release struct {
	DatasetID string           `json:"dataset_id"`
	Publisher string           `json:"publisher"`
	Input     snapshot.Pin     `json:"input"`
	Month     string           `json:"month"`
	Profile   snapshot.Profile `json:"profile"`
}

var releases = sync.OnceValue(func() map[string]release {
	pins := map[string]release{}
	files, err := Files.ReadDir(".")
	if err != nil {
		return nil
	}
	for _, f := range files {
		raw, err := Files.ReadFile(f.Name())
		var doc struct {
			City    string    `json:"city"`
			Sources []release `json:"sources"`
		}
		if err != nil || json.Unmarshal(raw, &doc) != nil || doc.City+".json" != f.Name() {
			return nil
		}
		for _, s := range doc.Sources {
			s.Profile.City = doc.City
			pins[s.Input.File] = s
		}
	}
	return pins
})

// Kind binds column positions, station selections and geography to the actual
// reviewed inputs. Operator-defined tables can reuse labels without acquiring
// the semantics of these releases.
func Kind(m snapshot.Manifest) string {
	s, ok := releases()[m.Input.File]
	if !ok || m.Profile == nil || m.Input != s.Input || m.DatasetID != s.DatasetID || m.DeclaredMonth != s.Month || m.Publisher != s.Publisher || !reflect.DeepEqual(*m.Profile, s.Profile) {
		return ""
	}
	kind, _ := strings.CutPrefix(s.DatasetID, "pack:"+s.Profile.City+":")
	return kind
}
