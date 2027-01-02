package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/one-harsh/panel/internal/convener"
	"github.com/one-harsh/panel/internal/herald"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

type adapterSource struct {
	client     *client.Client
	reader     repository.Reader
	repository string
	change     string
	// The message that asked for the review, or empty.
	request string
	// The target's tip, where Panel's own checkout is where the change comes
	// from; empty where a host names the target, which is then read as a branch.
	base    review.Revision
	trailer string
	retry   herald.Retry
	logger  *logging.Logger
	// What begin learns.
	declared surfacev1.Capabilities
	relay    *herald.Relay
}

// On a surface, the host names the change, and the checkout holds what is
// reviewed: the head and merge base it names, and its target, where the
// repository's rules are read.
func (s *adapterSource) Read(ctx context.Context) (convener.Request, Publisher, error) {
	// A review that starts again reads the change again, from the same adapter.
	if s.relay == nil {
		if err := s.begin(ctx); err != nil {
			return convener.Request{}, nil, err
		}
		if s.request != "" {
			s.relay.Acknowledge(ctx, s.request)
		}
	}
	read, err := s.client.ReadChange(ctx)
	if err != nil {
		return convener.Request{}, nil, err
	}
	change, base, err := s.held(ctx, read)
	if err != nil {
		return convener.Request{}, nil, err
	}
	if len(read.Discussion) > 0 || len(read.Checks) > 0 {
		// TODO: people's comments on files and lines, and the checks on the
		// head, join a review's material with the reads that use them.
		s.logger.WithContext(ctx).Info("the surface's checks are not yet read into a review, nor its discussion beyond comments on the change itself")
	}
	previous, _, err := s.lastReview(ctx, change)
	if err != nil {
		return convener.Request{}, nil, err
	}
	var threads []convener.Thread
	if keeps := s.declared.PreviousReview; previous != nil && keeps != nil && *keeps {
		if threads, err = s.threads(ctx, answersIn(read)); err != nil {
			return convener.Request{}, nil, err
		}
	}
	reads := s.declared.Reads
	return convener.Request{
		Change: change, BaseRevision: base, Previous: previous, Threads: threads,
		Comments: commentsFor(previous, read), CommentsRead: reads != nil && reads.Discussion != nil && *reads.Discussion,
		Reported: s.reportedIn(ctx, read.Answers),
	}, s.relay, nil
}

func (s *adapterSource) begin(ctx context.Context) error {
	initialized, err := s.client.Initialize(ctx, surfacev1.InitializeParams{
		Versions: []surfacev1.Version{surfacev1.Version1}, Repository: s.repository, Change: s.change,
	})
	if err != nil {
		return err
	}
	s.declared = initialized.Capabilities
	s.relay = herald.NewRelay(s.client, s.declared, s.trailer, s.retry, s.logger)
	return nil
}

func (s *adapterSource) held(ctx context.Context, read surfacev1.ReadChangeResult) (review.Change, review.Revision, error) {
	for _, held := range []struct {
		name     string
		revision surfacev1.Revision
	}{{"head", read.Change.Head}, {"merge base", read.Change.MergeBase}} {
		if _, err := s.reader.Resolve(ctx, string(held.revision)); errors.Is(err, repository.ErrUnknownRef) {
			return review.Change{}, "", fmt.Errorf("the change's %s, %s, is not in this checkout; fetch it before reviewing", held.name, held.revision)
		} else if err != nil {
			return review.Change{}, "", err
		}
	}
	base := s.base
	var err error
	if base == "" {
		if base, err = s.targetTip(ctx, read.Change.Target); err != nil {
			return review.Change{}, "", err
		}
	}
	var issues []review.Issue
	for _, issue := range read.Issues {
		issues = append(issues, review.Issue{Reference: issue.Reference, Title: issue.Title, Body: issue.Body})
	}
	return review.Change{
		Repository:  read.Change.Repository,
		Standing:    review.Standing{Head: review.Revision(read.Change.Head), MergeBase: review.Revision(read.Change.MergeBase), Target: read.Change.Target},
		Description: read.Description,
		Issues:      issues,
	}, base, nil
}

func (s *adapterSource) reportedIn(ctx context.Context, answers []surfacev1.GivenAnswer) []review.Finding {
	var reported []review.Finding
	for _, given := range answers {
		if given.Record == nil {
			continue
		}
		problems, err := herald.OpenReported(*given.Record)
		if err != nil {
			s.logger.WithContext(ctx).Warn("problems reported in an answer left out: they cannot be read", logging.Error(err))
			continue
		}
		reported = append(reported, problems...)
	}
	return reported
}

// A question may have been asked before any review that could weigh it, so one
// Panel answered counts whenever it was asked.
func commentsFor(previous *review.Artifact, read surfacev1.ReadChangeResult) []convener.Reply {
	if previous == nil {
		return nil
	}
	answers := answersIn(read)
	var comments []convener.Reply
	for _, comment := range read.Discussion {
		answer := answers[comment.ID]
		if comment.Thread == nil && comment.Anchor == nil && (answer != "" || comment.At.After(previous.StartedAt)) {
			comments = append(comments, convener.Reply{By: comment.Author, Role: convener.ReplyRole(comment.Role), Body: comment.Body, Answer: answer})
		}
	}
	return comments
}

// By the id of the comment each answers.
func answersIn(read surfacev1.ReadChangeResult) map[string]string {
	answers := map[string]string{}
	for _, given := range read.Answers {
		answers[given.To] = given.Text
	}
	return answers
}

func (s *adapterSource) threads(ctx context.Context, answers map[string]string) ([]convener.Thread, error) {
	read, err := s.client.ReadPrevious(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading Panel's threads back from the surface: %w", err)
	}
	var threads []convener.Thread
	for _, each := range read.Threads {
		threads = append(threads, threadFrom(each, answers))
	}
	return threads, nil
}

func threadFrom(read surfacev1.Thread, answers map[string]string) convener.Thread {
	thread := convener.Thread{Answered: read.Answered}
	if read.Finding != nil {
		thread.Finding = review.FindingID(*read.Finding)
	}
	if read.Risk != nil {
		thread.Risk = review.RiskID(*read.Risk)
	}
	if read.ResolvedBy != nil {
		thread.ResolvedBy = convener.Resolver(*read.ResolvedBy)
	}
	if read.Resolver != nil {
		thread.Name = *read.Resolver
	}
	for _, reply := range read.Replies {
		thread.Replies = append(thread.Replies, convener.Reply{By: reply.By, Role: convener.ReplyRole(reply.Role), Body: reply.Body, Answer: answers[reply.ID]})
	}
	return thread
}

// A failed read returns an error, because continuing would silently drop the
// open findings. An unusable record returns nil, as when there is none.
// none is true only where the surface says so, never where its record cannot be
// used.
func (s *adapterSource) lastReview(ctx context.Context, change review.Change) (last *review.Artifact, none bool, err error) {
	if s.declared.Record == nil || !*s.declared.Record {
		return nil, false, nil
	}
	log := s.logger.WithContext(ctx)
	kept, err := s.relay.LastRecord(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("the surface's record of the last review could not be read: %w", err)
	}
	if kept == nil {
		log.Info("the surface holds no record of an earlier review of the change")
		return nil, true, nil
	}
	previous, err := herald.OpenRecord(*kept)
	if err == nil {
		err = convener.Carriable(previous, change)
	}
	if err != nil {
		log.Warn("the surface's record of the last review cannot be used, so it is left out", logging.Error(err))
		return nil, false, nil
	}
	return &previous, false, nil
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
