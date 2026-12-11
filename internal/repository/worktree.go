package repository

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/review"
)

var (
	ErrNothingStaged = errors.New("repository: nothing is staged")
	ErrUnmerged      = errors.New("repository: the index holds an unfinished merge")
)

type Status struct {
	Staged    bool
	Unstaged  bool
	Untracked bool
}

// What only a local checkout has: work that is not committed. Kept apart from
// Reader, which reads committed revisions and nothing else.
type Worktree interface {
	// Git reads a path it is given relative to where it runs, so everything
	// else runs from here, wherever in the checkout a review was started.
	Toplevel(ctx context.Context) (string, error)
	Status(ctx context.Context) (Status, error)
	// A commit of what is staged, on top of onto, made without touching the
	// branch, the index or the working tree. Nothing points at it.
	Staged(ctx context.Context, onto review.Revision) (review.Revision, error)
}

// A snapshot is the same commit for the same staged content, whoever makes it
// and whenever, and it is never signed: a signing prompt would stall a review.
var snapshotIdentity = []string{
	"GIT_AUTHOR_NAME=Panel", "GIT_AUTHOR_EMAIL=panel@localhost", "GIT_AUTHOR_DATE=1970-01-01T00:00:00Z",
	"GIT_COMMITTER_NAME=Panel", "GIT_COMMITTER_EMAIL=panel@localhost", "GIT_COMMITTER_DATE=1970-01-01T00:00:00Z",
}

func (g *Git) Toplevel(ctx context.Context) (string, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("the checkout's top level: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (g *Git) Status(ctx context.Context) (Status, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil {
		return Status{}, fmt.Errorf("status: %w", err)
	}
	var status Status
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 3 {
			continue
		}
		index, tree := entry[0], entry[1]
		switch {
		case index == '?' && tree == '?':
			status.Untracked = true
		default:
			status.Staged = status.Staged || index != ' '
			status.Unstaged = status.Unstaged || tree != ' '
		}
		// A rename or copy names its old path in the next entry.
		if index == 'R' || index == 'C' {
			i++
		}
	}
	return status, nil
}

func (g *Git) Staged(ctx context.Context, onto review.Revision) (review.Revision, error) {
	log := g.logger.WithContext(ctx)
	unmerged, err := g.run(ctx, log, "ls-files", "--unmerged", "-z")
	if err != nil {
		return "", fmt.Errorf("staged: %w", err)
	}
	if len(unmerged) > 0 {
		return "", ErrUnmerged
	}

	located, err := g.run(ctx, log, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", fmt.Errorf("staged: %w", err)
	}
	// Writing a tree may update the index's cache of trees, so it writes from
	// a copy: the index itself is never touched.
	copied, err := copyIndex(strings.TrimSpace(string(located)))
	if err != nil {
		return "", fmt.Errorf("staged: %w", err)
	}
	defer func() { _ = os.Remove(copied) }()

	tree, err := g.runner.RunWith(ctx, g.dir, []string{"GIT_INDEX_FILE=" + copied}, append(slices.Clone(everyCommand), "write-tree")...)
	if err != nil {
		return "", fmt.Errorf("staged: %w", err)
	}
	ontoTree, err := g.run(ctx, log, "rev-parse", "--verify", noMoreOptions, string(onto)+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("staged: %w", err)
	}
	if strings.TrimSpace(string(tree)) == strings.TrimSpace(string(ontoTree)) {
		return "", ErrNothingStaged
	}
	commit, err := g.runner.RunWith(ctx, g.dir, snapshotIdentity, append(slices.Clone(everyCommand),
		"commit-tree", "--no-gpg-sign", "-p", string(onto), "-m", "Staged changes", strings.TrimSpace(string(tree)))...)
	if err != nil {
		return "", fmt.Errorf("staged: %w", err)
	}
	return review.Revision(strings.TrimSpace(string(commit))), nil
}

func copyIndex(path string) (string, error) {
	source, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = source.Close() }()
	copied, err := os.CreateTemp("", "panel-index-*")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(copied, source); err != nil {
		_ = copied.Close()
		_ = os.Remove(copied.Name())
		return "", err
	}
	if err := copied.Close(); err != nil {
		_ = os.Remove(copied.Name())
		return "", err
	}
	return filepath.Clean(copied.Name()), nil
}
