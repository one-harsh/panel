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

// TODO: the bound on trying a publication again is a first guess, the wait
// doubling from the backoff; measurement settles it.
var publishRetry = herald.Retry{Attempts: 3, Backoff: time.Second}

type adapterSource struct {
	client     *client.Client
	reader     repository.Reader
	repository string
	change     string
	trailer    string
	logger     *logging.Logger
}

// On a surface, the host names the change, and the checkout holds what is
// reviewed: the head and merge base it names, and its target, where the
// repository's rules are read.
func (s *adapterSource) Read(ctx context.Context) (convener.Request, Publisher, error) {
	_, err := s.client.Initialize(ctx, surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: s.repository, Change: s.change})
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
	// TODO: a checkout made for one change may hold its target only as a
	// remote's branch; until a front end says where to find the target's
	// tip, it is read under the name the host gives it.
	base, err := s.reader.Resolve(ctx, read.Change.Target)
	if errors.Is(err, repository.ErrUnknownRef) {
		return convener.Request{}, nil, fmt.Errorf("there is no %q in this checkout to read the repository's rules at; fetch the change's target before reviewing", read.Change.Target)
	}
	if err != nil {
		return convener.Request{}, nil, err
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
	// TODO: acting on the verdict is enabled per repository in the operator's
	// settings, which do not yet say how; until they do, every repository is
	// a guest, where the verdict is stated and not acted on.
	relay := herald.NewRelay(s.client, s.trailer, herald.OperatorActions{}, publishRetry, s.logger)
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

func (s *adapterSource) Close(ctx context.Context) error { return s.client.Close(ctx) }
