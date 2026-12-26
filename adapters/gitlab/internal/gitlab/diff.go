package gitlab

import (
	"context"
	"crypto/sha1"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Diff struct {
	Head surfacev1.Revision
	// By path on the head, or before the change for a deleted file.
	Files map[string]File
}

type File struct {
	Path string
	// The lines of the head that each block shows. GitLab shows none of a file
	// that is binary, deleted or too large.
	Blocks []lines.Range
	on     position
	shown  map[int]line
}

// https://docs.gitlab.com/api/draft_notes/#create-a-draft-note
type position struct {
	Base    string             `json:"base_sha"`
	Start   string             `json:"start_sha"`
	Head    surfacev1.Revision `json:"head_sha"`
	OldPath string             `json:"old_path"`
	NewPath string             `json:"new_path"`
	Type    string             `json:"position_type"`
	OldLine int                `json:"old_line,omitempty"`
	NewLine int                `json:"new_line,omitempty"`
	Range   *lineRange         `json:"line_range,omitempty"`
}

type lineRange struct {
	Start line `json:"start"`
	End   line `json:"end"`
}

// An added line has a type and no old number. An unchanged one has an old
// number and no type.
type line struct {
	Code string `json:"line_code"`
	Type string `json:"type,omitempty"`
	Old  int    `json:"old_line,omitempty"`
	New  int    `json:"new_line"`
}

// The diff is read from a version, because a position is made of that version's
// three commits. GitLab makes one a moment after each push, latest first.
// https://docs.gitlab.com/api/merge_requests/#retrieve-merge-request-diff-versions
func (c *Client) Diff(ctx context.Context, project string, iid int) (Diff, error) {
	path := mergeRequestOf(project, iid) + "/versions"
	var versions []struct {
		ID int64 `json:"id"`
	}
	if err := c.get(ctx, path, nil, &versions); err != nil {
		return Diff{}, err
	}
	if len(versions) == 0 {
		return Diff{}, &surfacev1.CouldNotRead{Retryable: true, Message: fmt.Sprintf("GET %s: GitLab has no diff of merge request %d yet", path, iid)}
	}
	var latest struct {
		Base  string             `json:"base_commit_sha"`
		Start string             `json:"start_commit_sha"`
		Head  surfacev1.Revision `json:"head_commit_sha"`
		Diffs []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
			Diff    string `json:"diff"`
		} `json:"diffs"`
	}
	if err := c.get(ctx, fmt.Sprintf("%s/%d", path, versions[0].ID), nil, &latest); err != nil {
		return Diff{}, err
	}
	diff := Diff{Head: latest.Head, Files: map[string]File{}}
	for _, file := range latest.Diffs {
		blocks, shown := linesOf(file.NewPath, file.Diff)
		diff.Files[file.NewPath] = File{Path: file.NewPath, Blocks: blocks, shown: shown,
			on: position{Base: latest.Base, Start: latest.Start, Head: latest.Head, OldPath: file.OldPath, NewPath: file.NewPath, Type: "file"}}
	}
	return diff, nil
}

var blockHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// The lines of the head that a patch shows. A comment on an unchanged line
// needs its number before the change too, so the whole patch is counted through.
func linesOf(path, patch string) ([]lines.Range, map[int]line) {
	name := fmt.Sprintf("%x", sha1.Sum([]byte(path)))
	var blocks []lines.Range
	shown := map[int]line{}
	inBlock, starts, before, after := false, false, 0, 0
	for _, text := range strings.Split(strings.TrimSuffix(patch, "\n"), "\n") {
		if header := blockHeader.FindStringSubmatch(text); header != nil {
			before, _ = strconv.Atoi(header[1])
			after, _ = strconv.Atoi(header[2])
			inBlock, starts = true, true
			continue
		}
		switch {
		case !inBlock, strings.HasPrefix(text, `\`):
			continue
		case strings.HasPrefix(text, "-"):
			before++
			continue
		}
		at := line{Code: fmt.Sprintf("%s_%d_%d", name, before, after), New: after}
		if strings.HasPrefix(text, "+") {
			at.Type = "new"
		} else {
			at.Old = before
			before++
		}
		shown[after] = at
		if starts {
			blocks, starts = append(blocks, lines.Range{Start: after}), false
		}
		blocks[len(blocks)-1].End = after
		after++
	}
	return blocks, shown
}
