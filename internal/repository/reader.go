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

type Commit struct {
	Revision review.Revision
	Author   string
	Date     string
	Subject  string
}

type Reader interface {
	Resolve(ctx context.Context, ref string) (review.Revision, error)
	MergeBase(ctx context.Context, head, target review.Revision) (review.Revision, error)
	Hunks(ctx context.Context, from, to review.Revision) ([]review.Hunk, error)
	Diff(ctx context.Context, from, to review.Revision, paths []string) (string, error)
	File(ctx context.Context, at review.Revision, path string) ([]byte, error)
	Search(ctx context.Context, at review.Revision, pattern string) ([]Match, error)
	List(ctx context.Context, at review.Revision, dir string) ([]string, error)
	Files(ctx context.Context, at review.Revision) ([]string, error)
	History(ctx context.Context, at review.Revision, path string, limit int) ([]Commit, error)
}
