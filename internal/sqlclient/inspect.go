package sqlclient

import (
	"strings"
	"unicode"
)

// hiddenWrite reports statements that start with a read keyword but still mutate:
// data-modifying CTEs, EXPLAIN of a write, and SELECT INTO.
func hiddenWrite(sqlText string) bool {
	toks := tokenize(stripLeadingComments(sqlText))
	return statementWrites(toks)
}

func statementWrites(toks []token) bool {
	toks = skipEmpty(toks)
	if len(toks) == 0 || toks[0].kind != tokWord {
		return false
	}
	switch toks[0].val {
	case "WITH":
		return withWrites(toks[1:])
	case "EXPLAIN":
		return explainWrites(toks[1:])
	case "SELECT", "TABLE", "VALUES":
		return selectInto(toks)
	default:
		return writeKeywords[toks[0].val]
	}
}

func withWrites(toks []token) bool {
	toks = skipEmpty(toks)
	if len(toks) > 0 && toks[0].kind == tokWord && toks[0].val == "RECURSIVE" {
		toks = toks[1:]
	}
	for {
		toks = skipEmpty(toks)
		if len(toks) == 0 {
			return false
		}
		// CTE name, optional column list, AS [NOT] MATERIALIZED (body)
		if toks[0].kind != tokWord {
			return false
		}
		toks = toks[1:]
		toks = skipEmpty(toks)
		if len(toks) > 0 && toks[0].kind == tokPunct && toks[0].val == "(" {
			var ok bool
			toks, ok = skipParens(toks)
			if !ok {
				return false
			}
		}
		toks = skipEmpty(toks)
		if len(toks) == 0 || toks[0].kind != tokWord || toks[0].val != "AS" {
			return false
		}
		toks = skipEmpty(toks[1:])
		if len(toks) > 0 && toks[0].kind == tokWord && toks[0].val == "NOT" {
			toks = skipEmpty(toks[1:])
		}
		if len(toks) > 0 && toks[0].kind == tokWord && toks[0].val == "MATERIALIZED" {
			toks = skipEmpty(toks[1:])
		}
		if len(toks) == 0 || toks[0].kind != tokPunct || toks[0].val != "(" {
			return false
		}
		body, rest, ok := cutParens(toks)
		if !ok {
			return false
		}
		if statementWrites(body) {
			return true
		}
		toks = skipEmpty(rest)
		if len(toks) > 0 && toks[0].kind == tokPunct && toks[0].val == "," {
			toks = toks[1:]
			continue
		}
		return statementWrites(toks)
	}
}

func explainWrites(toks []token) bool {
	toks = skipEmpty(toks)
	for len(toks) > 0 {
		if toks[0].kind == tokPunct && toks[0].val == "(" {
			var ok bool
			toks, ok = skipParens(toks)
			if !ok {
				return false
			}
			toks = skipEmpty(toks)
			continue
		}
		if toks[0].kind == tokWord && explainOption(toks[0].val) {
			toks = skipEmpty(toks[1:])
			continue
		}
		break
	}
	return statementWrites(toks)
}

func explainOption(word string) bool {
	switch word {
	case "ANALYZE", "ANALYSE", "VERBOSE", "COSTS", "SETTINGS", "BUFFERS", "WAL", "TIMING", "SUMMARY", "FORMAT", "MEMORY", "SERIALIZE":
		return true
	default:
		return false
	}
}

func selectInto(toks []token) bool {
	depth := 0
	for i, tok := range toks {
		if tok.kind == tokPunct {
			switch tok.val {
			case "(":
				depth++
			case ")":
				if depth > 0 {
					depth--
				}
			}
			continue
		}
		if depth != 0 || tok.kind != tokWord || tok.val != "INTO" {
			continue
		}
		next := nextToken(toks, i+1)
		// SELECT into FROM t uses INTO as a column name, not SELECT INTO.
		if next.kind == tokWord && (next.val == "FROM" || next.val == "WHERE" || next.val == "GROUP" || next.val == "ORDER" || next.val == "LIMIT" || next.val == "HAVING" || next.val == "UNION") {
			continue
		}
		if next.kind == tokPunct && (next.val == "," || next.val == ")" || next.val == "") {
			continue
		}
		return true
	}
	return false
}

func nextToken(toks []token, i int) token {
	for ; i < len(toks); i++ {
		if toks[i].kind != tokSpace {
			return toks[i]
		}
	}
	return token{}
}

func skipEmpty(toks []token) []token {
	for len(toks) > 0 && toks[0].kind == tokSpace {
		toks = toks[1:]
	}
	return toks
}

func skipParens(toks []token) ([]token, bool) {
	_, rest, ok := cutParens(toks)
	return rest, ok
}

func cutParens(toks []token) (body, rest []token, ok bool) {
	toks = skipEmpty(toks)
	if len(toks) == 0 || toks[0].kind != tokPunct || toks[0].val != "(" {
		return nil, toks, false
	}
	depth := 0
	for i, tok := range toks {
		if tok.kind != tokPunct {
			continue
		}
		switch tok.val {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return toks[1:i], toks[i+1:], true
			}
		}
	}
	return nil, toks, false
}

const (
	tokWord = iota
	tokPunct
	tokSpace
)

type token struct {
	kind int
	val  string
}

func tokenize(s string) []token {
	var out []token
	i := 0
	for i < len(s) {
		r := rune(s[i])
		switch {
		case unicode.IsSpace(r):
			i++
		case strings.HasPrefix(s[i:], "--"):
			if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
				i += n + 1
			} else {
				return out
			}
		case s[i] == '#':
			if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
				i += n + 1
			} else {
				return out
			}
		case strings.HasPrefix(s[i:], "/*"):
			if n := strings.Index(s[i+2:], "*/"); n >= 0 {
				i += n + 4
			} else {
				return out
			}
		case s[i] == '\'' || ((s[i] == 'E' || s[i] == 'e') && i+1 < len(s) && s[i+1] == '\''):
			i = skipQuoted(s, i, '\'')
		case s[i] == '"':
			i = skipQuoted(s, i, '"')
		case s[i] == '`':
			i = skipQuoted(s, i, '`')
		case s[i] == '[':
			if n := strings.IndexByte(s[i:], ']'); n >= 0 {
				i += n + 1
			} else {
				return out
			}
		case s[i] == '$':
			if next, ok := skipDollar(s, i); ok {
				i = next
				continue
			}
			out = append(out, token{kind: tokPunct, val: "$"})
			i++
		case isWordByte(s[i]):
			j := i + 1
			for j < len(s) && isWordByte(s[j]) {
				j++
			}
			out = append(out, token{kind: tokWord, val: strings.ToUpper(s[i:j])})
			i = j
		default:
			out = append(out, token{kind: tokPunct, val: s[i : i+1]})
			i++
		}
	}
	return out
}

func skipQuoted(s string, i int, quote byte) int {
	if s[i] != quote {
		i++ // E'...' or e'...'
	}
	i++
	for i < len(s) {
		if s[i] == '\\' && quote == '\'' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

func skipDollar(s string, i int) (int, bool) {
	j := i + 1
	for j < len(s) && isWordByte(s[j]) {
		j++
	}
	if j >= len(s) || s[j] != '$' {
		return i, false
	}
	tag := s[i : j+1]
	rest := s[j+1:]
	n := strings.Index(rest, tag)
	if n < 0 {
		return len(s), true
	}
	return j + 1 + n + len(tag), true
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}
