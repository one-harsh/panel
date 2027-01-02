package herald

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type Adapter interface {
	Acknowledge(ctx context.Context, params surfacev1.AcknowledgeParams) error
	ReadRecord(ctx context.Context) (surfacev1.ReadRecordResult, error)
	StillStands(ctx context.Context, params surfacev1.StillStandsParams) (surfacev1.StillStandsResult, error)
	Publish(ctx context.Context, params surfacev1.PublishParams) (surfacev1.PublishResult, error)
	Answer(ctx context.Context, params surfacev1.AnswerParams) error
}

type Retry struct {
	Attempts int
	Backoff  time.Duration
}

var ErrOutdated = errors.New("herald: the change has moved since it was reviewed, so nothing was published")

var ErrSuperseded = errors.New("herald: another review of the change was published while this one ran, so nothing was published")

type Relay struct {
	adapter      Adapter
	acknowledges bool
	records      bool
	// The record of the review that the one running follows, or nil.
	last    *string
	trailer string
	retries Retry
	logger  *logging.Logger
}

func NewRelay(adapter Adapter, declared surfacev1.Capabilities, trailer string, retry Retry, logger *logging.Logger) *Relay {
	records := declared.Record != nil && *declared.Record
	acknowledges := declared.Acknowledge != nil && *declared.Acknowledge
	return &Relay{adapter: adapter, acknowledges: acknowledges, records: records, trailer: trailer, retries: retry, logger: logger}
}

// A mark that fails never stops what was asked for.
func (r *Relay) Acknowledge(ctx context.Context, request string) {
	log := r.logger.WithContext(ctx)
	if !r.acknowledges {
		log.Info("the surface cannot mark the request")
		return
	}
	if err := r.adapter.Acknowledge(ctx, surfacev1.AcknowledgeParams{Request: request}); err != nil {
		log.Warn("the request was not marked; the work goes on", logging.Error(err))
		return
	}
	log.Info("the request was marked")
}

// The surface's record of the last review, or nil where it holds none.
func (r *Relay) LastRecord(ctx context.Context) (*string, error) {
	kept, err := r.adapter.ReadRecord(ctx)
	r.last = kept.Record
	return kept.Record, err
}

// Unlike a review, an answer is published even if the change has moved: it says
// where it was read, and no later run replaces it. The adapter posts one answer
// to a message, however often it is asked.
func (r *Relay) Answer(ctx context.Context, message string, change surfacev1.Change, answer review.MessageAnswer) error {
	published := surfacev1.MessageAnswer{Text: &answer.Text, Citations: refsOf(answer.Citations), Next: optional(nextAfter(answer))}
	if len(answer.Reported) > 0 {
		record, err := reportedOf(answer.Reported)
		if err != nil {
			return fmt.Errorf("herald: sealing the problems an answer reports: %w", err)
		}
		published.Record = &record
	}
	return r.answer(ctx, surfacev1.AnswerParams{Message: message, Change: change, Answer: published})
}

func nextAfter(answer review.MessageAnswer) surfacev1.AnswerNext {
	switch {
	case answer.ReviewFollows:
		return surfacev1.AnswerNextReviewStarting
	case answer.Unreviewed:
		return surfacev1.AnswerNextFirstReviewPending
	case answer.MayChangeVerdict, len(answer.Reported) > 0:
		return surfacev1.AnswerNextAskForReview
	}
	return ""
}

func (r *Relay) CouldNotAnswer(ctx context.Context, message string, change surfacev1.Change, reason string) error {
	return r.answer(ctx, surfacev1.AnswerParams{Message: message, Change: change, Answer: surfacev1.MessageAnswer{Failed: &reason}})
}

func (r *Relay) answer(ctx context.Context, params surfacev1.AnswerParams) error {
	log := r.logger.WithContext(ctx)
	err := r.retry(ctx, log, func(int) error { return r.adapter.Answer(ctx, params) })
	if err != nil {
		return fmt.Errorf("herald: %w", err)
	}
	log.Info("answer published")
	return nil
}

