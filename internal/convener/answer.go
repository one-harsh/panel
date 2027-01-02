package convener

import (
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
