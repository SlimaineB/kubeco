package promproxy

import "strings"

// rewritePromQL replaces metric identifiers in a PromQL expression. Strings,
// comments and label matcher keys are left untouched. Alias names are expected
// to be metric names, not label names or functions.
func rewritePromQL(expr string, aliases map[string]string) string {
	if len(aliases) == 0 || expr == "" {
		return expr
	}
	var b strings.Builder
	b.Grow(len(expr))
	braceDepth := 0
	for i := 0; i < len(expr); {
		c := expr[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			end := scanString(expr, i)
			b.WriteString(expr[i:end])
			i = end
		case c == '#':
			end := i
			for end < len(expr) && expr[end] != '\n' {
				end++
			}
			b.WriteString(expr[i:end])
			i = end
		case isIdentStart(c):
			end := i + 1
			for end < len(expr) && isIdentPart(expr[end]) {
				end++
			}
			token := expr[i:end]
			nextAt := nextNonSpaceIndex(expr, end)
			next := byte(0)
			if nextAt >= 0 {
				next = expr[nextAt]
			}
			// Label matcher keys end with =, !=, =~ or !~. Function names end
			// with (. Do not rewrite either.
			if next != '(' && !(braceDepth > 0 && isLabelKey(expr, nextAt, next)) {
				if replacement, ok := aliases[token]; ok {
					b.WriteString(replacement)
					i = end
					continue
				}
			}
			b.WriteString(token)
			i = end
		default:
			if c == '{' {
				braceDepth++
			} else if c == '}' && braceDepth > 0 {
				braceDepth--
			}
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func scanString(expr string, start int) int {
	quote := expr[start]
	end := start + 1
	for end < len(expr) {
		if quote != '`' && expr[end] == '\\' {
			end += 2
			continue
		}
		if expr[end] == quote {
			return end + 1
		}
		end++
	}
	return len(expr)
}

func nextNonSpaceIndex(expr string, from int) int {
	for i := from; i < len(expr); i++ {
		switch expr[i] {
		case ' ', '\t', '\r', '\n':
			continue
		default:
			return i
		}
	}
	return -1
}

func isLabelKey(expr string, at int, next byte) bool {
	if at < 0 {
		return false
	}
	switch next {
	case '=':
		return at+1 >= len(expr) || expr[at+1] != '='
	case '!':
		return at+1 < len(expr) && (expr[at+1] == '=' || expr[at+1] == '~')
	default:
		return false
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || c == ':' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
