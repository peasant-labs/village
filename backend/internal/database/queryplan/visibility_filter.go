package queryplan

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/peasant-labs/village/backend/internal/collectiveaccess"
)

// The visibility filter of a statement, for the checks that tie a statement's
// own filter to the row of the collective access policy that it asks
// (TestStatementFiltersFollowTheirRows and
// TestGoBuiltStatementFiltersFollowTheirRows). It reads statement text only,
// and it fails closed: a mention of the transcript's visibility that it cannot
// place is reported as a problem, never ignored.

// StripSQLComments returns the SQL text without its line comments (from "--"
// to the end of the line) and block comments ("/*" to "*/", nested as
// PostgreSQL nests them). Text inside a single-quoted string literal is kept
// as it is, so a comment marker inside a literal is not a comment. An
// unterminated literal keeps the rest of the text; an unterminated block
// comment drops the rest of the text.
func StripSQLComments(sql string) string {
	var b strings.Builder
	for i := 0; i < len(sql); {
		switch {
		case sql[i] == '\'':
			j := literalEnd(sql, i)
			if j < 0 {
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
			depth, j := 0, i
			for j < len(sql) {
				if strings.HasPrefix(sql[j:], "/*") {
					depth++
					j += 2
					continue
				}
				if strings.HasPrefix(sql[j:], "*/") {
					depth--
					j += 2
					if depth == 0 {
						break
					}
					continue
				}
				j++
			}
			if depth > 0 {
				return b.String()
			}
			b.WriteByte(' ')
			i = j
		default:
			b.WriteByte(sql[i])
			i++
		}
	}
	return b.String()
}

// literalEnd returns the index of the quote that closes the single-quoted
// literal that starts at i, or -1 when it is not closed. A doubled quote is
// part of the literal.
func literalEnd(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\'' {
			if j+1 < len(s) && s[j+1] == '\'' {
				j++
				continue
			}
			return j
		}
	}
	return -1
}

// maskLiterals replaces the content of each single-quoted literal with spaces
// and keeps the quotes, so positions stay and no text inside a literal is read
// as SQL.
func maskLiterals(s string) string {
	b := []byte(s)
	for i := 0; i < len(b); i++ {
		if b[i] != '\'' {
			continue
		}
		j := literalEnd(s, i)
		if j < 0 {
			j = len(b)
		}
		for k := i + 1; k < j && k < len(b); k++ {
			b[k] = ' '
		}
		i = j
	}
	return string(b)
}

var (
	transcriptsAlias = regexp.MustCompile(`(?i)\btranscripts\s+(?:AS\s+)?([a-z_][a-z0-9_]*)`)
	existsOpen       = regexp.MustCompile(`(?i)\bEXISTS\s*\(`)
	unionOrCTE       = regexp.MustCompile(`(?i)\bUNION\b|\bWITH\s+(?:RECURSIVE\s+)?[a-z_][a-z0-9_]*\s+AS\s*\(`)
	wordBefore       = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*$`)
	caseOrEnd        = regexp.MustCompile(`(?i)\b(CASE|END)\b`)
	orAtLevel        = regexp.MustCompile(`(?i)\bOR\b`)
	selectOrFrom     = regexp.MustCompile(`(?i)\b(SELECT|FROM)\b`)
	// The three forms the checker reads, each right after the column.
	readEquals = regexp.MustCompile(`^\s*=\s*'([^']*)'`)
	readIn     = regexp.MustCompile(`(?i)^\s*IN\s*\(((?:\s*'[^']*'\s*,?)+)\)`)
	readAny    = regexp.MustCompile(`(?i)^\s*=\s*ANY\s*\(\s*'\{([^}']*)\}'(?:::[a-z_]+(?:\[\])?)?\s*\)`)
	literalIn  = regexp.MustCompile(`'([^']*)'`)
	// A following comparison of any other form.
	otherOperator = regexp.MustCompile(`(?i)^\s*(?:=|<>|!=|<|>|::|NOT\b|IN\b|IS\b|LIKE\b|ILIKE\b|SIMILAR\b|BETWEEN\b|~|@>|<@|&&|\|\|)`)
	// A preceding operator: a reversed comparison or an expression.
	operatorBefore = regexp.MustCompile(`(?i)(?:=|<>|!=|<|>|\bIN|\bLIKE|\bILIKE|\bIS|~|\|\||\+|-|\*|/)\s*$`)
)

