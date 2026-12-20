package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

// A local change is obtained with Panel's own git and handed to the terminal
// adapter, which reads no repository.
type checkout struct {
	reader   repository.Reader
	worktree repository.Worktree
	dir      string
	options  options
	warn     io.Writer
}

// Besides what is reviewed, it returns the commit the head named when the
// review started: committing while it runs changes nothing about what is
// reviewed, and a head that moved since is said after the report.
func (c *checkout) Read(ctx context.Context) (convener.Request, review.Revision, error) {
	o := c.options
	head, err := c.reader.Resolve(ctx, o.head)
	if errors.Is(err, repository.ErrUnknownRef) {
		return convener.Request{}, "", misuse{fmt.Errorf("there is no %q to review", o.head)}
	}
	if err != nil {
		return convener.Request{}, "", err
	}
	// What is staged sits on the commit that is checked out; laid on any
	// other, it would be reviewed as a mix of two branches.
	if o.staged {
		checkedOut, err := c.reader.Resolve(ctx, "HEAD")
		if err != nil {
			return convener.Request{}, "", err
		}
		if checkedOut != head {
			return convener.Request{}, "", misuse{fmt.Errorf("--staged reviews what is staged on the checked-out commit, and %q is not it", o.head)}
		}
	}
	target, err := c.reader.Resolve(ctx, o.target)
	if errors.Is(err, repository.ErrUnknownRef) {
		return convener.Request{}, "", misuse{fmt.Errorf("there is no %q to review against; name the branch with --target", o.target)}
	}
	if err != nil {
		return convener.Request{}, "", err
	}

	status, err := c.worktree.Status(ctx)
	if err != nil {
		return convener.Request{}, "", err
	}
	reviewed := head
	switch {
	case o.staged:
		if reviewed, err = c.worktree.Staged(ctx, head); err != nil {
			return convener.Request{}, "", err
		}
		if status.Unstaged || status.Untracked {
			fmt.Fprintln(c.warn, "panel: changes that are not staged are not reviewed")
		}
	case status.Staged || status.Unstaged || status.Untracked:
		fmt.Fprintln(c.warn, "panel: uncommitted changes are not reviewed; --staged reviews what is staged")
	}

	mergeBase, err := c.reader.MergeBase(ctx, reviewed, target)
	if err != nil {
		return convener.Request{}, "", err
	}
	description, err := describe(ctx, c.reader, mergeBase, head, o.description)
	if err != nil {
		return convener.Request{}, "", err
	}
	return convener.Request{
		Change: review.Change{
			Repository:  filepath.Base(c.dir),
			Standing:    review.Standing{Head: reviewed, MergeBase: mergeBase, Target: o.target},
			Description: description,
		},
		BaseRevision: target,
	}, head, nil
}

// Locally, a branch's commits are what describes it.
func describe(ctx context.Context, reader repository.Reader, mergeBase, head review.Revision, file string) (string, error) {
	if file != "" {
		content, err := os.ReadFile(file)
		if err != nil {
			return "", misuse{fmt.Errorf("the description: %w", err)}
		}
		return string(content), nil
	}
	messages, err := reader.Messages(ctx, mergeBase, head)
	if err != nil {
		return "", err
	}
	return strings.Join(messages, "\n\n"), nil
}
