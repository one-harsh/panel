package convener

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/persona/kit"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// The Scout answers what people said of the risks it raised that still stand,
// once it has judged which do. A comment made before a risk was raised says
// nothing of it. Before the Specialists, so what it spends comes out of
// what they share.
func (c *Convener) answerReplies(ctx context.Context, r *reviewing) error {
	var replied []opening.RepliedRisk
	shown, comments := map[review.RiskID]int{}, len(opening.ShownReplies(r.comments))
	for _, risk := range slices.Concat(r.carriedRisks, r.planned.Risks) {
		replies := r.riskReplies[risk.ID]
		raisedEarlier := slices.ContainsFunc(r.earlierRisks, func(earlier review.RiskFlag) bool { return earlier.ID == risk.ID })
		if risk.ID == "" || len(replies) == 0 && (comments == 0 || !raisedEarlier) {
			continue
		}
		each := opening.RepliedRisk{Risk: risk, Replies: replies}
		for _, ref := range risk.Citations {
			each.Lines = append(each.Lines, c.excerpt(ctx, r.trees, ref))
		}
		replied, shown[risk.ID] = append(replied, each), comments+len(opening.ShownReplies(replies))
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
	prepared, err := opening.PrepareReplies(replied, r.comments)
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
	c.settle(ctx, r, scout.Answers.Answered())
	return nil
}

func (c *Convener) settle(ctx context.Context, r *reviewing, answers map[review.RiskID]declare.RiskAnswer) {
	standing := func(risks []review.RiskFlag) []review.RiskFlag {
		var left []review.RiskFlag
		for _, risk := range risks {
			answer := answers[risk.ID]
			if answer.Result != review.RecheckWithdrawn {
				if answer.Result == review.RecheckHolds {
					risk.Answer = c.answerTo(ctx, r, risk, answer.Reason)
				}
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

// Each answer is published once, so one that has been posted is not given
// again, however many reviews find that the risk still holds.
func (c *Convener) answerTo(ctx context.Context, r *reviewing, risk review.RiskFlag, reason string) *review.Answer {
	if len(r.riskReplies[risk.ID]) == 0 {
		c.logger.WithContext(ctx).Info("risk still holds: no comment on the change settles it, and its thread has no reply to answer", logging.Reason(reason))
		return nil
	}
	last := nameOfLast(r.riskReplies[risk.ID])
	if hasAnswer(r.request.Threads, last, func(thread Thread) bool { return thread.Risk == risk.ID }) {
		c.logger.WithContext(ctx).Info("risk still holds: nobody has replied since Panel's answer, so its thread is not answered again", logging.Reason(reason))
		return nil
	}
	c.logger.WithContext(ctx).Info("risk still holds: the reply on it is answered", logging.Reason(reason))
	return &review.Answer{To: last, Reason: reason}
}

func hasAnswer(threads []Thread, name string, about func(Thread) bool) bool {
	// A finding or a risk keeps its first thread, as when it is published.
	at := slices.IndexFunc(threads, about)
	return at >= 0 && slices.Contains(threads[at].Answered, name)
}

func toAnswer(replies map[review.FindingID][]review.Reply, threads []Thread) map[review.FindingID]string {
	waiting := map[review.FindingID]string{}
	for finding, said := range replies {
		if len(said) == 0 {
			continue
		}
		last := nameOfLast(said)
		if !hasAnswer(threads, last, func(thread Thread) bool { return thread.Finding == finding }) {
			waiting[finding] = last
		}
	}
	return waiting
}

// Lenses can disagree, and only those that find it still holds say why it
// stays open. With none, as when a re-check fell short, the reply waits for
// the next review.
func answerFrom(answers []review.Recheck, to string) *review.Answer {
	var reasons []string
	for _, answer := range answers {
		if answer.Result == review.RecheckHolds && answer.Reason != "" {
			reasons = append(reasons, answer.Reason)
		}
	}
	if to == "" || len(reasons) == 0 {
		return nil
	}
	return &review.Answer{To: to, Reason: strings.Join(reasons, " ")}
}

// The host's id for a reply stays out of the artifact, so a reply is named by
// what it says, and by how many before it say the same.
func nameOfLast(replies []review.Reply) string {
	last, same := replies[len(replies)-1], 0
	for _, reply := range replies {
		if reply.By == last.By && reply.Body == last.Body {
			same++
		}
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%s", same, last.By, last.Body))
	return fmt.Sprintf("%x", sum[:8])
}
