package scanner

import (
	"bytes"
	"regexp"
	"strings"
)

// HasPrivateKeyText reports whether content holds text of a private key next to
// a line that marks one: directly after a BEGIN line or after the placeholder
// <PRIVATE_KEY>, which some versions of Peasant wrote in place of the BEGIN line
// alone, or directly before an END line. A marker with no key text beside it,
// as in prose or code, does not count.
//
// content is the stored JSON. Escapes are read at any depth, so a key inside
// JSON inside JSON is found too. Between two markers each byte is read at most
// twice, so the time follows the size.
func HasPrivateKeyText(content []byte) bool {
	previousEnd := 0
	marker, found := nextKeyMarker(content, 0)
	for found {
		next, more := nextKeyMarker(content, marker.end)
		if marker.closes {
			from := max(previousEnd, marker.start-keyWindowBytes)
			to := min(len(content), marker.end+keyPrefixBytes)
			if more {
				to = min(to, next.start)
			}
			suffix, _, _ := strings.Cut(decodeEscapes(content[marker.end:to]), "\n")
			if keyTextBefore(decodeEscapes(content[from:marker.start]), suffix) {
				return true
			}
		} else {
			to := min(len(content), marker.end+keyWindowBytes)
			if more {
				to = min(to, next.start)
			}
			from := max(previousEnd, marker.start-keyPrefixBytes)
			if keyTextAfter(lastLine(decodeEscapes(content[from:marker.start])), decodeEscapes(content[marker.end:to])) {
				return true
			}
		}
		previousEnd = marker.end
		marker, found = next, more
	}
	return false
}

const (
	// keyWindowBytes is how much stored text is read on one side of a marker.
	// It holds the header lines of a key and a few lines of its text.
	keyWindowBytes = 4096
	// keyPrefixBytes is the longest text on one side of a marker that is looked
	// for beside the other lines too: a file name, a date, an echo command, the
	// sign "cat -e" puts at a line end or the brackets of a word diff.
	keyPrefixBytes = 256
	// keyPieceMin is the length from which a run of base64 characters is taken
	// for key text. Examples often show the first 16 characters, which are the
	// same in every RSA key of a size.
	keyPieceMin = 20
	// keyPieceCertain is the length from which nothing around it is asked.
	keyPieceCertain = 40
	// keyHeaderLines is how many lines after a BEGIN line are read.
	keyHeaderLines = 16
	// keyBlankLines is how many lines without text can follow each other.
	keyBlankLines = 4
)

type keyMarker struct {
	start, end int
	closes     bool
}

var (
	keyMarkerWord    = []byte("PRIVATE")
	keyMarkerPattern = regexp.MustCompile(`(?:-----|---- )(BEGIN|END) (?:[A-Z0-9]{1,16} ){0,3}PRIVATE KEY(?: BLOCK)?(?:-----| ----)|(?:<|\\u003[cC]|&lt;)PRIVATE_KEY(?:>|\\+u003[eE]|&gt;)`)

	terminalCodePattern = regexp.MustCompile(`\x1b\[[0-9;]{0,16}[A-Za-z]`)
	keyLineNumber       = regexp.MustCompile(`^[0-9]{1,7}(?:[:.)|\t │→-]|$)`)
	keyLoneSign         = regexp.MustCompile(`^(?:[+/]{1,3}(?:[ \t"']|$)|-{1,3}(?:[^-]|$))`)
	keyHeaderPattern    = regexp.MustCompile(`^[+]?(?:Proc-Type|DEK-Info|Version|Comment|Hash|Charset|MessageID|Subject|Content-Domain|X-[A-Za-z0-9-]{1,40}):`)
	keyNextString       = regexp.MustCompile(`["'][ \t]*,`)
)

var keySpellings = strings.NewReplacer("\r\n", "\n", "\r", "\n", ">>", ">")

// keyDecoration are the characters that tools and people print around the lines
// of a key.
const keyDecoration = " \t\"'`,;\\>|#*()│→\u00a0\ufeff\u200b"

