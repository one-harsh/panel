package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

type Publisher interface {
	Publish(ctx context.Context, artifact review.Artifact) error
}

type options struct {
	head        string
	target      string
	staged      bool
	description string
	artifact    string
	report      string
}

// A review from the command line is of the commit its head names when it
// starts: committing while it runs changes nothing about what is reviewed.
type prepared struct {
	request convener.Request
	head    review.Revision
}

// What the person running the command can put right by running it
// differently, as opposed to a review that could not be done.
type misuse struct{ err error }

func (m misuse) Error() string { return m.err.Error() }
func (m misuse) Unwrap() error { return m.err }

func prepare(ctx context.Context, reader repository.Reader, worktree repository.Worktree, dir string, o options, warn io.Writer) (prepared, error) {
	head, err := reader.Resolve(ctx, o.head)
	if errors.Is(err, repository.ErrUnknownRef) {
		return prepared{}, misuse{fmt.Errorf("there is no %q to review", o.head)}
	}
	if err != nil {
		return prepared{}, err
	}
	// What is staged sits on the commit that is checked out; laid on any
	// other, it would be reviewed as a mix of two branches.
	if o.staged {
		checkedOut, err := reader.Resolve(ctx, "HEAD")
		if err != nil {
			return prepared{}, err
		}
		if checkedOut != head {
			return prepared{}, misuse{fmt.Errorf("--staged reviews what is staged on the checked-out commit, and %q is not it", o.head)}
		}
	}
	target, err := reader.Resolve(ctx, o.target)
	if errors.Is(err, repository.ErrUnknownRef) {
		return prepared{}, misuse{fmt.Errorf("there is no %q to review against; name the branch with --target", o.target)}
	}
	if err != nil {
		return prepared{}, err
	}

	status, err := worktree.Status(ctx)
	if err != nil {
		return prepared{}, err
	}
	reviewed := head
	switch {
	case o.staged:
		if reviewed, err = worktree.Staged(ctx, head); err != nil {
			return prepared{}, err
		}
		if status.Unstaged || status.Untracked {
			fmt.Fprintln(warn, "panel: changes that are not staged are not reviewed")
		}
	case status.Staged || status.Unstaged || status.Untracked:
		fmt.Fprintln(warn, "panel: uncommitted changes are not reviewed; --staged reviews what is staged")
	}

	mergeBase, err := reader.MergeBase(ctx, reviewed, target)
	if err != nil {
		return prepared{}, err
	}
	description, err := describe(ctx, reader, mergeBase, head, o.description)
	if err != nil {
		return prepared{}, err
	}
	return prepared{
		request: convener.Request{
			Change: review.Change{
				Repository:  filepath.Base(dir),
				Standing:    review.Standing{Head: reviewed, MergeBase: mergeBase, Target: o.target},
				Description: description,
			},
			BaseRevision: target,
		},
		head: head,
	}, nil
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

// The artifact is written before anything is published, so a file that
// cannot be written leaves nothing behind that reads as a finished review.
// It quotes the change and what was found in it, so like the transcript it is
// created readable by its owner alone.
func finish(ctx context.Context, reader repository.Reader, publishers []Publisher, artifact review.Artifact, p prepared, o options, transcript string, out io.Writer) error {
	if o.artifact != "" {
		encoded, err := json.MarshalIndent(artifact, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(o.artifact, append(encoded, '\n'), 0o600); err != nil {
			return fmt.Errorf("the artifact: %w", err)
		}
	}
	for _, publisher := range publishers {
		if err := publisher.Publish(ctx, artifact); err != nil {
			return err
		}
	}
	// A review of a commit since left behind is still a correct review of
	// that commit; it says which one, rather than being thrown away.
	if now, err := reader.Resolve(ctx, o.head); err == nil && now != p.head {
		fmt.Fprintf(out, "\n%s has moved to %s since; this review is of %s.\n", o.head, short(now), short(p.head))
	}
	if transcript != "" {
		fmt.Fprintf(out, "\nTranscript: %s\n", transcript)
	}
	return nil
}

func short(revision review.Revision) string {
	if len(revision) > 12 {
		return string(revision[:12])
	}
	return string(revision)
}

func transcriptName(started time.Time, head review.Revision) string {
	return started.UTC().Format("20060102T150405Z") + "-" + short(head) + ".jsonl"
}

// Written only once there is a review to write, so a review that could not be
// done leaves no report behind; like the artifact, it is created readable by
// its owner alone.
type reportFile struct{ path string }

func (r reportFile) Write(document []byte) (int, error) {
	if err := os.WriteFile(r.path, document, 0o600); err != nil {
		return 0, fmt.Errorf("the report: %w", err)
	}
	return len(document), nil
}
