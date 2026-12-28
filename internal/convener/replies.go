package convener

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// The Scout answers replies on the risks it raised that still stand, once it
// has judged which do. Before the Specialists, so what it spends comes out of
// what they share.
func (c *Convener) answerReplies(ctx context.Context, r *reviewing) error {
	var replied []opening.RepliedRisk
	shown := map[review.RiskID]int{}
	for _, risk := range slices.Concat(r.carriedRisks, r.planned.Risks) {
		replies := r.riskReplies[risk.ID]
		if risk.ID == "" || len(replies) == 0 {
			continue
		}
		each := opening.RepliedRisk{Risk: risk, Replies: replies}
		for _, ref := range risk.Citations {
			each.Lines = append(each.Lines, c.excerpt(ctx, r.trees, ref))
		}
		replied, shown[risk.ID] = append(replied, each), len(opening.ShownReplies(replies))
	}
	if r.risksReplied = len(replied); r.risksReplied == 0 {
		return nil
	}
	unanswered := func(reason string) {
		c.logger.WithContext(ctx).Warn("risks stay open: the replies on them were not answered", logging.Reason(reason), logging.Problems(len(replied)))
		r.shortfalls = append(r.shortfalls, review.Shortfall{Reason: "replies on risks were not answered, so the risks stay open: " + reason})
	}
	left := c.budget.TokenCap - synthesizerTokens - closingReserve(c.budget.TokenCap) - r.charged()
	if left <= 0 {
		unanswered("the budget left nothing for it")
		return nil
	}
	if until := r.until.examining; !until.IsZero() && !c.now().Before(until) {
		unanswered("the review ran out of time")
		return nil
	}
	prepared, err := opening.PrepareReplies(replied)
	if err != nil {
		return fmt.Errorf("convener: %w", err)
	}
	scout := kit.NewReplies(c.reader, r.request.Change, r.trees.Base, r.hunks, shown, c.logger)
	scout.Reads.Mark(prepared.Shown()...)
	started := c.now()
	result, err := c.runner.Run(logging.Bind(ctx, logging.Persona("scout"), logging.Model(c.model.Name)), persona.Assignment{
		Persona:       "scout",
		Model:         c.model.Name,
		Charter:       charter.Replies(),
		Opening:       prepared.Opening(),
		Task:          opening.RepliesTask,
		OutputCeiling: c.outputCeiling,
		Effort:        c.model.Effort,
		Budget:        persona.Budget{Tokens: min(scoutTokens, left), Until: r.until.examining, Awaited: r.until.planned},
	}, scout.Box)
	if err != nil {
		return fmt.Errorf("convener: %w", err)
	}
	r.used = append(r.used, spent{persona: "scout", result: result, took: c.now().Sub(started)})
	if !scout.Answers.Finished() {
		unanswered(cmp.Or(result.Shortfall, "the Scout left one without an answer"))
		return nil
	}
	c.withdraw(ctx, r, scout.Answers.Answered())
	return nil
}

func (c *Convener) withdraw(ctx context.Context, r *reviewing, answers map[review.RiskID]declare.RiskAnswer) {
	standing := func(risks []review.RiskFlag) []review.RiskFlag {
		var left []review.RiskFlag
		for _, risk := range risks {
			answer := answers[risk.ID]
			if answer.Result != review.RecheckWithdrawn {
				left = append(left, risk)
				continue
			}
			c.logger.WithContext(ctx).Info("earlier risk settled: the Scout withdrew it", logging.Reason(risk.Reason))
			r.closedRisks = append(r.closedRisks, review.ClosedRisk{Risk: risk, Cause: review.RiskWithdrawn,
				Reason: answer.Reason, Citations: answer.Citations, At: r.request.Change.Standing.Head})
		}
		return left
	}
	r.carriedRisks, r.planned.Risks = standing(r.carriedRisks), standing(r.planned.Risks)
}
