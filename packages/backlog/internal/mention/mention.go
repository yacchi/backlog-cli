// Package mention converts @userId / @name written in free text into Backlog's
// mention syntax (<@U{id}>) so that Backlog notifies the mentioned project member.
package mention

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

// Conversion is one @token replaced by a user mention.
type Conversion struct {
	Token  string // token without '@', as written
	UserID int    // numeric Backlog user id (api.User.ID)
}

const (
	// trailingPunct lists characters that are never part of a token when they end it.
	trailingPunct = ".,:;!?、。）)」』]"
	// openingChars lists characters that may directly precede an '@' candidate
	// (in addition to whitespace and the start of the text).
	openingChars = "(（「『["
)

// candidate is one '@' + token occurrence found in the text.
type candidate struct {
	start int    // byte offset of '@'
	end   int    // byte offset just after the token
	token string // token without '@' and without trailing punctuation
}

// HasCandidate reports whether text contains any '@' candidate per the rules (cheap, no API).
func HasCandidate(text string) bool {
	return len(candidates(text)) > 0
}

// Convert applies the rules to text using the given project users.
func Convert(text string, users []api.User) (out string, converted []Conversion, unresolved []string) {
	cands := candidates(text)
	if len(cands) == 0 {
		return text, nil, nil
	}

	var b strings.Builder
	last := 0
	for _, c := range cands {
		b.WriteString(text[last:c.start])
		matched := matchUsers(c.token, users)
		if len(matched) == 1 {
			b.WriteString(fmt.Sprintf("<@U%d>", matched[0].ID))
			converted = append(converted, Conversion{Token: c.token, UserID: matched[0].ID})
		} else {
			b.WriteString(text[c.start:c.end])
			unresolved = append(unresolved, c.token)
		}
		last = c.end
	}
	b.WriteString(text[last:])

	return b.String(), converted, unresolved
}

// Apply: if !HasCandidate(text) returns text unchanged with no API call. Otherwise fetches
// client.GetProjectUsers(ctx, projectKey), runs Convert, writes one line per conversion
// "mention: @<token> → <@U<id>>" and per unresolved token
// "mention: @<token> not converted (ambiguous or not a project member)" to w,
// and returns the converted text. On fetch error writes
// "mention: could not load project users (<err>); posting text unchanged" to w and returns text.
func Apply(ctx context.Context, client *api.Client, projectKey string, text string, w io.Writer) string {
	if !HasCandidate(text) {
		return text
	}

	users, err := client.GetProjectUsers(ctx, projectKey)
	if err != nil {
		_, _ = fmt.Fprintf(w, "mention: could not load project users (%v); posting text unchanged\n", err)
		return text
	}

	out, converted, unresolved := Convert(text, users)
	for _, c := range converted {
		_, _ = fmt.Fprintf(w, "mention: @%s → <@U%d>\n", c.Token, c.UserID)
	}
	for _, token := range unresolved {
		_, _ = fmt.Fprintf(w, "mention: @%s not converted (ambiguous or not a project member)\n", token)
	}

	return out
}

// candidates returns every '@' candidate outside code and existing mention syntax.
func candidates(text string) []candidate {
	var out []candidate
	for i := 0; i < len(text); {
		if end, ok := skipEnd(text, i); ok {
			i = end
			continue
		}

		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '@' && isBoundary(text, i) {
			if c, ok := tokenAt(text, i); ok {
				out = append(out, c)
				i = c.end
				continue
			}
		}
		i += size
	}
	return out
}

// skipEnd reports where a region that must not be converted ends, when one starts at byte offset i.
// Regions are fenced code blocks, {code} blocks, inline backtick spans and existing <@...> mentions.
// An unclosed fenced or {code} block runs to the end of the text.
func skipEnd(text string, i int) (int, bool) {
	rest := text[i:]
	switch {
	case strings.HasPrefix(rest, "```"):
		if j := strings.Index(rest[3:], "```"); j >= 0 {
			return i + 3 + j + 3, true
		}
		return len(text), true

	case strings.HasPrefix(rest, "{code"):
		after := rest[len("{code"):]
		var tagLen int
		switch {
		case strings.HasPrefix(after, "}"):
			tagLen = len("{code}")
		case strings.HasPrefix(after, ":"):
			k := strings.IndexByte(after, '}')
			if k < 0 {
				return 0, false
			}
			tagLen = len("{code") + k + 1
		default:
			return 0, false
		}
		body := i + tagLen
		if j := strings.Index(text[body:], "{/code}"); j >= 0 {
			return body + j + len("{/code}"), true
		}
		return len(text), true

	case strings.HasPrefix(rest, "`"):
		if j := strings.IndexByte(rest[1:], '`'); j >= 0 && !strings.Contains(rest[1:1+j], "\n") {
			return i + 1 + j + 1, true
		}
		return 0, false

	case strings.HasPrefix(rest, "<@"):
		j := strings.IndexByte(rest, '>')
		if j >= 0 && strings.IndexFunc(rest[2:j], unicode.IsSpace) < 0 {
			return i + j + 1, true
		}
		return 0, false
	}
	return 0, false
}

// isBoundary reports whether the '@' at byte offset i may start a candidate: it must be at the
// start of the text, after whitespace, or after one of openingChars. An alphanumeric character
// before '@' never qualifies, so e-mail addresses are left alone.
func isBoundary(text string, i int) bool {
	if i == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(text[:i])
	return unicode.IsSpace(prev) || strings.ContainsRune(openingChars, prev)
}

// tokenAt reads the token after the '@' at byte offset at. The token is the maximal run of
// non-whitespace characters with trailing punctuation removed.
func tokenAt(text string, at int) (candidate, bool) {
	start := at + 1
	end := start
	for end < len(text) {
		r, size := utf8.DecodeRuneInString(text[end:])
		if unicode.IsSpace(r) {
			break
		}
		end += size
	}

	token := strings.TrimRightFunc(text[start:end], func(r rune) bool {
		return strings.ContainsRune(trailingPunct, r)
	})
	if token == "" {
		return candidate{}, false
	}
	return candidate{start: at, end: start + len(token), token: token}, true
}

// matchUsers returns the distinct project users whose userId, or whose name with all
// whitespace removed, equals token (ASCII letters compared case-insensitively).
func matchUsers(token string, users []api.User) []api.User {
	var matched []api.User
	seen := make(map[int]bool)
	for _, u := range users {
		if !asciiEqualFold(u.UserID, token) && !asciiEqualFold(stripSpaces(u.Name), token) {
			continue
		}
		if seen[u.ID] {
			continue
		}
		seen[u.ID] = true
		matched = append(matched, u)
	}
	return matched
}

// asciiEqualFold compares a and b, folding only ASCII letters; other bytes must match exactly.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if asciiLower(a[i]) != asciiLower(b[i]) {
			return false
		}
	}
	return true
}

func asciiLower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// stripSpaces removes every whitespace character from s.
func stripSpaces(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}
