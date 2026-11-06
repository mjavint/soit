// Package odoo edits odoo.conf without rewriting user comments, ordering or
// unknown keys. Only the requested keys are touched.
package odoo

import (
	"fmt"
	"regexp"
	"strings"
)

// GetKey returns the value of key inside section.
func GetKey(content []byte, section, key string) (string, bool) {
	lines := strings.Split(string(content), "\n")
	current := ""
	for _, line := range lines {
		if name, ok := sectionName(line); ok {
			current = name
			continue
		}
		if !strings.EqualFold(current, section) {
			continue
		}
		if k, v, ok := keyValue(line); ok && strings.EqualFold(k, key) {
			return v, true
		}
	}
	return "", false
}

// SetKey replaces key inside section, inserting it when absent. It returns the
// new content and whether anything changed.
func SetKey(content []byte, section, key, value string) ([]byte, bool) {
	return SetKeys(content, section, [][2]string{{key, value}})
}

// SetKeys applies several keys in one pass, preserving the file layout.
func SetKeys(content []byte, section string, pairs [][2]string) ([]byte, bool) {
	original := string(content)
	endsWithNewline := strings.HasSuffix(original, "\n")
	lines := strings.Split(strings.TrimSuffix(original, "\n"), "\n")
	if original == "" {
		lines = nil
	}

	for _, pair := range pairs {
		key, value := pair[0], pair[1]
		sectionStart, sectionEnd := findSection(lines, section)
		if sectionStart < 0 {
			if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
				lines = append(lines, "")
			}
			lines = append(lines, "["+section+"]", key+" = "+value)
			continue
		}
		found := -1
		lastContent := sectionStart
		for i := sectionStart + 1; i < sectionEnd; i++ {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";") {
				lastContent = i
			}
			if k, _, ok := keyValue(lines[i]); ok && strings.EqualFold(k, key) {
				found = i
				break
			}
		}
		if found >= 0 {
			indent := lines[found][:len(lines[found])-len(strings.TrimLeft(lines[found], " \t"))]
			lines[found] = indent + key + " = " + value
			continue
		}
		insertAt := lastContent + 1
		lines = append(lines[:insertAt], append([]string{key + " = " + value}, lines[insertAt:]...)...)
	}

	out := strings.Join(lines, "\n")
	if endsWithNewline || original == "" {
		out += "\n"
	}
	return []byte(out), out != original
}

func findSection(lines []string, section string) (start, end int) {
	start = -1
	for i, line := range lines {
		if name, ok := sectionName(line); ok {
			if start >= 0 {
				return start, i
			}
			if strings.EqualFold(name, section) {
				start = i
			}
		}
	}
	if start >= 0 {
		return start, len(lines)
	}
	return -1, -1
}

var sectionRe = regexp.MustCompile(`^\s*\[([^\]]+)\]\s*$`)

func sectionName(line string) (string, bool) {
	m := sectionRe.FindStringSubmatch(line)
	if m == nil {
		return "", false
	}
	return strings.TrimSpace(m[1]), true
}

func keyValue(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
		return "", "", false
	}
	key, value, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(key), strings.TrimSpace(value), true
}

// Validate checks that a rendered configuration has the mandatory keys.
func Validate(content []byte) error {
	for _, pair := range [][2]string{
		{"options", "db_host"},
		{"options", "db_name"},
		{"options", "db_user"},
	} {
		if _, ok := GetKey(content, pair[0], pair[1]); !ok {
			return fmt.Errorf("odoo.conf is missing %s in [%s]", pair[1], pair[0])
		}
	}
	return nil
}
