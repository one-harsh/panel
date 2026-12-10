package files

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/one-harsh/panel/internal/tools"
)

// A pattern without a slash is a file's name, found in any directory, so the
// common question, where is the file called this, needs no path. With a
// slash it is a path from the root, where ** spans any number of directories.
type pattern struct {
	segments []string
	byName   bool
}

func compile(text string) (pattern, error) {
	if strings.TrimSpace(text) == "" {
		return pattern{}, errors.New("find_files needs a pattern")
	}
	byName := !strings.Contains(text, "/")
	cleaned := tools.CleanPath(text)
	segments := strings.Split(cleaned, "/")
	// Matching a name sets errors aside, so a malformed pattern is refused
	// here rather than quietly matching nothing.
	for _, segment := range segments {
		if _, err := path.Match(segment, ""); err != nil {
			return pattern{}, fmt.Errorf("%s is not a pattern find_files can use: %w", text, err)
		}
	}
	return pattern{segments: segments, byName: byName}, nil
}

func (p pattern) matches(name string) bool {
	if p.byName {
		return matchSegments(p.segments, []string{path.Base(name)})
	}
	return matchSegments(p.segments, strings.Split(name, "/"))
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
