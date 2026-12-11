// Package cli reviews a change from the command line.
package cli

import (
	"context"
	"fmt"

	"example.com/review/repo"
)

type Options struct {
	Head   string
	Target string
	// Staged reviews what is staged as well, as if it were committed.
	Staged bool
}

// Change is what is reviewed: Head against the point it forked from Target.
type Change struct {
	Head      repo.Revision
	MergeBase repo.Revision
}

func Prepare(ctx context.Context, reader repo.Reader, worktree repo.Worktree, o Options) (Change, error) {
	head, err := reader.Resolve(ctx, o.Head)
	if err != nil {
		return Change{}, fmt.Errorf("there is no %q to review: %w", o.Head, err)
	}
	target, err := reader.Resolve(ctx, o.Target)
	if err != nil {
		return Change{}, fmt.Errorf("there is no %q to review against: %w", o.Target, err)
	}
	reviewed := head
	if o.Staged {
		if reviewed, err = worktree.Staged(ctx, head); err != nil {
			return Change{}, err
		}
	}
	base, err := reader.MergeBase(ctx, reviewed, target)
	if err != nil {
		return Change{}, err
	}
	return Change{Head: reviewed, MergeBase: base}, nil
}
