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
}

// Change is what is reviewed: Head against the point it forked from Target.
type Change struct {
	Head      repo.Revision
	MergeBase repo.Revision
}

func Prepare(ctx context.Context, reader repo.Reader, o Options) (Change, error) {
	head, err := reader.Resolve(ctx, o.Head)
	if err != nil {
		return Change{}, fmt.Errorf("there is no %q to review: %w", o.Head, err)
	}
	target, err := reader.Resolve(ctx, o.Target)
	if err != nil {
		return Change{}, fmt.Errorf("there is no %q to review against: %w", o.Target, err)
	}
	base, err := reader.MergeBase(ctx, head, target)
	if err != nil {
		return Change{}, err
	}
	return Change{Head: head, MergeBase: base}, nil
}
