package workflow

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/module"
)

func TestAnswerLanguage(t *testing.T) {
	type input struct {
		Question string `json:"question"`
		Language string `json:"language"`
	}
	id := strings.Repeat("a", 64)
	p := proposed{ID: id, Status: "ready", Tool: "join_sources", Arguments: record{"question": "planned"}, Sources: []record{{"dataset_id": "source[a]", "snapshot_id": id, "synthetic": true}}}
	plans, reads := 0, 0
	planner := module.ToolOf("plan_query", "plan", func(_ context.Context, _ string, q input) (proposed, error) {
		plans++
		if q != (input{"ruido", "es"}) {
			t.Fatal("matching language changed", q)
		}
		return p, nil
	})
	reader := module.ToolOf("join_sources", "join", func(_ context.Context, _ string, q question) (record, error) {
		reads++
		return record{"joint_buckets": 0, "buckets": 24, "evidence_id": id, "rules": []string{"rule <one>"}, "next_cursor": "opaque"}, nil
	})
	tools := Tools([]module.Tool{planner, reader})
	answer := tools[1]
	if planner.Input.Properties["answer_language"] != nil || tools[0].Input.Properties["request"].Properties["answer_language"] != nil {
		t.Fatal("presentation setting leaked into review schema")
	}
	raw := `{"question":"ruido","language":"es"`
	call := func(suffix string) Outcome {
		t.Helper()
		value, err := answer.Run("", []byte(raw+suffix+"}"))
		if err != nil {
			t.Fatal(err)
		}
		return value.(Outcome)
	}
	base := call("")
	if base.Answer != "All aligned layers reported in 0 of 24 time buckets. More pages are available." || base.Markdown != base.Answer+"\n\nMetric | Value\n--- | ---\nJoint buckets | 0\nTotal buckets | 24\n\n**Sources**\n- source&#91;a&#93; (`aaaaaaaaaaaa`)\n\n**Notes**\n- rule &lt;one&gt;" {
		t.Fatal("default changed", base)
	}
	for _, tc := range []struct{ lang, summary, limit, page, sources string }{
		{"en", "0 of 24", "contain gaps", "More pages", "Sources"},
		{"es", "0 de 24", "lagunas", "más páginas", "Fuentes"},
		{"ca", "0 de 24", "buits", "més pàgines", "Fonts"},
		{"ru", "0 из 24", "пропуски", "страницы", "Источники"},
	} {
		got := call(`,"answer_language":"` + tc.lang + `"`)
		if !strings.Contains(got.Answer, tc.summary) || !strings.Contains(got.Answer, tc.limit) || !strings.Contains(got.Answer, tc.page) || !strings.Contains(got.Markdown, "**"+tc.sources+"**") || !strings.Contains(got.Markdown, "rule &lt;one&gt;") || strings.Contains(got.Markdown, "[a]") {
			t.Fatal("inaccurate or unsafe localized presentation", tc.lang, got)
		}
		if tc.lang == "ru" && !strings.HasPrefix(got.Answer, "Использованы синтетические данные.") {
			t.Fatal("missing synthetic qualification")
		}
		got.Answer, got.Markdown = base.Answer, base.Markdown
		if !reflect.DeepEqual(got, base) {
			t.Fatal("localization changed the evidence", tc.lang)
		}
	}
	for _, suffix := range []string{`,"answer_language":"fr"`, `,"answer_language":"EN"`, `,"answer_language":null`, `,"answer_language":""`, `,"answer_language":"es","answer_language":"ca"`} {
		_, err := answer.Run("", []byte(raw+suffix+"}"))
		if e, ok := err.(*snapshot.Error); !ok || e.Code != "invalid_request" {
			t.Fatal("bad language accepted", suffix, err)
		}
	}
	if plans != 5 || reads != 5 {
		t.Fatal("unexpected calls", plans, reads)
	}
	p = proposed{Status: "blocked", Issues: []record{
		{"code": "outside_coverage", "choices": []string{"2024-01"}, "message": "Missing <month>."},
		{"code": "period_required"},
		{"code": "station_required"},
		{"code": "other", "message": "[do not include]"},
	}}
	got := call(`,"answer_language":"ru"`)
	if reads != 5 || got.Status != "blocked" || got.Result != nil || !reflect.DeepEqual(got.Plan, p) || strings.Count(got.Answer, "период") != 1 || !strings.Contains(got.Answer, "станцию") || strings.Contains(got.Answer, "[do") || !strings.Contains(got.Answer, "plan.issues") {
		t.Fatal("bad localized blocked plan", got)
	}
}

func TestLocalizedLimits(t *testing.T) {
	for _, tc := range []struct{ tool, data, answer, metric string }{
		{"join_sources", `{"request":{"grain":"snapshot"},"layers":[{},{}],"buckets":0}`, "наличии объектов", "Слои | 2"},
		{"join_sources", `{"request":{"road_clock":"Europe/Madrid"},"buckets":20,"joint_buckets":0}`, "Europe/Madrid", "Общие интервалы | 0"},
		{"get_geojson", `{"matched":12,"features":[{}],"unlocated":3}`, "координат", "Без координат | 3"},
		{"query_data", `{"matched_rows":0,"total_rows":10,"rows":[]}`, "проверьте редакцию", "Строк на странице | 0"},
		{"get_weather_coverage", `{"hours":5,"stations":[{"weather_station":"a<b>","complete_hours":2}],"reanalysis":{"model":"m"}}`, "модельные оценки", "a&lt;b&gt;) | 2"},
		{"get_weather_coverage", `{"hours":8,"stations":[{"weather_station":"a","complete_hours":7},{"weather_station":"b","complete_hours":0}]}`, "осадках", "(b) | 0"},
		{"read_traffic", `{"current_hours":2,"expected_hours":3,"excluded_clock_rows":5}`, "Europe/Madrid", "из-за времени | 5"},
		{"read_mobility_gauges", `{"summary":{"numeric":22},"rows":[{}]}`, "Почасовых", "Числовые значения | 22"},
		{"read_mobility_flows", `{"rows":[],"partial":true,"next_offset":7}`, "нужен полный файл", "Неполный файл | Да"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			dec := json.NewDecoder(strings.NewReader(tc.data))
			dec.UseNumber()
			var data map[string]any
			if err := dec.Decode(&data); err != nil {
				t.Fatal(err)
			}
			for _, l := range []language{"en", "es", "ca", "ru"} {
				answer, md := l.summarize(tc.tool, data)
				if answer == "" || strings.Contains(md, "%!") || !strings.HasPrefix(md, answer+"\n") || strings.Contains(md, "<b>") || l == "ru" && (!strings.Contains(answer, tc.answer) || !strings.Contains(md, tc.metric)) {
					t.Fatal(l, md)
				}
			}
		})
	}
}

func TestLocalizedIssueGuidance(t *testing.T) {
	for _, tc := range []struct{ code, token string }{
		{"road_clock_required", "Europe/Madrid"},
		{"missing_source", "search_datasets"},
		{"comparison_requested", "compare_periods"},
		{"date_required", "YYYY-MM-DD"},
		{"additional_provider_code", "plan.issues"},
	} {
		for _, l := range []language{"en", "es", "ca", "ru"} {
			hint := l.blocked([]issue{{Code: tc.code, Message: "untrusted"}})
			if !strings.Contains(hint, tc.token) || strings.Contains(hint, "untrusted") {
				t.Fatal(l, tc.code, hint)
			}
		}
	}
}