// A review publishes once, and only while its change still stands as
// reviewed, so the adapter is asked just before each attempt. A retry carries
// the same key, so the adapter finishes or discards what an earlier attempt
// staged rather than publishing twice.
func (r *Relay) Publish(ctx context.Context, artifact review.Artifact) error {
	log := r.logger.WithContext(ctx)
	change := changeOf(artifact.Change)
	params := surfacev1.PublishParams{
		Key:     keyOf(artifact),
		Change:  change,
		Review:  publicationOf(artifact, r.trailer),
		Actions: actionsFor(artifact.Verdict.Outcome, artifact.EnabledActions),
	}
	if r.records {
		record, err := recordOf(artifact)
		if err != nil {
			return fmt.Errorf("herald: sealing the surface's record: %w", err)
		}
		params.Record = &record
		log.Info("artifact sealed for the surface to keep", logging.Bytes(len(record)))
	}
	var visible *surfacev1.CouldNotPublish
	err := r.retry(ctx, log, func(attempt int) error {
		if err := r.stands(ctx, log, change); err != nil {
			return err
		}
		if err := r.stillLast(ctx, log, params.Record); err != nil {
			return err
		}
		_, err := r.adapter.Publish(ctx, params)
		if err == nil {
			log.Info("review published", logging.Outcome(artifact.Verdict.Outcome), logging.Attempt(attempt))
		}
		var failed *surfacev1.CouldNotPublish
		if errors.As(err, &failed) && failed.Published {
			visible = failed
		}
		return err
	})
	// The review is already visible, so report the error from after publishing,
	// even if the retries stopped for another reason.
	if err != nil && visible != nil {
		log.Warn("review published, but what follows it was not finished", logging.Error(err))
		return fmt.Errorf("herald: %w", visible)
	}
	if err == nil || errors.Is(err, ErrOutdated) || errors.Is(err, ErrSuperseded) {
		return err
	}
	return fmt.Errorf("herald: %w", err)
}

// A failed read is never an answer: an error here publishes nothing and
// fails the review rather than reporting it outdated.
func (r *Relay) stands(ctx context.Context, log *logging.BoundLogger, change surfacev1.Change) error {
	standing, err := r.adapter.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	if err != nil {
		return fmt.Errorf("whether the change still stands could not be read: %w", err)
	}
	if standing.Stands && standing.Now != nil && *standing.Now == change {
		return nil
	}
	log.Warn("review outdated: the change moved, so nothing is published for it now")
	return ErrOutdated
}

// Two reviews of one change can run at once, and the later to publish would
// repeat the other's findings. A retry may find the record of its own review.
func (r *Relay) stillLast(ctx context.Context, log *logging.BoundLogger, own *string) error {
	if !r.records {
		return nil
	}
	kept, err := r.adapter.ReadRecord(ctx)
	if err != nil {
		return fmt.Errorf("whether another review was published meanwhile could not be read: %w", err)
	}
	same := func(record *string) bool { return record != nil && *record == *kept.Record }
	if kept.Record == nil || same(r.last) || same(own) {
		return nil
	}
	log.Warn("review superseded: another was published while it ran, so nothing is published for it")
	return ErrSuperseded
}

func (r *Relay) retry(ctx context.Context, log *logging.BoundLogger, try func(attempt int) error) error {
	for attempt := 1; ; attempt++ {
		err := try(attempt)
		if err == nil || !surfacev1.Retryable(err) || attempt >= r.retries.Attempts {
			return err
		}
		log.Warn("publication not finished; trying again", logging.Attempt(attempt), logging.Error(err))
		timer := time.NewTimer(r.retries.Backoff << (attempt - 1))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

// The key is the same for every attempt at one review, and for that review
// published again from its artifact later.
func keyOf(artifact review.Artifact) string {
	sum := sha256.New()
	for _, part := range []string{artifact.Change.Repository, string(artifact.Change.Standing.Head), string(artifact.Change.Standing.MergeBase),
		artifact.Change.Standing.Target, artifact.StartedAt.UTC().Format(time.RFC3339Nano)} {
		sum.Write([]byte(part))
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))
}
