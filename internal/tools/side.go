package tools

import (
	"fmt"

	"github.com/one-harsh/panel/internal/review"
)

// Every tool that reads one side takes it, so a persona can read the code a
// change replaced as well as the code it wrote.
const AtProperty = `"at":{"type":"string","enum":["head","merge_base"],` +
	`"description":"The side of the change to read: its head, the default, or its merge base, from before the change."}`

func ResolveSide(standing review.Standing, at review.Side) (review.Side, review.Revision, error) {
	switch at {
	case "", review.SideHead:
		return review.SideHead, standing.Head, nil
	case review.SideMergeBase:
		return review.SideMergeBase, standing.MergeBase, nil
	}
	return "", "", fmt.Errorf("at must be head or merge_base, not %q", at)
}

func Where(side review.Side) string {
	if side == review.SideMergeBase {
		return "the merge base"
	}
	return "the change's head"
}
