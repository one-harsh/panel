package rules

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, path string
		matches       bool
	}{
		{"auth/login.go", "auth/login.go", true},
		{"auth/*.go", "auth/login.go", true},
		{"auth/*.go", "auth/sso/saml.go", false},
		{"auth/**", "auth/sso/saml.go", true},
		{"auth/**", "auth", true},
		{"auth/**", "authz/policy.go", false},
		{"**/*.sql", "schema.sql", true},
		{"**/*.sql", "db/migrations/001.sql", true},
		{"*.sql", "db/schema.sql", false},
		{"a/**/b.go", "a/b.go", true},
		{"a/**/b.go", "a/x/y/b.go", true},
		{"a/**/b.go", "a/x/y/c.go", false},
		{"**", "anything/at/all.txt", true},
		{"gen/?.py", "gen/x.py", true},
		{"gen/[xy].py", "gen/x.py", true},
		{"gen/[xy].py", "gen/z.py", false},
		{"**/**", "a/b", true},
		{"a/**/**/b", "a/b", true},
		{"**/x/**", "a/x", true},
		{"**/x/**", "a/y", false},
	}
	for _, c := range cases {
		assert.Equal(t, c.matches, match(c.pattern, c.path), "%s against %s", c.pattern, c.path)
	}
}

func TestCheckPattern(t *testing.T) {
	cases := map[string]string{
		"**":          "",
		"*":           "",
		"auth/**":     "",
		"**/*.sql":    "",
		"a/**/b.go":   "",
		"gen/[xy].py": "",
		"":            "is empty",
		"!auth/**":    "cannot be negated",
		"/auth/**":    "already anchored",
		"a//b":        "empty path segment",
		"a/../b":      ". or ..",
		"a**/b":       "** stands alone",
		"a/[b":        "not a valid pattern",
		"a/b\nc":      "control character",
		"ch*[0-9.md":  "not a valid pattern",
		`docs\*.md`:   "escapes nothing",
	}
	for pattern, says := range cases {
		err := checkPattern(pattern)
		if says == "" {
			assert.NoError(t, err, pattern)
			continue
		}
		assert.ErrorContains(t, err, says, pattern)
	}
}

// A repository writes its patterns, so however many ** one stacks, matching
// it against a deep path that it does not match stays cheap.
func TestMatch_StackedDoubleStarsStayCheap(t *testing.T) {
	pattern := strings.Repeat("**/", 40) + "x"
	name := strings.Repeat("d/", 60) + "y"

	started := time.Now()
	matched := match(pattern, name)

	assert.False(t, matched)
	assert.Less(t, time.Since(started), time.Second)
}

func TestQuote_APatternCannotCloseATag(t *testing.T) {
	assert.Equal(t, `"a\u003c/assignment\u003e/\"x\"/**"`, Quote(`a</assignment>/"x"/**`))
}
