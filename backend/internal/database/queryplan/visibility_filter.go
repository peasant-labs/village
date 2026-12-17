package queryplan

import (
	"regexp"
	"strings"
)

// The visibility filter of a statement, for the checks that tie a statement's
// own filter to the row of the collective access policy that it asks
// (TestStatementFiltersFollowTheirRows and
// TestGoBuiltStatementFiltersFollowTheirRows). It reads statement text only.

// StripSQLComments returns the SQL text without its line comments (from "--"
// to the end of the line) and block comments ("/*" to "*/"). Text inside a
// single-quoted string literal is kept as it is.
func StripSQLComments(sql string) string {
	var b strings.Builder
	for i := 0; i < len(sql); {
		switch {
		case sql[i] == '\'':
			j := i + 1
			for j < len(sql) {
				if sql[j] == '\'' {
					if j+1 < len(sql) && sql[j+1] == '\'' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= len(sql) {
				b.WriteString(sql[i:])
				return b.String()
			}
			b.WriteString(sql[i : j+1])
			i = j + 1
		case strings.HasPrefix(sql[i:], "--"):
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				return b.String()
			}
			i += end
		case strings.HasPrefix(sql[i:], "/*"):
			end := strings.Index(sql[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			b.WriteByte(' ')
			i += end + 4
		default:
			b.WriteByte(sql[i])
			i++
		}
	}
	return b.String()
}

var (
	transcriptsAlias = regexp.MustCompile(`(?i)\btranscripts\s+(?:AS\s+)?([a-z_][a-z0-9_]*)`)
	existsOpen       = regexp.MustCompile(`(?i)\bEXISTS\s*\(`)
)

// matchingParen returns the index of the ')' that closes the '(' at open, or
// -1.
func matchingParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// enclosingOpen returns the index of the innermost '(' that encloses pos, or
// -1.
func enclosingOpen(s string, pos int) int {
	depth := 0
	for i := pos - 1; i >= 0; i-- {
		switch s[i] {
		case ')':
			depth++
		case '(':
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

// blankSpans replaces each span of s with spaces, so positions stay.
func blankSpans(s string, spans [][2]int) string {
	b := []byte(s)
	for _, sp := range spans {
		for i := sp[0]; i < sp[1] && i < len(b); i++ {
			b[i] = ' '
		}
	}
	return string(b)
}

// RowCallFilters inspects one statement, with its comments stripped, and
// returns, for each call of rowFunction, the set of literal values that the
// transcript's visibility is compared with in the scope of that call: the
// arm of the EXISTS whose sub-select holds the call (the parenthesis that
// encloses that EXISTS, with the call's own sub-select), or, for a call that
// is in no EXISTS, the whole statement outside every EXISTS sub-select (its
// join conditions and its WHERE). A comparison is `<alias>.visibility = 'v'`,
// `<alias>.visibility IN ('v', ...)` or `<alias>.visibility = ANY ('{v,...}')`,
// where alias is each name the statement binds to the table transcripts (t
// when it binds none). The comparison inside the argument list of a function
// call is not one: the argument is followed by ',' or ')', not by an
// operator.
func RowCallFilters(sql, rowFunction string) [][]string {
	text := StripSQLComments(sql)
	aliases := []string{"t"}
	for _, m := range transcriptsAlias.FindAllStringSubmatch(text, -1) {
		if a := strings.ToLower(m[1]); a != "on" && a != "where" && a != "join" && a != "left" && a != "inner" {
			aliases = append(aliases, regexp.QuoteMeta(m[1]))
		}
	}
	comparison := regexp.MustCompile(`(?i)\b(?:` + strings.Join(aliases, "|") + `)\.visibility\s*(?:=\s*ANY\s*\(\s*'\{([^}]*)\}'[^)]*\)|IN\s*\(([^)]*)\)|=\s*'([^']*)')`)
	literal := regexp.MustCompile(`'([^']*)'`)
	call := regexp.MustCompile(`\b` + regexp.QuoteMeta(rowFunction) + `\s*\(`)

	// Every EXISTS sub-select: its '(' and its ')'.
	var subs [][2]int
	var keywords []int // where the word EXISTS of each sub-select starts
	for _, loc := range existsOpen.FindAllStringIndex(text, -1) {
		open := loc[1] - 1
		if end := matchingParen(text, open); end > 0 {
			subs = append(subs, [2]int{open, end + 1})
			keywords = append(keywords, loc[0])
		}
	}
	var out [][]string
	for _, loc := range call.FindAllStringIndex(text, -1) {
		var scope string
		own := -1
		for i, sp := range subs {
			if sp[0] < loc[0] && loc[0] < sp[1] && (own < 0 || sp[0] > subs[own][0]) {
				own = i
			}
		}
		if own >= 0 {
			arm := enclosingOpen(text, keywords[own])
			start, end := 0, len(text)
			if arm >= 0 {
				start, end = arm, matchingParen(text, arm)+1
			}
			var others [][2]int
			for i, sp := range subs {
				if i != own && sp[0] >= start && sp[1] <= end && (sp[1] <= subs[own][0] || sp[0] >= subs[own][1]) {
					others = append(others, sp)
				}
			}
			scope = blankSpans(text, others)[start:end]
		} else {
			scope = blankSpans(text, subs)
		}
		var values []string
		for _, m := range comparison.FindAllStringSubmatch(scope, -1) {
			switch {
			case m[1] != "":
				for _, v := range strings.Split(m[1], ",") {
					values = append(values, strings.TrimSpace(v))
				}
			case m[2] != "":
				for _, lm := range literal.FindAllStringSubmatch(m[2], -1) {
					values = append(values, lm[1])
				}
			default:
				values = append(values, m[3])
			}
		}
		out = append(out, values)
	}
	return out
}

// OnlyValue reports whether values is not empty and every value equals v.
func OnlyValue(values []string, v string) bool {
	if len(values) == 0 {
		return false
	}
	for _, x := range values {
		if x != v {
			return false
		}
	}
	return true
}

// FilterProblems checks one statement against its declaration. When declared
// is true, every call of rowFunction must be guarded by a comparison of the
// transcript's visibility with 'shared' alone in its scope (see
// RowCallFilters); a call without one, or a statement with no call, is a
// problem, so a filter kept on one of two arms fails. When declared is false
// and undeclaredAllowed is false, a call with any visibility comparison in its
// scope is a problem. It returns each problem as text.
func FilterProblems(sql, rowFunction string, declared, undeclaredAllowed bool) []string {
	calls := RowCallFilters(sql, rowFunction)
	var problems []string
	if declared && len(calls) == 0 {
		return []string{"declares a visibility filter but calls " + rowFunction + " nowhere"}
	}
	for i, values := range calls {
		switch {
		case declared && !OnlyValue(values, "shared"):
			problems = append(problems, fmtCall(i, rowFunction)+" has no filter of the visibility on 'shared' alone in its scope (found "+strings.Join(values, ", ")+")")
		case !declared && !undeclaredAllowed && len(values) > 0:
			problems = append(problems, fmtCall(i, rowFunction)+" has a visibility filter in its scope ("+strings.Join(values, ", ")+") that the manifest does not declare")
		}
	}
	return problems
}

func fmtCall(i int, rowFunction string) string {
	return "call " + itoa(i+1) + " of " + rowFunction
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}
