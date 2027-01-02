package gitlab

import (
	"context"
	"slices"
	"strconv"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

// A comment without its author's role, which GitLab does not give with it.
type Comment struct {
	surfacev1.Comment
	Note int64
	// Every comment is in one, also where Thread names none.
	Discussion string
	By         Account
	// GitLab marks it internal, or does not say that it is not.
	Internal bool
}

// Every comment on the merge request, oldest first, without the notes GitLab
// adds itself, such as "changed the title".
func (c *Client) Comments(ctx context.Context, project string, iid int, head surfacev1.Revision) ([]Comment, error) {
	listed, err := c.discussions(ctx, project, iid)
	if err != nil {
		return nil, err
	}
	var comments []Comment
	for _, on := range listed {
		// GitLab gives a position only to a thread's first note, and its
		// replies are about the same lines.
		var at *position
		for _, each := range on.Notes {
			if each.Position != nil {
				at = each.Position
				break
			}
		}
		for _, each := range on.Notes {
			if each.System {
				continue
			}
			comment := Comment{Note: each.ID, Discussion: on.ID, By: each.Author, Internal: each.Internal == nil || *each.Internal, Comment: surfacev1.Comment{
				ID: strconv.FormatInt(each.ID, 10), Author: each.Author.Username, Body: each.Body, At: each.CreatedAt}}
			// GitLab turns any comment into a thread once someone replies to it.
			// One about no file is still said on the change itself, so its thread
			// is not named.
			if at != nil {
				comment.Thread, comment.Anchor = &on.ID, at.anchor(head)
			}
			comments = append(comments, comment)
		}
	}
	slices.SortStableFunc(comments, func(a, b Comment) int { return a.At.Compare(b.At) })
	return comments, nil
}

// An anchor's lines are on the head, so a comment on removed lines, or one left
// behind by a push, sits on its file.
func (p position) anchor(head surfacev1.Revision) *surfacev1.Anchor {
	if p.NewLine == 0 || p.Head != head {
		return &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &p.NewPath}
	}
	start := p.NewLine
	if p.Range != nil && p.Range.Start.New > 0 && p.Range.Start.New < start {
		start = p.Range.Start.New
	}
	return &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &p.NewPath, StartLine: &start, EndLine: &p.NewLine}
}
