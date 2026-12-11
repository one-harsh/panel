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

// Its errors are worded for a persona. An empty file has no lines, not one
// empty line.
func ReadLines(ctx context.Context, reader repository.Reader, revision review.Revision, side review.Side, name string) ([]string, error) {
	content, err := reader.File(ctx, revision, CleanPath(name))
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return nil, fmt.Errorf("%s does not exist at %s", name, Where(side))
	case errors.Is(err, repository.ErrNotAFile):
		return nil, fmt.Errorf("%s is a directory; list it with list_directory", name)
	case err != nil:
		return nil, err
	}
	if bytes.IndexByte(content, 0) >= 0 {
		return nil, fmt.Errorf("%s is a binary file and is not shown", name)
	}
	if len(content) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n"), nil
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