// policyFunctions are the SQL functions of the collective access policy: a
// mention of the visibility as an argument of one of them is not a filter.
var policyFunctions = func() map[string]bool {
	names := map[string]bool{
		"collective_allows_read_transcript_from_facts":          true,
		"collective_allows_pull_transcript_from_facts":          true,
		"collective_allows_list_transcript_globally_from_facts": true,
	}
	for _, a := range collectiveaccess.AllActions {
		names["collective_allows_"+a.String()] = true
	}
	for _, f := range collectiveaccess.AllFacts {
		names[f.String()] = true
	}
	return names
}()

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

// CallFilter is what the checker read in the scope of one call of the row
// function: the literal values the transcript's visibility is compared with,
// and each mention of the visibility it could not place.
type CallFilter struct {
	Values     []string
	Unreadable []string
}

// RowCallFilters inspects one statement, with its comments stripped and the
// content of its string literals masked, and returns, for each call of
// rowFunction, what it read in the scope of that call. The scope is the arm of
// the EXISTS whose sub-select holds the call when that EXISTS stands in a WHERE
// or ON condition (the parenthesis that encloses that EXISTS, with the call's
// own sub-select); the EXISTS itself when it is a column of a SELECT list;
// or, for a call that is in no EXISTS, the whole statement outside every
// EXISTS sub-select (its join conditions and its WHERE). Every mention of the
// visibility in the scope is read or reported; none is ignored except those
// named below.
//
// Read, as a filter: `<alias>.visibility = 'v'`,
// `<alias>.visibility IN ('v', ...)` and `<alias>.visibility = ANY ('{v,...}')`,
// where alias is t or a name the statement binds to the table transcripts.
// Not a filter, and so not reported: the visibility as an argument of a
// function of the collective access policy, and a mention in a SELECT list.
//
// Not read, and so reported as unreadable (the check fails closed): a reversed
// comparison ('v' = t.visibility); `<>`, `!=`, `<`, `>`, `NOT IN`, `IS`,
// `LIKE` and the other operators; a cast on the column (t.visibility::text);
// `= ANY (ARRAY[...])` and any other right-hand side that is not a literal or
// a list of literals; the column as an argument of any other function; a
// mention inside CASE ... END; any mention in a statement that has a UNION or a
// WITH (CTE); an EXISTS in a WHERE or ON condition that holds the call and has
// no parenthesis of its own around its arm: no enclosing parenthesis, or one
// that also holds an OR at its own level (the scope is ambiguous). Not read at all, so outside this
// check: a filter written through another column or a join to another table, a
// filter in a view or a function the statement calls, and text built at run
// time other than the Go-built list whose built text the handler test reads.
func RowCallFilters(sql, rowFunction string) []CallFilter {
	text := StripSQLComments(sql)
	masked := maskLiterals(text)
	aliases := []string{"t"}
	for _, m := range transcriptsAlias.FindAllStringSubmatch(masked, -1) {
		if a := strings.ToLower(m[1]); a != "on" && a != "where" && a != "join" && a != "left" && a != "inner" && a != "as" {
			aliases = append(aliases, regexp.QuoteMeta(m[1]))
		}
	}
	mention := regexp.MustCompile(`(?i)\b(?:` + strings.Join(aliases, "|") + `)\.visibility\b`)
	call := regexp.MustCompile(`\b` + regexp.QuoteMeta(rowFunction) + `\s*\(`)
	wholeStatementUnreadable := unionOrCTE.MatchString(masked)

	var subs [][2]int
	var keywords []int
	for _, loc := range existsOpen.FindAllStringIndex(masked, -1) {
		open := loc[1] - 1
		if end := matchingParen(masked, open); end > 0 {
			subs = append(subs, [2]int{open, end + 1})
			keywords = append(keywords, loc[0])
		}
	}
	var out []CallFilter
	for n, loc := range call.FindAllStringIndex(masked, -1) {
		var cf CallFilter
		label := "call " + strconv.Itoa(n+1)
		start, end := 0, len(masked)
		own := -1
		for i, sp := range subs {
			if sp[0] < loc[0] && loc[0] < sp[1] && (own < 0 || sp[0] > subs[own][0]) {
				own = i
			}
		}
		var others [][2]int
		if own >= 0 && inSelectList(masked, keywords[own]) {
			// An EXISTS in a SELECT list is a value of its own: its scope is the
			// EXISTS itself.
			start, end = keywords[own], subs[own][1]
			for i, sp := range subs {
				if i != own && sp[0] >= start && sp[1] <= end && (sp[1] <= subs[own][0] || sp[0] >= subs[own][1]) {
					others = append(others, sp)
				}
			}
		} else if own >= 0 {
			arm := enclosingOpen(masked, keywords[own])
			if arm < 0 || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(masked[arm+1:keywords[own]])), "SELECT") {
				cf.Unreadable = append(cf.Unreadable, label+": the EXISTS that holds it stands in a WHERE or ON condition with no parenthesis of its own around its arm, so the check cannot read its scope")
				out = append(out, cf)
				continue
			}
			start, end = arm, matchingParen(masked, arm)+1
			if orAtLevel.MatchString(blankSpans(masked, nestedSpans(masked, start+1, end-1))[start+1 : end-1]) {
				cf.Unreadable = append(cf.Unreadable, label+": the EXISTS that holds it stands in a WHERE or ON condition with no parenthesis of its own around its arm (an OR at the same level), so the check cannot read its scope")
				out = append(out, cf)
				continue
			}
			for i, sp := range subs {
				if i != own && sp[0] >= start && sp[1] <= end && (sp[1] <= subs[own][0] || sp[0] >= subs[own][1]) {
					others = append(others, sp)
				}
			}
		} else {
			others = subs
		}
		scope := blankSpans(masked, others)
		for _, m := range mention.FindAllStringIndex(scope[start:end], -1) {
			at, after := start+m[0], start+m[1]
			if wholeStatementUnreadable {
				cf.Unreadable = append(cf.Unreadable, label+": a visibility comparison in a statement with UNION or WITH")
				continue
			}
			if inSelectList(masked, at) {
				continue
			}
			if open := enclosingOpen(masked, at); open >= 0 {
				if w := wordBefore.FindStringSubmatch(masked[:open]); w != nil && !isKeyword(w[1]) {
					if policyFunctions[strings.ToLower(w[1])] {
						continue
					}
					cf.Unreadable = append(cf.Unreadable, label+": the visibility is an argument of "+w[1]+"()")
					continue
				}
			}
			if inCase(masked, at) {
				cf.Unreadable = append(cf.Unreadable, label+": a visibility comparison inside CASE")
				continue
			}
			if operatorBefore.MatchString(masked[:at]) {
				cf.Unreadable = append(cf.Unreadable, label+": a reversed or computed visibility comparison")
				continue
			}
			rest, restText := masked[after:], text[after:]
			switch {
			case readAny.MatchString(restText):
				m := readAny.FindStringSubmatch(restText)
				for _, v := range strings.Split(m[1], ",") {
					cf.Values = append(cf.Values, strings.TrimSpace(v))
				}
			case readEquals.MatchString(restText):
				cf.Values = append(cf.Values, readEquals.FindStringSubmatch(restText)[1])
			case readIn.MatchString(restText):
				for _, lm := range literalIn.FindAllStringSubmatch(readIn.FindStringSubmatch(restText)[1], -1) {
					cf.Values = append(cf.Values, lm[1])
				}
			case otherOperator.MatchString(rest):
				op := strings.TrimSpace(otherOperator.FindString(rest))
				cf.Unreadable = append(cf.Unreadable, label+": a visibility comparison with "+op+" in a form the check does not read")
			default:
				cf.Unreadable = append(cf.Unreadable, label+": a mention of the visibility the check cannot place")
			}
		}
		out = append(out, cf)
	}
	return out
}

