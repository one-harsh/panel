package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/one-harsh/panel/internal/review"
)

func TestCited_ACitationReachesOnlyTheChangedLinesOfItsSide(t *testing.T) {
	edited := review.Hunk{Path: "a.py", OldStart: 10, OldLines: 3, NewStart: 20, NewLines: 2}
	removed := review.Hunk{Path: "a.py", OldStart: 40, OldLines: 5, NewStart: 48}
	renamed := review.Hunk{Path: "new.py", OldPath: "old.py", OldStart: 1, OldLines: 1, NewStart: 1, NewLines: 1}
	binary := review.Hunk{Path: "logo.png"}
	hunks := []review.Hunk{edited, removed, renamed, binary}
	for name, tc := range map[string]struct {
		path       string
		start, end int
		at         review.Side
		want       []review.Hunk
	}{
		"its last line":                    {"a.py", 21, 30, "", []review.Hunk{edited}},
		"the line after it":                {"a.py", 22, 30, "", nil},
		"the line before it":               {"a.py", 1, 19, review.SideHead, nil},
		"both":                             {"a.py", 1, 60, "", []review.Hunk{edited, removed}},
		"the lines it replaced":            {"a.py", 12, 12, review.SideMergeBase, []review.Hunk{edited}},
		"the lines it removed":             {"a.py", 40, 44, review.SideMergeBase, []review.Hunk{removed}},
		"beside the lines it removed":      {"a.py", 49, 49, "", []review.Hunk{removed}},
		"further from the lines removed":   {"a.py", 50, 50, "", nil},
		"another file":                     {"b.py", 20, 21, "", nil},
		"a renamed file":                   {"new.py", 1, 1, "", []review.Hunk{renamed}},
		"a renamed file at the merge base": {"old.py", 1, 1, review.SideMergeBase, []review.Hunk{renamed}},
		"a file with no changed line":      {"logo.png", 7, 7, "", []review.Hunk{binary}},
		"the base revision":                {"a.py", 20, 21, review.SideBase, nil},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, Cited(review.CodeRef{Path: tc.path, StartLine: tc.start, EndLine: tc.end, At: tc.at}, hunks))
		})
	}
}
