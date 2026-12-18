package lmstore

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrUnscopable is returned for queries ScopeQuery cannot restrict safely.
var ErrUnscopable = errors.New("lmstore: query cannot be scoped")

// mask returns s with the contents of string literals and comments replaced
// by spaces (offsets preserved), so keywords can be found without matching
// text inside strings or comments. It follows the LMQL lexer: "..." and '...'
// with backslash escapes; # and // comments to end of line.
func mask(s string) (string, error) {
	b := []byte(s)
	out := make([]byte, len(b))
	copy(out, b)
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case c == '"' || c == '\'':
			j := i + 1
			for ; j < len(b) && b[j] != c; j++ {
				if b[j] == '\\' {
					out[j] = ' '
					j++
				}
				if j < len(b) && b[j] != '\n' {
					out[j] = ' '
				}
			}
			if j >= len(b) {
				return "", fmt.Errorf("%w: unterminated string literal", ErrUnscopable)
			}
			i = j
		case c == '#' || (c == '/' && i+1 < len(b) && b[i+1] == '/'):
			for ; i < len(b) && b[i] != '\n'; i++ {
				out[i] = ' '
			}
		}
	}
	return string(out), nil
}

var (
	fromRe    = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.])(from)\b`)
	sourceRe  = regexp.MustCompile(`(?i)^\s*([A-Za-z_][A-Za-z0-9_]*)`)
	projectRe = regexp.MustCompile(`^\s*project\s*=\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')\s*,?\s*$`)
	leadRe    = regexp.MustCompile(`(?i)^\s*(select|diff)\b`)
)

// Quote renders s as an LMQL double-quoted string literal.
func Quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return `"` + r.Replace(s) + `"`
}

func unquote(lit string) string {
	inner := lit[1 : len(lit)-1]
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		if inner[i] == '\\' && i+1 < len(inner) {
			i++
			switch inner[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(inner[i])
			}
			continue
		}
		b.WriteByte(inner[i])
	}
	return b.String()
}

// ScopeQuery rewrites an LMQL query so it only reads spans whose resource
// service.name is service and, when project is non-empty, only that project.
// When limit > 0 a final `| limit n` stage is appended.
//
//	from spans() | where span.name matches "^chat"
//	=> from spans(project = "acme") | where span.service = "m9m" | where span.name matches "^chat"
//
//	from traces() | match {...}
//	=> from spans() | where span.service = "m9m" | toTraces | match {...}
func ScopeQuery(lmql, service, project string, limit int) (string, error) {
	if strings.TrimSpace(lmql) == "" {
		return "", fmt.Errorf("%w: query is empty", ErrUnscopable)
	}
	m, err := mask(lmql)
	if err != nil {
		return "", err
	}
	if lead := leadRe.FindStringSubmatch(m); lead != nil {
		return "", fmt.Errorf("%w: %s queries are not supported; use an LMQL pipeline starting with `from spans()` or `from traces()`", ErrUnscopable, strings.ToUpper(lead[1]))
	}

	froms := fromRe.FindAllStringSubmatchIndex(m, -1)
	switch len(froms) {
	case 0:
		return "", fmt.Errorf("%w: no `from spans()` or `from traces()` source", ErrUnscopable)
	case 1:
	default:
		return "", fmt.Errorf("%w: only one `from` source is supported", ErrUnscopable)
	}
	fromStart, fromEnd := froms[0][4], froms[0][5]

	src := sourceRe.FindStringSubmatchIndex(m[fromEnd:])
	if src == nil {
		return "", fmt.Errorf("%w: expected `spans` or `traces` after `from`", ErrUnscopable)
	}
	kind := strings.ToLower(m[fromEnd+src[2] : fromEnd+src[3]])
	if kind != "spans" && kind != "traces" {
		return "", fmt.Errorf("%w: source %q is not supported; use spans or traces", ErrUnscopable, kind)
	}
	end := fromEnd + src[1]

	// Optional (args).
	var args string
	rest := m[end:]
	if trimmed := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(trimmed, "(") {
		open := end + (len(rest) - len(trimmed))
		closeIdx := strings.IndexByte(m[open:], ')')
		if closeIdx < 0 {
			return "", fmt.Errorf("%w: unclosed source arguments", ErrUnscopable)
		}
		args = lmql[open+1 : open+closeIdx]
		end = open + closeIdx + 1
	}

	var userProject string
	if strings.TrimSpace(args) != "" {
		pm := projectRe.FindStringSubmatch(args)
		if pm == nil {
			return "", fmt.Errorf("%w: unsupported source arguments %q", ErrUnscopable, strings.TrimSpace(args))
		}
		userProject = unquote(pm[1])
	}
	switch {
	case project != "" && userProject != "" && userProject != project:
		return "", fmt.Errorf("%w: project %q is outside this org (%q)", ErrUnscopable, userProject, project)
	case project == "":
		project = userProject
	}

	var b strings.Builder
	b.WriteString(lmql[:fromStart])
	b.WriteString("from spans(")
	if project != "" {
		b.WriteString("project = " + Quote(project))
	}
	b.WriteString(") | where span.service = " + Quote(service))
	if kind == "traces" {
		b.WriteString(" | toTraces")
	}
	b.WriteString(lmql[end:])
	if limit > 0 {
		fmt.Fprintf(&b, "\n| limit %d", limit)
	}
	return b.String(), nil
}
