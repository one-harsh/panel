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

// TODO: the terminal adapter moves onto the surface protocol, found as
// panel-terminal beside Panel's own executable; until then it is laid out
// in-process.
type checkout struct {
	reader   repository.Reader
	worktree repository.Worktree
	dir      string
	options  options
	herald   Publisher
	out      io.Writer
	warn     io.Writer
}

func (c *checkout) Read(ctx context.Context) (convener.Request, Publisher, error) {
	o := c.options
	head, err := c.reader.Resolve(ctx, o.head)
	if errors.Is(err, repository.ErrUnknownRef) {
		return convener.Request{}, nil, misuse{fmt.Errorf("there is no %q to review", o.head)}
	}
	if err != nil {
		return convener.Request{}, nil, err
	}
	// What is staged sits on the commit that is checked out; laid on any
	// other, it would be reviewed as a mix of two branches.
	if o.staged {
		checkedOut, err := c.reader.Resolve(ctx, "HEAD")
		if err != nil {
			return convener.Request{}, nil, err
		}
		if checkedOut != head {
			return convener.Request{}, nil, misuse{fmt.Errorf("--staged reviews what is staged on the checked-out commit, and %q is not it", o.head)}
		}
	}
	target, err := c.reader.Resolve(ctx, o.target)
	if errors.Is(err, repository.ErrUnknownRef) {
		return convener.Request{}, nil, misuse{fmt.Errorf("there is no %q to review against; name the branch with --target", o.target)}
	}
	if err != nil {
		return convener.Request{}, nil, err
	}

	status, err := c.worktree.Status(ctx)
	if err != nil {
		return convener.Request{}, nil, err
	}
	reviewed := head
	switch {
	case o.staged:
		if reviewed, err = c.worktree.Staged(ctx, head); err != nil {
			return convener.Request{}, nil, err
		}
		if status.Unstaged || status.Untracked {
			fmt.Fprintln(c.warn, "panel: changes that are not staged are not reviewed")
		}
	case status.Staged || status.Unstaged || status.Untracked:
		fmt.Fprintln(c.warn, "panel: uncommitted changes are not reviewed; --staged reviews what is staged")
	}

	mergeBase, err := c.reader.MergeBase(ctx, reviewed, target)
	if err != nil {
		return convener.Request{}, nil, err
	}
	description, err := describe(ctx, c.reader, mergeBase, head, o.description)
	if err != nil {
		return convener.Request{}, nil, err
	}
	return convener.Request{
		Change: review.Change{
			Repository:  filepath.Base(c.dir),
			Standing:    review.Standing{Head: reviewed, MergeBase: mergeBase, Target: o.target},
			Description: description,
		},
		BaseRevision: target,
	}, &terminalPublisher{herald: c.herald, reader: c.reader, ref: o.head, reviewed: head, out: c.out}, nil
}

func (c *checkout) Close(context.Context) error { return nil }

type terminalPublisher struct {
	herald Publisher
	reader repository.Reader
	ref    string
	// A review from the command line is of the commit its head names when it
	// starts: committing while it runs changes nothing about what is reviewed.
	reviewed review.Revision
	out      io.Writer
}

func (p *terminalPublisher) Publish(ctx context.Context, artifact review.Artifact) error {
	if err := p.herald.Publish(ctx, artifact); err != nil {
		return err
	}
	// A review of a commit since left behind is still a correct review of
	// that commit; it says which one, rather than being thrown away. On a
	// surface, the Herald asks the host instead.
	if now, err := p.reader.Resolve(ctx, p.ref); err == nil && now != p.reviewed {
		fmt.Fprintf(p.out, "\n%s has moved to %s since; this review is of %s.\n", p.ref, short(now), short(p.reviewed))
	}
	return nil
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
