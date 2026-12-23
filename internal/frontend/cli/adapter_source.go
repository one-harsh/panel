package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

var publishRetry = herald.Retry{Attempts: 3, Backoff: time.Second}

type adapterSource struct {
	client     *client.Client
	reader     repository.Reader
	repository string
	change     string
	// The target's tip, where Panel's own checkout is where the change comes
	// from; empty where a host names the target, which is then read as a branch.
	base    review.Revision
	trailer string
	logger  *logging.Logger
}

// On a surface, the host names the change, and the checkout holds what is
// reviewed: the head and merge base it names, and its target, where the
// repository's rules are read.
func (s *adapterSource) Read(ctx context.Context) (convener.Request, Publisher, error) {
	initialized, err := s.client.Initialize(ctx, surfacev1.InitializeParams{
		Versions: []surfacev1.Version{surfacev1.Version1}, Repository: s.repository, Change: s.change,
	})
	if err != nil {
		return convener.Request{}, nil, err
	}
	read, err := s.client.ReadChange(ctx)
	if err != nil {
		return convener.Request{}, nil, err
	}
	for _, held := range []struct {
		name     string
		revision surfacev1.Revision
	}{{"head", read.Change.Head}, {"merge base", read.Change.MergeBase}} {
		if _, err := s.reader.Resolve(ctx, string(held.revision)); errors.Is(err, repository.ErrUnknownRef) {
			return convener.Request{}, nil, fmt.Errorf("the change's %s, %s, is not in this checkout; fetch it before reviewing", held.name, held.revision)
		} else if err != nil {
			return convener.Request{}, nil, err
		}
	}
	base := s.base
	if base == "" {
		if base, err = s.targetTip(ctx, read.Change.Target); err != nil {
			return convener.Request{}, nil, err
		}
	}
	if len(read.Discussion) > 0 || len(read.Checks) > 0 {
		// TODO: people's comments and the checks on the head join a review's
		// material with the reads that use them.
		s.logger.WithContext(ctx).Info("the surface's discussion and checks are not yet read into a review")
	}
	var issues []review.Issue
	for _, issue := range read.Issues {
		issues = append(issues, review.Issue{Reference: issue.Reference, Title: issue.Title, Body: issue.Body})
	}
	relay := herald.NewRelay(s.client, initialized.Capabilities, s.trailer, publishRetry, s.logger)
	return convener.Request{
		Change: review.Change{
			Repository:  read.Change.Repository,
			Standing:    review.Standing{Head: review.Revision(read.Change.Head), MergeBase: review.Revision(read.Change.MergeBase), Target: read.Change.Target},
			Description: read.Description,
			Issues:      issues,
		},
		BaseRevision: base,
	}, relay, nil
}

// TODO: a checkout made for one change may hold its target only as a remote's
// branch; until a front end says where to find the target's tip, it is read
// under the name the host gives it.
func (s *adapterSource) targetTip(ctx context.Context, target string) (review.Revision, error) {
	// A change cannot rewrite the rules it is reviewed under: git reads a bare
	// name as a tag before a branch, and pushing a tag takes less than merging.
	base, err := s.reader.Resolve(ctx, "refs/heads/"+target)
	if errors.Is(err, repository.ErrUnknownRef) {
		return "", fmt.Errorf("there is no branch %q in this checkout to read the repository's rules at; fetch the change's target as a local branch of that name before reviewing", target)
	}
	return base, err
}

func (s *adapterSource) Close(ctx context.Context) error { return s.client.Close(ctx) }