// nextKeyMarker finds the first marker at or after from. Every marker holds the
// word PRIVATE, and looking for that alone is much faster than the pattern.
func nextKeyMarker(content []byte, from int) (keyMarker, bool) {
	for at := from; ; {
		i := bytes.Index(content[at:], keyMarkerWord)
		if i < 0 {
			return keyMarker{}, false
		}
		at += i
		after := content[at+len(keyMarkerWord):]
		if !bytes.HasPrefix(after, []byte(" KEY")) && !bytes.HasPrefix(after, []byte("_KEY")) {
			at += len(keyMarkerWord)
			continue
		}
		start := max(from, at-80)
		window := content[start:min(len(content), at+40)]
		for _, loc := range keyMarkerPattern.FindAllSubmatchIndex(window, -1) {
			if start+loc[0] <= at && at < start+loc[1] {
				closes := loc[2] >= 0 && window[loc[2]] == 'E'
				return keyMarker{start: start + loc[0], end: start + loc[1], closes: closes}, true
			}
		}
		at += len(keyMarkerWord)
	}
}

// decodeEscapes returns text with its escape sequences replaced by what they
// stand for, with any number of backslashes in front, and every line end as one
// line feed. ">>" becomes ">", because a file that is written line by line often
// starts with the one and goes on with the other.
func decodeEscapes(text []byte) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		if text[i] != '\\' {
			out.WriteByte(text[i])
			i++
			continue
		}
		for i < len(text) && text[i] == '\\' {
			i++
		}
		if i == len(text) {
			break
		}
		if r, width := escapedRune(text[i:]); width > 0 {
			out.WriteRune(r)
			i += width
		} else {
			out.WriteByte('\\')
		}
	}
	decoded := terminalCodePattern.ReplaceAllString(out.String(), "")
	return keySpellings.Replace(decoded)
}

func escapedRune(text []byte) (rune, int) {
	switch text[0] {
	case 'n':
		return '\n', 1
	case 'r':
		return '\r', 1
	case 't':
		return '\t', 1
	case '"', '\'', '/':
		return rune(text[0]), 1
	case 'u':
		if len(text) < 5 {
			return 0, 0
		}
		var r rune
		for _, c := range text[1:5] {
			digit := bytes.IndexByte([]byte("0123456789abcdef"), c|0x20)
			if digit < 0 {
				return 0, 0
			}
			r = r<<4 | rune(digit)
		}
		return r, 5
	}
	return 0, 0
}

// keyTextAfter reports whether text starts with the text of a key. prefix is
// what stands in front of the marker on its line.
func keyTextAfter(prefix, text string) bool {
	if skipDecoration(prefix) == "" {
		prefix = ""
	}
	blank, nextString, suffix := 0, false, ""
	for n, line := range strings.SplitN(text, "\n", keyHeaderLines+1) {
		if n > 0 {
			line, _ = cutKeyPrefix(line, prefix)
		}
		if suffix != "" && line == suffix {
			line = ""
		}
		rest := skipDecoration(line)
		nextString = nextString || keyNextString.MatchString(line[:len(line)-len(rest)])
		for keyHeaderPattern.MatchString(rest) {
			// A header line ends with its line, or with its string in an array.
			blank = -1
			end := keyNextString.FindStringIndex(rest)
			if end == nil {
				rest = ""
				break
			}
			nextString = true
			rest = skipDecoration(rest[end[1]:])
		}
		if rest == "" {
			// The rest of the marker's own line is no blank line.
			if n > 0 {
				blank++
			}
			if blank > keyBlankLines {
				return false
			}
			continue
		}
		piece := rest[:keyRun(rest)]
		if suffix != "" {
			// What stands after the marker has to stand after the key text too.
			// Without that, it is a sentence or a line of code.
			end := strings.Index(rest, suffix)
			if end < 0 || end > len(piece) {
				return false
			}
			piece, rest = rest[:end], rest[:end]
		} else if n == 0 && !isKeyPiece(piece) && len(line) <= keyPrefixBytes {
			suffix = line
			continue
		}
		if !isKeyPiece(piece) || nextString && len(piece) < keyPieceCertain {
			return false
		}
		return keyPieceEnds(rest[len(piece):], len(piece) >= keyPieceCertain)
	}
	return false
}

