package config

import (
	"fmt"
	"strconv"
	"strings"
)

// tomlDoc is a lightweight pure-stdlib representation of a TOML document.
// It supports top-level scalar keys, [table] sections, and [[array_of_tables]] entries.
type tomlDoc struct {
	Root         map[string]any
	Tables       map[string]map[string]any
	ArrayTables  map[string][]map[string]any
}

func parseTOML(input string) (*tomlDoc, error) {
	doc := &tomlDoc{
		Root:        make(map[string]any),
		Tables:      make(map[string]map[string]any),
		ArrayTables: make(map[string][]map[string]any),
	}

	current := doc.Root
	lines := strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n")

	for idx, raw := range lines {
		lineNum := idx + 1
		line := stripTOMLComment(raw)
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// Array of tables: [[name]]
		if strings.HasPrefix(line, "[[") && strings.HasSuffix(line, "]]") {
			name := strings.TrimSpace(line[2 : len(line)-2])
			if name == "" {
				return nil, fmt.Errorf("line %d: empty array-of-tables name", lineNum)
			}
			entry := make(map[string]any)
			doc.ArrayTables[name] = append(doc.ArrayTables[name], entry)
			current = entry
			continue
		}

		// Table: [name]
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.TrimSpace(line[1 : len(line)-1])
			if name == "" {
				return nil, fmt.Errorf("line %d: empty table name", lineNum)
			}
			tbl, ok := doc.Tables[name]
			if !ok {
				tbl = make(map[string]any)
				doc.Tables[name] = tbl
			}
			current = tbl
			continue
		}

		// Key = Value
		eq := findAssignmentEquals(line)
		if eq < 0 {
			return nil, fmt.Errorf("line %d: expected key = value, got %q", lineNum, line)
		}
		key := strings.TrimSpace(line[:eq])
		valStr := strings.TrimSpace(line[eq+1:])
		if key == "" {
			return nil, fmt.Errorf("line %d: empty key", lineNum)
		}
		key = unquoteKey(key)

		val, err := parseTOMLValue(valStr)
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %w", lineNum, key, err)
		}
		current[key] = val
	}

	return doc, nil
}

// stripTOMLComment removes # comments outside single/double quoted strings.
func stripTOMLComment(s string) string {
	inDouble := false
	inSingle := false
	escaped := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			return s[:i]
		}
	}
	return s
}

func findAssignmentEquals(s string) int {
	inDouble := false
	inSingle := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inDouble {
			if c == '\\' {
				i++
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if c == '"' {
			inDouble = true
		} else if c == '\'' {
			inSingle = true
		} else if c == '=' {
			return i
		}
	}
	return -1
}

func unquoteKey(k string) string {
	if len(k) >= 2 && ((k[0] == '"' && k[len(k)-1] == '"') || (k[0] == '\'' && k[len(k)-1] == '\'')) {
		return k[1 : len(k)-1]
	}
	return k
}

func parseTOMLValue(s string) (any, error) {
	if s == "" {
		return nil, fmt.Errorf("empty value")
	}

	// Double-quoted basic string
	if strings.HasPrefix(s, `"`) {
		if len(s) < 2 || !strings.HasSuffix(s, `"`) {
			return nil, fmt.Errorf("unterminated basic string %q", s)
		}
		unq, err := strconv.Unquote(s)
		if err != nil {
			return nil, fmt.Errorf("invalid string %q: %w", s, err)
		}
		return unq, nil
	}

	// Single-quoted literal string (no escapes, ideal for Windows paths)
	if strings.HasPrefix(s, `'`) {
		if len(s) < 2 || !strings.HasSuffix(s, `'`) {
			return nil, fmt.Errorf("unterminated literal string %q", s)
		}
		return s[1 : len(s)-1], nil
	}

	// Inline array of scalars (e.g. ["a", "b"])
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return []string{}, nil
		}
		items, err := splitTOMLArray(inner)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(items))
		for _, item := range items {
			v, err := parseTOMLValue(strings.TrimSpace(item))
			if err != nil {
				return nil, err
			}
			str, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("only string arrays are supported, got %T", v)
			}
			out = append(out, str)
		}
		return out, nil
	}

	// Booleans
	switch s {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}

	// Integer
	cleanNum := strings.ReplaceAll(s, "_", "")
	if n, err := strconv.ParseInt(cleanNum, 10, 64); err == nil {
		return n, nil
	}

	return nil, fmt.Errorf("unsupported value %q", s)
}

func splitTOMLArray(s string) ([]string, error) {
	var parts []string
	var buf strings.Builder
	inDouble := false
	inSingle := false
	escaped := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			buf.WriteByte(c)
			escaped = false
			continue
		}
		if inDouble {
			buf.WriteByte(c)
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			buf.WriteByte(c)
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		switch c {
		case '"':
			inDouble = true
			buf.WriteByte(c)
		case '\'':
			inSingle = true
			buf.WriteByte(c)
		case ',':
			part := strings.TrimSpace(buf.String())
			if part != "" {
				parts = append(parts, part)
			}
			buf.Reset()
		default:
			buf.WriteByte(c)
		}
	}
	if inDouble || inSingle {
		return nil, fmt.Errorf("unterminated string in array")
	}
	last := strings.TrimSpace(buf.String())
	if last != "" {
		parts = append(parts, last)
	}
	return parts, nil
}