// isKeyword reports whether w is a SQL keyword that can stand before '('.
func isKeyword(w string) bool {
	switch strings.ToUpper(w) {
	case "AND", "OR", "NOT", "WHERE", "ON", "EXISTS", "IN", "SELECT", "WHEN", "THEN", "ELSE", "AS", "FROM", "JOIN", "HAVING", "BY", "VALUES", "ANY", "ALL":
		return true
	}
	return false
}

// inSelectList reports whether pos is in a SELECT list at its own depth: the
// nearest SELECT or FROM before it, at the same parenthesis level, is SELECT.
func inSelectList(masked string, pos int) bool {
	open := enclosingOpen(masked, pos)
	from := open + 1
	level := blankSpans(masked, nestedSpans(masked, from, pos))
	matches := selectOrFrom.FindAllStringSubmatch(level[from:pos], -1)
	return len(matches) > 0 && strings.EqualFold(matches[len(matches)-1][1], "SELECT")
}

// inCase reports whether pos is between a CASE and its END at its own depth.
func inCase(masked string, pos int) bool {
	open := enclosingOpen(masked, pos)
	from := open + 1
	level := blankSpans(masked, nestedSpans(masked, from, pos))
	depth := 0
	for _, m := range caseOrEnd.FindAllStringSubmatch(level[from:pos], -1) {
		if strings.EqualFold(m[1], "CASE") {
			depth++
		} else if depth > 0 {
			depth--
		}
	}
	return depth > 0
}

