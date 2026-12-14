package rules

import (
	"errors"
	"path"
	"strings"
	"unicode"
)

// One syntax for every path a rule names: anchored at the repository's root,
// `*` within a directory, `**` across any number of them, and no negation,
// so what a list covers never depends on its order.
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

func match(pattern, name string) bool {
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(pattern, name []string) bool {
	for len(pattern) > 0 {
		if pattern[0] == "**" {
			for skip := 0; skip <= len(name); skip++ {
				if matchSegments(pattern[1:], name[skip:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if matched, _ := path.Match(pattern[0], name[0]); !matched {
			return false
		}
		pattern, name = pattern[1:], name[1:]
	}
	return len(name) == 0
}
