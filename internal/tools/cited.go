package tools

import (
	"cmp"

	"github.com/one-harsh/panel/internal/review"
)

// Cited returns the hunks whose changed lines a citation reaches. A side a hunk
// has no lines on is reached by citing either line beside it, and a file
// changed without a changed line, such as a binary, by citing any line of it.
func Cited(ref review.CodeRef, hunks []review.Hunk) []review.Hunk {
	var cited []review.Hunk
	for _, hunk := range hunks {
		path, start, lines := hunk.Path, hunk.NewStart, hunk.NewLines
		switch ref.At {
		case "", review.SideHead:
		case review.SideMergeBase:
			path, start, lines = cmp.Or(hunk.OldPath, hunk.Path), hunk.OldStart, hunk.OldLines
		default:
			continue
		}
		last := start + lines - 1
		if lines == 0 {
			last = start + 1
		}
		lineless := hunk.OldStart == 0 && hunk.OldLines == 0 && hunk.NewStart == 0 && hunk.NewLines == 0
		if path == ref.Path && (lineless || ref.StartLine <= last && start <= ref.EndLine) {
			cited = append(cited, hunk)
		}
	}
	return cited
}
