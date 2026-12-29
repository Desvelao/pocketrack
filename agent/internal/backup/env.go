package backup

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"agent/internal/manifest"
)

// variable is one assignment in a file of variables. The value, with its quotes, is text[start:end].
type variable struct {
	name       string
	start, end int
	value      string // without the quotes, escapes as written
	comment    bool   // it is in a comment, so Compose does not read it
}

// commented is an assignment that was switched off. With "name: value" only one word is a value, the rest is prose.
var commented = regexp.MustCompile(`^#[#\s]*(?:export\s+)?([A-Za-z0-9_.\[\]-]+)(?:[ \t]*=[ \t]*(.*?)|:[ \t]+("[^"]*"?|'[^']*'?|\S+))[ \t\r]*$`)

var exported = regexp.MustCompile(`^export\s+`)

// variables finds the assignments the way Compose reads them (compose-go, package dotenv): a quoted value can have
// several lines, and "NAME: value" works too. odd says that there is something that could not be understood.
func variables(text string) (out []variable, odd bool) {
	at := len(text) - len(strings.TrimPrefix(text, "\uFEFF"))
	// line returns where the line that goes on at i ends, without its line break.
	line := func(i int) int {
		if n := strings.IndexByte(text[i:], '\n'); n >= 0 {
			i += n
		} else {
			i = len(text)
		}
		if i > 0 && text[i-1] == '\r' {
			i--
		}
		return i
	}
	for {
		at += len(text[at:]) - len(strings.TrimLeftFunc(text[at:], unicode.IsSpace))
		if at >= len(text) {
			return out, odd
		}
		if text[at] == '#' {
			end := max(line(at), at)
			if m := commented.FindStringSubmatchIndex(text[at:end]); m != nil {
				from, to := m[4], m[5]
				if from < 0 {
					from, to = m[6], m[7]
				}
				v := variable{name: text[at+m[2] : at+m[3]], start: at + from, end: at + to, comment: true}
				v.value, odd = unquote(text[v.start:v.end], odd)
				out = append(out, v)
			}
			at = end
			continue
		}
		if p := exported.FindString(text[at:]); p != "" {
			at += len(p)
		}
		n := strings.IndexAny(text[at:], "=:\n")
		if n < 0 {
			return out, odd // a name alone takes its value from outside
		}
		name := strings.TrimSpace(text[at : at+n])
		sep := text[at+n]
		at += n + 1
		if sep == '\n' {
			odd = odd || strings.ContainsAny(name, " \t")
			continue
		}
		if name == "" || strings.ContainsAny(name, " \t\"'") {
			odd, at = true, max(line(at), at)
			continue
		}
		for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
			at++
		}
		v := variable{name: name, start: at}
		if at < len(text) && (text[at] == '"' || text[at] == '\'') {
			end := closing(text, at)
			if end < 0 {
				v.end, v.value, odd = len(text), text[at+1:], true
				return append(out, v), odd
			}
			v.end, v.value = end+1, text[at+1:end]
		} else {
			v.end = max(line(at), at)
			v.value = strings.TrimSpace(text[at:v.end])
		}
		out, at = append(out, v), v.end
	}
}

// closing returns where the quote that starts at i ends, or -1.
func closing(text string, i int) int {
	for j := i + 1; j < len(text); j++ {
		if text[j] == '\\' {
			j++
		} else if text[j] == text[i] {
			return j
		}
	}
	return -1
}

// unquote removes the quotes of a value in a comment. One that goes on in the next lines cannot be followed.
func unquote(v string, odd bool) (string, bool) {
	if v == "" || v[0] != '"' && v[0] != '\'' {
		return v, odd
	}
	if end := closing(v, 0); end >= 0 {
		return v[1:end], odd
	}
	return v[1:], true
}

// blank removes private values from a file of variables. odd says that the result needs a look by the user.
func blank(text string) (clean string, names, values []string, odd bool) {
	found, odd := variables(text)
	var out strings.Builder
	done := 0
	for _, v := range found {
		if v.value == "" || !manifest.IsSecret(v.name) && !withPassword.MatchString(v.value) {
			continue
		}
		out.WriteString(text[done:v.start])
		done = v.end
		// What follows a quoted value on its line must not become the new value.
		rest, _, _ := strings.Cut(text[done:], "\n")
		if rest = strings.TrimSpace(rest); strings.HasPrefix(rest, "#") {
			done += len(strings.TrimRight(strings.SplitN(text[done:], "\n", 2)[0], "\r"))
		} else if rest != "" {
			out.WriteString("\n")
		}
		if len(v.value) >= 4 {
			values = append(values, v.value)
		}
		if !v.comment && !slices.Contains(names, v.name) {
			names = append(names, v.name)
		}
	}
	out.WriteString(text[done:])
	return out.String(), names, values, odd
}
