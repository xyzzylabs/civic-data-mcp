package archiveimage

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/xyzzylabs/civic-data-mcp/internal/catalog"
)

// One recognized grant on the description cannot override a more specific
// notice on a sequence, canvas, annotation, resource or service. Unknown
// formats of explicit rights fields require manual review.
var rightsName = regexp.MustCompile(`(^| )(rights?|copyright|licenses?|licences?|licencies?|llicencies?|llicencia|licencias?|drets?|derechos?|permissions?|access|restrictions?|conditions?|condicions?|uso|us|usage)( |$)`)

func rightsField(label string) bool {
	return rightsName.MatchString(label) || strings.Contains(label, "rights") || strings.Contains(label, "license") || strings.Contains(label, "licence") || strings.Contains(label, "copyright")
}

func scopedRights(raw []byte, tag string) bool {
	var tree any
	if tag == "" || json.Unmarshal(raw, &tree) != nil {
		return false
	}
	var same func(any) bool
	same = func(x any) bool {
		switch v := x.(type) {
		case []any:
			if len(v) == 0 {
				return false
			}
			for _, w := range v {
				if !same(w) {
					return false
				}
			}
			return true
		case string:
			return license(v) == tag
		}
		return false
	}
	var visit func(any, bool) bool
	visit = func(x any, root bool) bool {
		switch v := x.(type) {
		case []any:
			for _, w := range v {
				if !visit(w, false) {
					return false
				}
			}
		case map[string]any:
			var label string
			var value any
			for k, w := range v {
				key := catalog.Normalize(k)
				switch key {
				case "label":
					label, _ = w.(string)
				case "value":
					value = w
				case "attribution":
					// Root attribution is already projected explicitly.
					if !root && !same(w) {
						return false
					}
				default:
					if rightsField(key) {
						if !same(w) {
							return false
						}
					}
				}
				if !visit(w, false) {
					return false
				}
			}
			field := catalog.Normalize(label)
			if value != nil && rightsField(field) {
				if field == "permis d us" {
					// The two observed ICGC notices are valid only alongside a matching
					// machine-readable grant. A changed notice must be reviewed again.
					s, ok := value.(string)
					if !ok {
						return false
					}
					switch catalog.Normalize(s) {
					case "domini public en enllacos reproduccions o altres usos d aquest recurs us agraim si citeu la font institut cartografic i geologic de catalunya icgc":
						return tag == "PDM-1.0"
					case "es permet fer qualsevol us legal i licit indicant ne l autoria no es necessari cap tipus d autoritzacio expressa per al seu us ni cal pagar cap taxa per a la seva utilitzacio":
						return tag == "CC-BY-4.0"
					}
					return false
				}
				return same(value)
			}
		}
		return true
	}
	return visit(tree, true)
}

func commonsRights(tag, usage string) bool {
	if usage == "" {
		return true
	}
	if tag == "CC0-1.0" {
		return usage == "Creative Commons Zero, Public Domain Dedication"
	}
	if ver, found := strings.CutPrefix(tag, "CC-BY-SA-"); found {
		return usage == "Creative Commons Attribution-Share Alike "+ver
	}
	if ver, found := strings.CutPrefix(tag, "CC-BY-"); found {
		return usage == "Creative Commons Attribution "+ver
	}
	return false
}

// A Commons Permission field is an additional condition. Accept an
// agreeing license URL or the reviewed English attribution template.
// A different free-text notice requires review even with a LicenseUrl.
var panoramaReview = regexp.MustCompile(` This image, which was originally posted to Panoramio , was automatically reviewed on [0-9]{1,2} [A-Za-z]+ [0-9]{4} by Panoramio upload bot , who confirmed that it was available on Panoramio under the above license on that date\.$`)
var templateStyle = regexp.MustCompile(`(?s)<style [^>]*>[^<]*</style>`)
var permissionLink = regexp.MustCompile(`(?i)(?:https?:)?//creativecommons\.org/[^"' <>]+`)

func commonsPermission(raw, tag, credit string) bool {
	if raw == "" || (tag != "" && license(raw) == tag) {
		return true
	}
	version, ok := strings.CutPrefix(tag, "CC-BY-")
	if !ok || strings.HasPrefix(version, "SA-") || !strings.Contains(raw, "licensetpl") || len(raw) > 64<<10 {
		return false
	}
	for _, u := range permissionLink.FindAllString(raw, -1) {
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		if license(u) != tag {
			return false
		}
	}
	text := plain(templateStyle.ReplaceAllString(raw, ""))
	text = panoramaReview.ReplaceAllString(text, "")
	declaration := "This file is licensed under the Creative Commons Attribution " + version
	if version == "4.0" {
		declaration += " International"
	} else {
		declaration += " Unported"
	}
	declaration += " license."
	if credit != "" {
		declaration += " Attribution: " + credit
	}
	const grant = " You are free: to share – to copy, distribute and transmit the work to remix – to adapt the work Under the following conditions: attribution – You must give appropriate credit, provide a link to the license, and indicate if changes were made. You may do so in any reasonable manner, but not in any way that suggests the licensor endorses you or your use."
	return text == declaration+grant+" https://creativecommons.org/licenses/by/"+version+" CC BY "+version+" Creative Commons Attribution "+version+" true true"
}
