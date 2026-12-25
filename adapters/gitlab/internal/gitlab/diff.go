package gitlab

import (
	"context"
	"fmt"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Diff struct {
	Head surfacev1.Revision
	// By path on the head, or before the change for a deleted file.
	Files map[string]File
}

type File struct {
	Path string
	on   position
}

// https://docs.gitlab.com/api/draft_notes/#create-a-draft-note
type position struct {
	Base    string             `json:"base_sha"`
	Start   string             `json:"start_sha"`
	Head    surfacev1.Revision `json:"head_sha"`
	OldPath string             `json:"old_path"`
	NewPath string             `json:"new_path"`
	Type    string             `json:"position_type"`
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
		} `json:"diffs"`
	}
	if err := c.get(ctx, fmt.Sprintf("%s/%d", path, versions[0].ID), nil, &latest); err != nil {
		return Diff{}, err
	}
	diff := Diff{Head: latest.Head, Files: map[string]File{}}
	for _, file := range latest.Diffs {
		diff.Files[file.NewPath] = File{Path: file.NewPath,
			on: position{Base: latest.Base, Start: latest.Start, Head: latest.Head, OldPath: file.OldPath, NewPath: file.NewPath, Type: "file"}}
	}
	return diff, nil
}
