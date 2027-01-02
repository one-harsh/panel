package convener

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// Nothing is examined anew: only the last complete review of this same head
// scopes a review to it. A file no longer excluded was never examined, so it is
// examined as a file that moved is.
func (r *reviewing) unmoved() bool {
	return r.scoping.since != "" && r.scoping.since == r.request.Change.Standing.Head && !r.exclusionLifted()
}

// A lens turned on since has examined nothing of the change yet.
func (c *Convener) widenForNewLens(ctx context.Context, r *reviewing) {
	lens, on := r.turnedOn()
	if !on {
		return
	}
	r.scoping = scoping{reason: fmt.Sprintf("the %s lens was turned on since the earlier review", strings.ReplaceAll(string(lens), "_", " "))}
	c.logger.WithContext(ctx).Info("the whole change is examined", logging.Scope(review.ScopeWhole), logging.Reason(r.scoping.reason))
}

func (r *reviewing) turnedOn() (review.Lens, bool) {
	applied := r.request.Previous.Lenses
	if len(applied) == 0 {
		// Older artifacts list lenses only by partition.
		for _, partition := range r.scoping.earlier.Partitions {
			applied = append(applied, partition.Lenses...)
			for _, skip := range partition.Skips {
				applied = append(applied, skip.Lens)
			}
		}
	}
	at := slices.IndexFunc(r.applied.Lenses, func(lens review.Lens) bool { return !slices.Contains(applied, lens) })
	if len(applied) == 0 || at < 0 {
		return "", false
	}
	return r.applied.Lenses[at], true
}

func (r *reviewing) exclusionLifted() bool {
	return slices.ContainsFunc(r.scoping.earlier.Excluded, func(e review.Exclusion) bool {
		path := e.Hunk.Path
		byScout := slices.ContainsFunc(r.earlierRisks, func(risk review.RiskFlag) bool { return leavesOut(risk, path) })
		inChange := slices.ContainsFunc(r.hunks, func(hunk review.Hunk) bool { return hunk.Path == path })
		excluded := slices.ContainsFunc(r.found.Excluded, func(now review.Exclusion) bool { return now.Hunk.Path == path })
		return !byScout && inChange && !excluded
	})
}

// The flag names its file only in its reason.
func leavesOut(risk review.RiskFlag, path string) bool {
	return risk.Category == leftOutAsGenerated && strings.HasPrefix(risk.Reason, leftOutReason(path))
}

func (c *Convener) keepPlan(ctx context.Context, r *reviewing) {
	earlier := r.scoping.earlier
	plan := review.Plan{Intent: earlier.Intent, Product: earlier.Product, Scope: review.ScopeDelta, ScopeReason: r.scoping.reason,
		Since: r.scoping.since, Excluded: slices.Clone(r.found.Excluded)}
	for _, hunk := range r.hunks {
		at := slices.IndexFunc(earlier.Excluded, func(e review.Exclusion) bool { return e.Hunk == hunk })
		switch {
		case slices.ContainsFunc(r.found.Excluded, func(e review.Exclusion) bool { return e.Hunk == hunk }):
		case at >= 0:
			plan.Excluded = append(plan.Excluded, earlier.Excluded[at])
		default:
			plan.ExaminedEarlier = append(plan.ExaminedEarlier, hunk)
		}
	}
	for _, risk := range r.earlierRisks {
		// The Scout's choice to leave a file out still stands, unless a rule
		// now excludes the file.
		leftOut := risk.Category == leftOutAsGenerated && !slices.ContainsFunc(r.found.Excluded, func(e review.Exclusion) bool {
			return leavesOut(risk, e.Hunk.Path)
		})
		if risk.Source == review.RiskFromScout || leftOut {
			r.carriedRisks = append(r.carriedRisks, risk)
		}
	}
	r.planned = declare.Planned{Plan: plan, Finished: true}
	c.logger.WithContext(ctx).Info("the change is not planned again: it has not moved, so its last plan and risks stand",
		logging.PreviousHead(r.scoping.since), logging.Unchanged(len(plan.ExaminedEarlier)))
}

