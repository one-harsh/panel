package rules

import (
	"testing"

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
		{"gen/[xy].py", "gen/z.py", false},
	}
	for _, c := range cases {
		assert.Equal(t, c.matches, match(c.pattern, c.path), "%s against %s", c.pattern, c.path)
	}
}

func TestCheckPattern(t *testing.T) {
	cases := map[string]string{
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
