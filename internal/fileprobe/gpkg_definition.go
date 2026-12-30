package fileprobe

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Parse the column order and declared types from ordinary CREATE TABLE
// statements. No SQL evaluation, default calculation or schema inference.
type gpColumn struct {
	name string
	kind string
}

type gpToken struct {
	text   string
	quoted bool
}

func (t gpToken) is(s string) bool { return !t.quoted && strings.EqualFold(t.text, s) }

func gpTokens(sql string) []gpToken {
	if len(sql) > 128<<10 || !utf8.ValidString(sql) || strings.IndexByte(sql, 0) >= 0 {
		return nil
	}
	var result []gpToken
	for len(sql) > 0 {
		if len(result) >= 16384 {
			return nil
		}
		c := sql[0]
		switch {
		case c == ' ' || c == '\r' || c == '\n' || c == '\t':
			sql = sql[1:]
		case strings.HasPrefix(sql, "--"):
			_, sql, _ = strings.Cut(sql, "\n")
		case strings.HasPrefix(sql, "/*"):
			_, tail, ok := strings.Cut(sql[2:], "*/")
			if !ok {
				return nil
			}
			sql = tail
		case c == '[' || c == '"' || c == '\'' || c == 96:
			end := c
			if c == '[' {
				end = ']'
			}
			sql = sql[1:]
			var name strings.Builder
			for {
				i := strings.IndexByte(sql, end)
				if i < 0 {
					return nil
				}
				name.WriteString(sql[:i])
				sql = sql[i+1:]
				if c == '[' || len(sql) == 0 || sql[0] != end {
					break
				}
				name.WriteByte(end)
				sql = sql[1:]
			}
			result = append(result, gpToken{name.String(), true})
		default:
			i := 1
			if !strings.ContainsRune("(),;", rune(c)) {
				for i < len(sql) && !strings.ContainsRune("(),; \t\r\n[\"'", rune(sql[i])) && sql[i] != 96 && !strings.HasPrefix(sql[i:], "/*") && !strings.HasPrefix(sql[i:], "--") {
					i++
				}
			}
			result = append(result, gpToken{text: sql[:i]})
			sql = sql[i:]
		}
	}
	return result
}

// gpDefinition accepts one INTEGER PRIMARY KEY that aliases SQLite rowid.
// Reject generated columns, composite keys, WITHOUT ROWID and layouts for
// which the physical field order cannot be recovered safely.
func gpDefinition(sql, table string) ([]gpColumn, int) {
	t := gpTokens(sql)
	if len(t) < 6 || !t[0].is("create") || !t[1].is("table") {
		return nil, -1
	}
	t = t[2:]
	if t[0].is("if") && t[1].is("not") && t[2].is("exists") {
		t = t[3:]
	}
	if len(t) < 4 || t[0].text != table || !t[1].is("(") {
		return nil, -1
	}
	t = t[2:]
	if t[len(t)-1].is(";") {
		t = t[:len(t)-1]
	}
	if !t[len(t)-1].is(")") {
		return nil, -1
	}
	names := map[string]int{}
	var columns []gpColumn
	var primary string
	hasPrimary := false
	start, depth := 0, 0
	for i, token := range t {
		if token.is(";") {
			return nil, -1
		}
		if token.is("(") {
			depth++
			continue
		}
		if depth > 0 {
			if token.is(")") {
				depth--
			}
			continue
		}
		if !token.is(",") && !token.is(")") {
			continue
		}
		if token.is(")") && i != len(t)-1 {
			return nil, -1
		}
		part := t[start:i]
		start = i + 1
		if len(part) >= 3 && part[0].is("constraint") {
			part = part[2:]
		}
		if len(part) < 2 {
			return nil, -1
		}
		if part[0].is("primary") {
			if hasPrimary || len(part) != 5 || !part[1].is("key") || !part[2].is("(") || !part[4].is(")") {
				return nil, -1
			}
			primary = strings.ToLower(part[3].text)
			hasPrimary = true
			continue
		}
		if part[0].is("unique") || part[0].is("check") || part[0].is("foreign") {
			continue
		}
		name := part[0].text
		key := strings.ToLower(name)
		if len(columns) >= 256 || name == "" && !part[0].quoted || len(name) > 256 || strings.IndexFunc(name, unicode.IsControl) >= 0 || names[key] != 0 {
			return nil, -1
		}
		columns = append(columns, gpColumn{name, strings.ToUpper(part[1].text)})
		names[key] = len(columns)
		for j := 2; j < len(part); j++ {
			if part[j].is("generated") || part[j].is("as") {
				return nil, -1
			}
			if part[j].is("primary") {
				if hasPrimary || j+1 == len(part) || !part[j+1].is("key") || j+2 < len(part) && part[j+2].is("desc") {
					return nil, -1
				}
				primary = key
				hasPrimary = true
			}
		}
	}
	pk := names[primary] - 1
	// SQLite permits a quoted empty identifier. Accept it only for the
	// rowid alias, which is returned as ID and never used as a property key.
	if !hasPrimary || names[""] != 0 && primary != "" || start != len(t) || pk < 0 || columns[pk].kind != "INTEGER" {
		return nil, -1
	}
	return columns, pk
}
