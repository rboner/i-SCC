package writer

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// growing reads the text of one field out of a JSON object that is still
// being written: {"subject": "Kış indi. It returns as much of the value as is
// certain. A value that ends in the middle of an escape is returned without
// it, because the rest decides which letter it is.
//
// It is for showing a text while it arrives and for nothing else. What is
// kept is read from the whole answer, with a JSON decoder.
func growing(partial, field string) string {
	s := strings.TrimLeft(partial, " \t\r\n")
	s, ok := strings.CutPrefix(s, "{")
	if !ok {
		return ""
	}
	for {
		s = strings.TrimLeft(s, " \t\r\n,")
		key, rest, whole := quoted(s)
		if !whole {
			return ""
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		if rest, ok = strings.CutPrefix(rest, ":"); !ok {
			return ""
		}
		value, after, whole := quoted(strings.TrimLeft(rest, " \t\r\n"))
		if key == field {
			return value
		}
		if !whole {
			return ""
		}
		s = after
	}
}

// quoted reads a JSON string from the start of s. It returns what it holds so
// far, what follows it, and whether its closing mark was there. Only strings
// are read: the answers this is for have no other values.
func quoted(s string) (value, rest string, whole bool) {
	s, ok := strings.CutPrefix(s, `"`)
	if !ok {
		return "", s, false
	}
	var b strings.Builder
	for len(s) > 0 {
		switch s[0] {
		case '"':
			return b.String(), s[1:], true
		case '\\':
			letter, used := escape(s)
			if used == 0 {
				return b.String(), "", false
			}
			b.WriteString(letter)
			s = s[used:]
		default:
			r, size := utf8.DecodeRuneInString(s)
			if r == utf8.RuneError && size <= 1 {
				return b.String(), "", false // half a letter
			}
			b.WriteRune(r)
			s = s[size:]
		}
	}
	return b.String(), "", false
}

// escape reads one escape from the start of s and says how much of s it
// takes: 0 when it is not all there yet.
func escape(s string) (letter string, used int) {
	if len(s) < 2 {
		return "", 0
	}
	if s[1] != 'u' {
		if to, ok := map[byte]string{'"': `"`, '\\': `\`, '/': "/", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t"}[s[1]]; ok {
			return to, 2
		}
		return "\uFFFD", 2
	}
	unit := func(s string) (rune, bool) {
		if len(s) < 6 || s[0] != '\\' || s[1] != 'u' {
			return 0, false
		}
		n, err := strconv.ParseUint(s[2:6], 16, 16)
		return rune(n), err == nil
	}
	if len(s) < 6 {
		return "", 0
	}
	first, ok := unit(s)
	if !ok {
		return "\uFFFD", 6
	}
	if !utf16.IsSurrogate(first) {
		return string(first), 6
	}
	// A letter outside of the first plane is written as two escapes.
	if len(s) < 12 && strings.HasPrefix(`\u`, s[6:min(len(s), 8)]) {
		return "", 0
	}
	second, ok := unit(s[6:])
	if both := utf16.DecodeRune(first, second); ok && both != utf8.RuneError {
		return string(both), 12
	}
	return "\uFFFD", 6
}
