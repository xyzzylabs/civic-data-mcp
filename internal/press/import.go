package press

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xyzzylabs/civic-data-mcp/internal/core/jsoncheck"
	"github.com/xyzzylabs/civic-data-mcp/internal/core/snapshot"
	"github.com/xyzzylabs/civic-data-mcp/internal/pressocr"
)

type ImportRequest struct {
	Source
	Engine     string `json:"engine"`
	Language   string `json:"language,omitempty"`
	First      int    `json:"first_page,omitempty"`
	Last       int    `json:"last_page,omitempty"`
	PageNumber int    `json:"page_number,omitempty"`
}

// Import is a local CLI operation. Verify the input digest before invoking any
// optional decoder, then pin what it produced separately from the input.
func Import(ctx context.Context, root, path string, in io.Reader) (Receipt, error) {
	pin, err := io.ReadAll(io.LimitReader(in, 8193))
	var q ImportRequest
	d := json.NewDecoder(bytes.NewReader(pin))
	d.DisallowUnknownFields()
	if err != nil || len(pin) > 8192 || !jsoncheck.UniqueJSON(pin) || d.Decode(&q) != nil {
		return Receipt{}, invalid("expected a single newspaper import manifest")
	}
	if err := q.Source.validate(); err != nil {
		return Receipt{}, err
	}
	if q.PageNumber < 0 || q.PageNumber > 1000000 {
		return Receipt{}, invalid("invalid page_number")
	}
	b, err := readRegular(path, maxSource)
	if err != nil {
		return Receipt{}, err
	}
	if snapshot.Hash(b) != q.SHA256 {
		return Receipt{}, fail("digest_mismatch", "newspaper source differs from the requested SHA-256")
	}
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	e := edition{Schema: version, Origin: "local_import", Source: q.Source, Bytes: len(b), Engine: q.Engine, Version: "1", FirstPage: 1}
	switch q.Engine {
	case "text", "alto":
		if q.Language != "" || q.First != 0 || q.Last != 0 {
			return Receipt{}, invalid("text and alto import all supplied pages without language or PDF options")
		}
		if q.Engine == "text" {
			e.Pages, err = textPages(b)
		} else {
			e.Pages, err = altoPages(b)
		}
		if err != nil {
			return Receipt{}, err
		}
	case "tesseract", "vision", "pdftext":
		r, err := pressocr.Extract(ctx, b, pressocr.Options{Engine: q.Engine, Language: q.Language, FirstPage: q.First, LastPage: q.Last})
		if err != nil {
			return Receipt{}, err
		}
		e.Version, e.Language = r.Version, r.Language
		e.FirstPage = max(1, q.First)
		for _, p := range r.Pages {
			e.Pages = append(e.Pages, Page{Number: p.Number, Text: p.Text})
		}
	default:
		return Receipt{}, invalid("expected engine text, alto, pdftext, tesseract or vision")
	}
	if q.PageNumber > 0 {
		for i := range e.Pages {
			e.Pages[i].Number = q.PageNumber + i
		}
	}
	return save(ctx, root, e)
}

func textPages(data []byte) ([]Page, error) {
	if len(data) > maxText {
		return nil, budget("text exceeds 4 MiB")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, invalid("expected UTF-8 text")
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	t := strings.ToLower(strings.TrimSpace(text))
	if strings.HasPrefix(t, "<") || strings.HasPrefix(t, "%pdf-") || strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[\"") {
		return nil, invalid("expected plain newspaper text")
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	text = strings.TrimSuffix(text, "\f")
	if strings.Count(text, "\f") >= 100 {
		return nil, budget("at most 100 text pages")
	}
	var pages []Page
	for i, page := range strings.Split(text, "\f") {
		pages = append(pages, Page{Number: i + 1, Text: page})
	}
	return pages, nil
}

// ALTO exports may contain absolute source paths and processing diagnostics.
// Only read the layout text. Use document order, never PHYSICAL_IMG_NR as a
// printed newspaper page number. Preserve line breaks and visible hyphens.
func altoPages(b []byte) ([]Page, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	bad := invalid("expected ALTO XML layout with page and text lines")
	var pages []Page
	var text strings.Builder
	var depth, layout, page, line, total int
	var started, root, hasLayout bool
	var namespace string
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, bad
		}
		switch v := tok.(type) {
		case xml.Directive:
			return nil, bad
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(v)) != "" {
				return nil, bad
			}
		case xml.StartElement:
			depth++
			if depth > 64 {
				return nil, budget("ALTO exceeds 64 levels")
			}
			if depth == 1 {
				if root || v.Name.Local != "alto" {
					return nil, bad
				}
				root = true
				namespace = v.Name.Space
				switch strings.TrimSuffix(namespace, "/") {
				case "", "http://schema.ccs-gmbh.com/ALTO", "http://www.loc.gov/standards/alto/ns-v2#", "http://www.loc.gov/standards/alto/ns-v3#", "http://www.loc.gov/standards/alto/ns-v4#":
				default:
					return nil, bad
				}
			}
			switch v.Name.Local {
			case "Layout", "Page", "TextLine", "String", "HYP":
				if v.Name.Space != namespace {
					return nil, bad
				}
			}
			switch v.Name.Local {
			case "Layout":
				if depth != 2 || hasLayout {
					return nil, bad
				}
				layout = depth
				hasLayout = true
			case "Page":
				if layout == 0 || depth != layout+1 || page != 0 {
					return nil, bad
				}
				if len(pages) >= 100 {
					return nil, budget("at most 100 ALTO pages")
				}
				page = depth
			case "TextLine":
				if page == 0 || line != 0 {
					return nil, bad
				}
				line = depth
				started = false
			case "String", "HYP":
				if line == 0 || depth != line+1 {
					return nil, bad
				}
				var word string
				haveContent := false
				for _, a := range v.Attr {
					if a.Name.Local == "CONTENT" {
						if haveContent || a.Name.Space != "" {
							return nil, bad
						}
						haveContent = true
						word = a.Value
					}
				}
				if v.Name.Local == "String" && !haveContent {
					return nil, bad
				}
				if v.Name.Local == "HYP" && word == "" {
					word = "-"
				}
				if strings.IndexFunc(word, unicode.IsControl) >= 0 {
					return nil, bad
				}
				if strings.TrimSpace(word) == "" {
					continue
				}
				if started && v.Name.Local != "HYP" {
					text.WriteByte(' ')
				}
				text.WriteString(word)
				started = true
			}
		case xml.EndElement:
			if depth == line {
				if started {
					text.WriteByte('\n')
				}
				line = 0
			}
			if depth == page {
				pages = append(pages, Page{len(pages) + 1, text.String()})
				total += text.Len()
				text.Reset()
				page = 0
			}
			if depth == layout {
				layout = 0
			}
			depth--
		}
		if text.Len() > maxPage || total+text.Len() > maxText {
			return nil, budget("ALTO text exceeds page or import budget")
		}
	}
	if !root || depth != 0 || len(pages) == 0 {
		return nil, bad
	}
	return pages, nil
}
