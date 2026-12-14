package rules

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
	"unicode"
)

// One syntax for every path a rule names: anchored at the repository's root,
// `*` within a directory, `**` across any number of them, no negation, so
// what a list covers never depends on its order, and no escapes, so a pattern
// means only what it reads as.
func checkPattern(pattern string) error {
	switch {
	case pattern == "":
		return errors.New("is empty")
	case strings.HasPrefix(pattern, "!"):
		return errors.New("starts with !, and a pattern cannot be negated")
	case strings.HasPrefix(pattern, "/"):
		return errors.New("starts with /; a pattern is already anchored at the repository's root")
	case strings.ContainsFunc(pattern, unicode.IsControl):
		return errors.New("holds a control character")
	case strings.Contains(pattern, `\`):
		return errors.New(`holds a \, and a pattern escapes nothing`)
	}
	for _, segment := range strings.Split(pattern, "/") {
		switch {
		case segment == "":
			return errors.New("has an empty path segment")
		case segment == "." || segment == "..":
			return errors.New("has a . or .. segment")
		case segment == "**":
			continue
		case strings.Contains(segment, "**"):
			return errors.New("uses ** within a segment; ** stands alone, as in a/**/b")
		}
		if _, err := path.Match(segment, ""); err != nil {
			return errors.New("is not a valid pattern")
		}
	}
	return nil
}

// A repository writes its patterns, so matching one costs time in proportion
// to the pattern's segments times the path's, however many ** it stacks.
func match(pattern, name string) bool {
	segments := strings.Split(name, "/")
	// reached[i]: the pattern so far matches the first i segments of the path.
	reached := make([]bool, len(segments)+1)
	reached[0] = true
	for _, part := range strings.Split(pattern, "/") {
		next := make([]bool, len(segments)+1)
		// ** reaches every position at or past the first one reached.
		spanned := false
		for i, ok := range reached {
			if part == "**" {
				spanned = spanned || ok
				next[i] = spanned
				continue
			}
			if ok && i < len(segments) {
				if matched, _ := path.Match(part, segments[i]); matched {
					next[i+1] = true
				}
			}
		}
		reached = next
	}
	return reached[len(segments)]
}

// What Panel reads is data: a pattern a repository wrote is shown quoted, so
// words in it cannot read as part of Panel's own text, and with < and >
// escaped, a tag in it cannot close the text it stands in.
func Quote(pattern string) string {
	// A string always encodes, so there is no error to handle.
	encoded, _ := json.Marshal(pattern)
	return string(encoded)
}
