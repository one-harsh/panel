package convener

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
)

type Question struct {
	Change       review.Change
	BaseRevision review.Revision
	// Nil when there is none, or none that can be used.
	Previous *review.Artifact
	Asked    review.Reply
	// The questions Panel has answered on the change, oldest first.
	Before []review.Reply
	// Nil when it was asked in the main conversation.
	On *AskedOn
}

// A thread of Panel's holds its finding or its risk, and any other its anchor.
// Its replies are those before the question.
type AskedOn struct {
	Thread
	Anchor review.Anchor
}

// The Scout ended without an answer, for a reason people can be told.
type NotAnswered struct{ Reason string }

func (e *NotAnswered) Error() string { return "convener: the question was not answered: " + e.Reason }

// Answer has the Scout answer one question, under a budget of its own. It
// changes nothing a review recorded.
func (c *Convener) Answer(ctx context.Context, question Question) (review.MessageAnswer, error) {
	ctx = logging.Bind(ctx, append(logging.Review(question.Change), logging.Persona("scout"), logging.Model(c.model.Name))...)
	until := c.now().Add(c.budget.Question.TimeLimit)
	r, err := c.prepare(ctx, Request{Change: question.Change, BaseRevision: question.BaseRevision})
	if errors.Is(err, ErrNothingToReview) {
		return review.MessageAnswer{}, &NotAnswered{Reason: "the change is empty"}
	}
	if err != nil {
		return review.MessageAnswer{}, err
	}
	if r.surveyed.Unplanned() != "" {
		return review.MessageAnswer{}, &NotAnswered{Reason: "the change is too large"}
	}
	prepared := opening.PrepareAnswer(r.surveyed, opening.Asked{
		Question: question.Asked, Before: question.Before, Previous: question.Previous, Head: question.Change.Standing.Head,
		On: c.threadShown(ctx, question.On),
	})
	scout := kit.NewAnswering(c.reader, r.trees, question.Change, r.surveyed.Mapped(),
		reviewID(question.Change.Standing.Head, r.started), r.applied.Lenses, c.logger)
	scout.Reads.Mark(prepared.Shown()...)
	result, err := c.runner.Run(ctx, persona.Assignment{
		Persona:       "scout",
		Model:         c.model.Name,
		Charter:       charter.Answer(),
		Opening:       prepared.Opening(),
		Task:          opening.AnswerTask,
		OutputCeiling: c.outputCeiling,
		Effort:        c.model.Effort,
		Budget:        persona.Budget{Tokens: c.budget.Question.TokenCap, Until: until},
	}, scout.Box)
	if err != nil {
		return review.MessageAnswer{}, fmt.Errorf("convener: %w", err)
	}
	answer, given := scout.Answering.Answer()
	// The Runner calls it the review's time, and no review was asked for.
	if !given && result.Shortfall == persona.RanOutOfTime {
		return review.MessageAnswer{}, &NotAnswered{Reason: "it ran out of time"}
	}
	if !given {
		return review.MessageAnswer{}, &NotAnswered{Reason: result.Shortfall}
	}
	return answer, nil
}

func (c *Convener) threadShown(ctx context.Context, on *AskedOn) *opening.Thread {
	if on == nil {
		return nil
	}
	said, left := ofAuthorAndWriters(on.Replies)
	if left > 0 {
		c.logger.WithContext(ctx).Info("replies on the question's thread not read: their writers are neither the change's author nor able to write to the repository", logging.Problems(left))
	}
	shown := opening.Thread{Of: cmp.Or(string(on.Finding), string(on.Risk)), Anchor: on.Anchor, Said: said}
	switch on.ResolvedBy {
	case "":
	case ResolverPerson:
		shown.Resolved = "someone other than the change's author"
	case ResolverAuthor:
		shown.Resolved = "the change's author"
	default:
		shown.Resolved = "a program"
	}
	return &shown
}
