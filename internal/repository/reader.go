package repository

import (
	"context"

	"github.com/one-harsh/panel/internal/review"
)

type Match struct {
	Path string
	Line int
	Text string
}

// Reader reads at named revisions and never the working directory: what a
// persona reads is what the change contains, and a path cannot leave the
// repository.
type Reader interface {
	Resolve(ctx context.Context, ref string) (review.Revision, error)
	MergeBase(ctx context.Context, head, target review.Revision) (review.Revision, error)
	Hunks(ctx context.Context, from, to review.Revision) ([]review.Hunk, error)
	Diff(ctx context.Context, from, to review.Revision, paths []string) (string, error)
	File(ctx context.Context, at review.Revision, path string) ([]byte, error)
	Search(ctx context.Context, at review.Revision, pattern string) ([]Match, error)
	List(ctx context.Context, at review.Revision, dir string) ([]string, error)
}
