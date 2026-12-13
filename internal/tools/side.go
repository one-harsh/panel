package tools

import (
	"fmt"

	"github.com/one-harsh/panel/internal/review"
)

// Every tool that reads one side takes it, so a persona can read the code a
// change replaced as well as the code it wrote, and the project's notes
// where they were read.
const AtProperty = `"at":{"type":"string","enum":["head","merge_base","base"],` +
	`"description":"Where to read: the change's head, the default; its merge base, from before the change; or base, ` +
	`the target's tip as the review started, where the project's notes were read."}`

// Trees are what a persona reads: the change's head and merge base, and the
// base revision, outside the change.
type Trees struct {
	review.Standing
	Base review.Revision
}

func (t Trees) Resolve(at review.Side) (review.Side, review.Revision, error) {
	switch at {
	case "", review.SideHead:
		return review.SideHead, t.Head, nil
	case review.SideMergeBase:
		return review.SideMergeBase, t.MergeBase, nil
	case review.SideBase:
		return review.SideBase, t.Base, nil
	}
	return "", "", fmt.Errorf("at must be head, merge_base or base, not %q", at)
}

func Where(side review.Side) string {
	switch side {
	case review.SideMergeBase:
		return "the merge base"
	case review.SideBase:
		return "the base revision"
	}
	return "the change's head"
}