// keyPieceEnds reports whether what follows a piece leaves it a piece of a key,
// and not a part of a name, a token or an object member.
func keyPieceEnds(rest string, certain bool) bool {
	if rest == "" {
		return true
	}
	if strings.HasPrefix(strings.TrimLeft(rest, "\"' \t"), ":") || strings.ContainsRune("_@%(", rune(rest[0])) {
		return false
	}
	if rest[0] == '-' && !strings.HasPrefix(rest, "----") {
		return false
	}
	if rest[0] == '.' && len(rest) > 1 && keyRun(rest[1:2]) == 1 {
		return false
	}
	if certain {
		return true
	}
	rest = strings.TrimLeft(rest, keyDecoration)
	return rest == "" || strings.ContainsAny(rest[:1], ".[]}<-+") || strings.HasPrefix(rest, "…")
}

// keyTextBefore reports whether text ends with the text of a key. suffix is what
// stands after the marker on its line.
func keyTextBefore(text, suffix string) bool {
	lines := strings.Split(text, "\n")
	last := lines[len(lines)-1]
	switch trailingKeyText(last) {
	case keyTextFull:
		return true
	case keyTextNone, keyTextShort:
	}
	// Other text in front of the END line has to stand in front of the other
	// lines too. Without that, it is a sentence or a line of code.
	prefix := last
	if skipDecoration(last) == "" {
		prefix = ""
	}
	short, blank := 0, 0
	for i := len(lines) - 2; i >= 0; i-- {
		line, matches := cutKeyPrefix(cutKeySuffix(lines[i], suffix), prefix)
		if !matches {
			return false
		}
		line = skipDecoration(line)
		if line == "" {
			if blank++; blank > keyBlankLines {
				return false
			}
			continue
		}
		switch trailingKeyText(line) {
		case keyTextFull:
			return true
		case keyTextShort:
			// The end of the key, and the checksum of a PGP key.
			if short++; short > 2 {
				return false
			}
		case keyTextNone:
			return false
		}
	}
	return false
}

type keyTextKind uint8

const (
	keyTextNone keyTextKind = iota
	keyTextShort
	keyTextFull
)

// trailingKeyText says what a line ends in. Short is one piece on its own that
// only the line above can tell from a word.
func trailingKeyText(line string) keyTextKind {
	body := trimDecorationEnd(line)
	start := len(body) - keyRunBack(body)
	piece, before := body[start:], body[:start]
	if piece == "" {
		return keyTextNone
	}
	front := trimDecorationEnd(before)
	switch {
	case isKeyPiece(piece) && (len(piece) >= keyPieceCertain || !keyNextString.MatchString(line[len(body):])):
		if front == before && front != "" && strings.ContainsRune("_-@%.=", rune(front[len(front)-1])) &&
			skipDecoration(before[strings.LastIndexByte(before, '"')+1:]) != "" {
			return keyTextNone // the end of a name or a token
		}
		return keyTextFull
	case isKeyPiece(front[len(front)-keyRunBack(front):]):
		return keyTextFull // the short end after a full piece on the same line
	case strings.TrimSpace(front) == "" || skipDecoration(before) == "":
		if len(piece) >= 8 && strings.HasSuffix(piece, "=") && !isWordLike(piece) {
			return keyTextFull
		}
		return keyTextShort
	}
	return keyTextNone
}

// skipDecoration removes what tools print in front of a line: spaces, quotes, a
// comment or diff sign and a line number.
func skipDecoration(line string) string {
	for {
		rest := strings.TrimLeft(line, keyDecoration)
		if keyLoneSign.MatchString(rest) {
			rest = strings.TrimLeft(rest, "+/-")
		} else if found := keyLineNumber.FindString(rest); found != "" {
			rest = rest[len(found):]
		}
		if rest == line {
			return line
		}
		line = rest
	}
}

// trimDecorationEnd removes what stands between a line of a key and its end. A
// sign that is apart from any text joins two strings or starts a line of a
// patch.
func trimDecorationEnd(line string) string {
	for {
		rest := strings.TrimRight(line, keyDecoration)
		if signs := strings.TrimRight(rest, "+/-"); len(signs) < len(rest) && len(rest)-len(signs) <= 3 &&
			(signs == "" || strings.HasSuffix(signs, " ") || strings.HasSuffix(signs, `"`)) {
			rest = signs
		}
		if rest == line {
			return line
		}
		line = rest
	}
}