// nestedSpans returns the parenthesised spans that start in [from, to) and
// close before to, so a check reads only its own level.
func nestedSpans(s string, from, to int) [][2]int {
	var spans [][2]int
	for i := from; i < to; i++ {
		if s[i] == '(' {
			if end := matchingParen(s, i); end > 0 && end < to {
				spans = append(spans, [2]int{i, end + 1})
				i = end
			}
		}
	}
	return spans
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

// FilterProblems checks one statement against its declaration. Each mention
// of the visibility that RowCallFilters cannot place is a problem. When
// declared is true, every call of rowFunction must have a comparison of the
// transcript's visibility with 'shared' alone in its scope; a call without
// one, or a statement with no call, is a problem, so a filter kept on one of
// two arms fails. When declared is false and undeclaredAllowed is false, a
// call with any visibility comparison in its scope is a problem. It promises
// only what RowCallFilters reads (see its "Not read" list).
func FilterProblems(sql, rowFunction string, declared, undeclaredAllowed bool) []string {
	calls := RowCallFilters(sql, rowFunction)
	var problems []string
	if declared && len(calls) == 0 {
		return []string{"declares a visibility filter but calls " + rowFunction + " nowhere"}
	}
	for i, cf := range calls {
		problems = append(problems, cf.Unreadable...)
		label := "call " + strconv.Itoa(i+1) + " of " + rowFunction
		switch {
		case declared && !OnlyValue(cf.Values, "shared"):
			problems = append(problems, label+" has no filter of the visibility on 'shared' alone in its scope (found "+strings.Join(cf.Values, ", ")+")")
		case !declared && !undeclaredAllowed && len(cf.Values) > 0:
			problems = append(problems, label+" has a visibility filter in its scope ("+strings.Join(cf.Values, ", ")+") that the manifest does not declare")
		}
	}
	return problems
}
