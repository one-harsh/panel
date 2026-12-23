package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

// Every diff a persona is shown, in its opening or from its diff tool,
// carries this much unchanged code around each change, so a change looks the
// same wherever it is met, and the blocks the Scout numbers are the blocks a
// lens sees.
const ContextLines = 3

// Absent says why there are no lines to read at a path, whatever is tried:
// unlike a failure to read them, it is an answer.
type Absent string

func (a Absent) Error() string { return string(a) }

// Its errors are worded for a persona. An empty file has no lines, not one
// empty line.
func ReadLines(ctx context.Context, reader repository.Reader, revision review.Revision, side review.Side, name string) ([]string, error) {
	content, err := reader.File(ctx, revision, CleanPath(name))
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return nil, Absent(fmt.Sprintf("%s does not exist at %s", name, Where(side)))
	case errors.Is(err, repository.ErrNotAFile):
		return nil, Absent(name + " is a directory; list it with list_directory")
	case err != nil:
		return nil, err
	}
	if bytes.IndexByte(content, 0) >= 0 {
		return nil, Absent(name + " is a binary file and is not shown")
	}
	if len(content) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n"), nil
}

// Numbered the same everywhere, so code looks the same wherever a persona
// meets it.
func Numbered(first int, lines []string) string {
	var b strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&b, "%6d\t%s\n", first+i, line)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// Every tool that reads lines answers a range the same way.
func LineRange(name string, total, start, end, most int) (int, int, error) {
	start = max(start, 1)
	if start > total {
		return 0, 0, fmt.Errorf("%s has %d lines, so there is no line %d", name, total, start)
	}
	if end == 0 || end > total {
		end = total
	}
	if end < start {
		return 0, 0, fmt.Errorf("end_line %d comes before start_line %d", end, start)
	}
	return start, min(end, start+most-1), nil
}
