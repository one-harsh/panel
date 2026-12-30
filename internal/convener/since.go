package convener

import (
	"context"

	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
)

// sinceEarlier lists the files that differ since the last complete review of
// the change. The personas are told them, so that they can tell a problem that
// is new from one the earlier review missed. Files of the change are listed
// apart from files the target changed, because after a rebase either can be
// the cause.
//
// It returns nil when there is nothing to compare with: there is no earlier
// review, that review fell short, or it kept no fingerprints for its head. If
// the repository no longer holds the old merge base, the target's files are
// marked unknown, never listed as none.
func (c *Convener) sinceEarlier(ctx context.Context, r *reviewing) (*opening.Since, error) {
	previous := r.request.Previous
	if previous == nil || !complete(*previous) {
		return nil, nil
	}
	before, now := previous.Change.Standing, r.request.Change.Standing
	changed, recorded := r.changedByFingerprint(before.Head)
	if !recorded {
		return nil, nil
	}
	since := &opening.Since{}
	for _, path := range distinctPaths(r.hunks) {
		if changed[path] {
			since.InChange = append(since.InChange, path)
		}
	}
	if before.MergeBase == now.MergeBase {
		return since, nil
	}
	fromTarget, held, err := c.movedBetween(ctx, before.MergeBase, now.MergeBase)
	if err != nil {
		return nil, err
	}
	since.FromTarget, since.TargetUnknown = distinctPaths(fromTarget), !held
	return since, nil
}

func distinctPaths(hunks []review.Hunk) []string {
	seen := map[string]bool{}
	var paths []string
	for _, path := range changedPaths(hunks) {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	return paths
}