// Which open findings have something new to weigh, and what the review says of
// it. Replies carry no time, so one weighed before is weighed again.
func (r *reviewing) toWeigh(open []review.Finding) (weighed []review.Finding, told string) {
	var news []string
	if edited := changedAround(r.request.Previous.Change, r.request.Change); edited != "" {
		news = append(news, "its "+edited+" changed")
	}
	asked := func(comment review.Reply) bool { return comment.Answer != "" }
	if slices.ContainsFunc(r.comments, func(comment review.Reply) bool { return !asked(comment) }) {
		news = append(news, "it has new comments")
	}
	questions := slices.ContainsFunc(r.comments, asked)
	for _, finding := range open {
		lensOn := slices.ContainsFunc(raisedBy(finding), func(lens review.Lens) bool { return slices.Contains(r.applied.Lenses, lens) })
		if lensOn && (len(news) > 0 || questions || len(r.replies[finding.ID]) > 0) {
			weighed = append(weighed, finding)
		}
	}
	said := []string{"The change has not moved since the last review, so none of it was examined afresh."}
	switch {
	case len(open) == 0:
		said = append(said, "No finding was open to re-check.")
	case len(news) > 0:
		said = append(said, fmt.Sprintf("Since then %s, so open findings were sent to a re-check: %d of %d.", strings.Join(news, " and "), len(weighed), len(open)))
	case questions:
		said = append(said, fmt.Sprintf("Panel answered questions on the change, so open findings were sent to a re-check: %d of %d.", len(weighed), len(open)))
	case len(weighed) == 0:
		same := "the description and linked issues are the same"
		if r.request.CommentsRead {
			same += ", there is no new comment to weigh"
		}
		said = append(said, fmt.Sprintf("No open finding was re-checked (0 of %d): %s, and none has a reply for Panel to weigh.", len(open), same))
	default:
		said = append(said, fmt.Sprintf("Open findings with a reply were sent to a re-check: %d of %d.", len(weighed), len(open)))
	}
	if r.risksReplied > 0 {
		said = append(said, fmt.Sprintf("Risks put to the Scout again, for a reply or a comment: %d.", r.risksReplied))
	}
	if slices.ContainsFunc(r.carried, func(f review.Finding) bool { return f.Closure != nil && len(r.replies[f.ID]) > 0 }) {
		said = append(said, "Replies on closed findings were not weighed.")
	}
	return weighed, strings.Join(append(said, r.commentsTold(len(weighed)+r.risksReplied+len(r.reported) > 0)...), " ")
}

func (r *reviewing) commentsTold(weighing bool) []string {
	if !r.request.CommentsRead {
		return []string{"Comments on the change itself are not read."}
	}
	var said []string
	if all := len(r.comments); all > 0 {
		shown := 0
		if weighing {
			shown = len(opening.ShownReplies(r.comments))
		}
		said = append(said, fmt.Sprintf("Comments on the change weighed: %d of %d.", shown, all))
		if weighing && shown < all {
			said = append(said, "The others were older or too long.")
		}
	}
	if r.commentsLeft > 0 {
		said = append(said, fmt.Sprintf("New comments left out, their writers being neither the change's author nor able to write to the repository: %d.", r.commentsLeft))
	}
	return said
}

func changedAround(earlier, now review.Change) string {
	described := earlier.Description != now.Description
	// A host may list the same issues in another order.
	issues := len(earlier.Issues) != len(now.Issues) ||
		slices.ContainsFunc(now.Issues, func(issue review.Issue) bool { return !slices.Contains(earlier.Issues, issue) })
	switch {
	case described && issues:
		return "description and linked issues"
	case described:
		return "description"
	case issues:
		return "linked issues"
	}
	return ""
}
