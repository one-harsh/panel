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

type DiffContext struct {
	Lines         int
	WholeFunction bool
}

// Old and New are the lines the text shows on each side, unchanged ones
// included, so what a diff shows can count as read.
type Patch struct {
	Text string
	Old  []review.CodeRef
	New  []review.CodeRef
	// As the text shows them, at its context, in its order; a file that
	// changed without a changed line has one with no lines.
	Hunks []review.Hunk
}

type Commit struct {
	Revision review.Revision
	Author   string
	Date     string
	Subject  string
}

type BlamedLine struct {
	Number int
	Text   string
	Commit Commit
	// Where the line was in that commit, which a move or a rename makes
	// another place than Number.
	OriginalPath string
	OriginalLine int
}

type ShownCommit struct {
	Commit  Commit
	Message string
	Parents []review.Revision
	// Against the commit's first parent, or against nothing for a root.
	Patch Patch
}

type Reader interface {
	Resolve(ctx context.Context, ref string) (review.Revision, error)
	MergeBase(ctx context.Context, head, target review.Revision) (review.Revision, error)
	Hunks(ctx context.Context, from, to review.Revision) ([]review.Hunk, error)
	Diff(ctx context.Context, from, to review.Revision, paths []string, around DiffContext) (Patch, error)
	File(ctx context.Context, at review.Revision, path string) ([]byte, error)
	Search(ctx context.Context, at review.Revision, pattern string) ([]Match, error)
	List(ctx context.Context, at review.Revision, dir string) ([]string, error)
	Files(ctx context.Context, at review.Revision) ([]string, error)
	// By path. Equal at two revisions only when the file's contents and mode are.
	Fingerprints(ctx context.Context, at review.Revision) (map[string]string, error)
	History(ctx context.Context, at review.Revision, path string, limit int) ([]Commit, error)
	Blame(ctx context.Context, at review.Revision, path string, start, end int) ([]BlamedLine, error)
	// The lines of path at to that git follows back to from unchanged, with
	// its rename and move detection; ErrNotFound when path is not at to.
	Trace(ctx context.Context, from, to review.Revision, path string) ([]BlamedLine, error)
	IsAncestor(ctx context.Context, ancestor, of review.Revision) (bool, error)
	Show(ctx context.Context, commit review.Revision, paths []string, around DiffContext) (ShownCommit, error)
	// Oldest first and without merges, so a branch's messages read as the
	// story of its change rather than of how it was kept up to date.
	Messages(ctx context.Context, from, to review.Revision) ([]string, error)
	// Read from the attributes files at that revision, never the working tree,
	// so a review sees only what was committed.
	Attribute(ctx context.Context, at review.Revision, name string, paths []string) (map[string]string, error)
}