// cutKeyPrefix removes prefix from the front of line. Any digits match digits
// and any spaces match spaces, because a line number and a date change from line
// to line. In JSON the first line of a string has the start of the document in
// front of it, so what follows a quote is tried as well.
func cutKeyPrefix(line, prefix string) (string, bool) {
	if rest, matches := cutExactKeyPrefix(line, prefix); matches {
		return rest, true
	}
	for i := range len(prefix) {
		if prefix[i] == '"' && skipDecoration(prefix[i:]) != "" {
			if rest, matches := cutExactKeyPrefix(line, prefix[i+1:]); matches {
				return rest, true
			}
		}
	}
	for i := range len(line) {
		if line[i] == '"' {
			if rest, matches := cutExactKeyPrefix(line[i+1:], prefix); matches {
				return rest, true
			}
		}
	}
	return line, false
}

// cutKeySuffix removes from the end of line what also stands after the marker.
// In JSON the rest of the document can follow the last line of a string, so what
// stands in front of a quote is tried as well.
func cutKeySuffix(line, suffix string) string {
	for end := len(suffix); end > 0; end = strings.LastIndexByte(suffix[:end], '"') {
		if rest, cut := strings.CutSuffix(line, suffix[:end]); cut {
			return rest
		}
	}
	return line
}

func cutExactKeyPrefix(line, prefix string) (string, bool) {
	const digits, spaces = "0123456789", " \t"
	rest := line
	for prefix != "" {
		if after := strings.TrimLeft(prefix, digits); after != prefix {
			number := strings.TrimLeft(rest, digits)
			if number == rest {
				return line, false
			}
			prefix, rest = after, number
			continue
		}
		if after := strings.TrimLeft(prefix, spaces); after != prefix {
			prefix, rest = after, strings.TrimLeft(rest, spaces)
			continue
		}
		// grep writes ":" after a line that matches and "-" after its neighbours.
		if rest == "" || rest[0] != prefix[0] && !(prefix[0] == ':' && rest[0] == '-') {
			return line, false
		}
		prefix, rest = prefix[1:], rest[1:]
	}
	return rest, true
}

func lastLine(text string) string { return text[strings.LastIndexByte(text, '\n')+1:] }

func isKeyByte(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '/' || c == '='
}

func keyRun(text string) int {
	n := 0
	for n < len(text) && isKeyByte(text[n]) {
		n++
	}
	return n
}

func keyRunBack(text string) int {
	n := 0
	for n < len(text) && isKeyByte(text[len(text)-1-n]) {
		n++
	}
	return n
}

// isKeyPiece reports whether a run of base64 characters is long enough and mixed
// enough to be a line of a key, and not a hash, a path, a long name or a
// setting.
func isKeyPiece(piece string) bool {
	body := strings.TrimRight(piece, "=")
	if len(body) < keyPieceMin || strings.Contains(body, "=") {
		return false
	}
	return !isWordLike(piece)
}

func isWordLike(piece string) bool {
	body := strings.TrimRight(piece, "=")
	var uppers, lowers, digits, signs, humps, hex int
	for i := range len(body) {
		c := body[i]
		switch {
		case 'A' <= c && c <= 'Z':
			uppers++
			if i > 0 && 'a' <= body[i-1] && body[i-1] <= 'z' {
				humps++
			}
		case 'a' <= c && c <= 'z':
			lowers++
		case '0' <= c && c <= '9':
			digits++
		default:
			signs++
		}
		if strings.IndexByte("0123456789abcdefABCDEF", c) >= 0 {
			hex++
		}
	}
	switch {
	case lowers == 0 || uppers == 0:
		// A word, a number, a hash or a path. A long run of capitals is a
		// made-up key.
		return len(body) < keyPieceCertain || hex == len(body) || lowers > 0
	case signs >= 2 && digits == 0 && uppers*4 < len(body):
		return true // a path
	case digits > 0:
		return false
	}
	return uppers*3 <= len(body) && humps*4 <= len(body) // a name in camel case
}
