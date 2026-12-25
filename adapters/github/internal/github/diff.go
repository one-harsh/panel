package github

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/one-harsh/panel/adapters/internal/lines"
)

type Lines = lines.Range

var blockHeader = regexp.MustCompile(`(?m)^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// The lines of the head that each file's blocks show, which are those the API
// takes a comment on. A file GitHub sends no patch for, such as one too large
// or binary, has none.
func (c *Client) Diff(ctx context.Context, number int) (map[string][]Lines, error) {
	var files []struct {
		Path  string `json:"filename"`
		Patch string `json:"patch"`
	}
	if err := c.pages(ctx, fmt.Sprintf("%s/pulls/%d/files", c.repository(), number), collect(&files)); err != nil {
		return nil, err
	}
	diff := map[string][]Lines{}
	for _, file := range files {
		for _, header := range blockHeader.FindAllStringSubmatch(file.Patch, -1) {
			start, _ := strconv.Atoi(header[1])
			count := 1
			if header[2] != "" {
				count, _ = strconv.Atoi(header[2])
			}
			// A block that leaves nothing on the head shows no line of it.
			if count > 0 {
				diff[file.Path] = append(diff[file.Path], Lines{Start: start, End: start + count - 1})
			}
		}
	}
	return diff, nil
}
