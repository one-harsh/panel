// Package repo reads a git repository.
package repo

import "context"

type Revision string

type Reader interface {
	// Resolve names the commit a ref points at.
	Resolve(ctx context.Context, ref string) (Revision, error)
	// MergeBase is where head forked from target.
	MergeBase(ctx context.Context, head, target Revision) (Revision, error)
}
