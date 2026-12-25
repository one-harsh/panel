package convener

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/logging"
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
		byScout := slices.ContainsFunc(r.scoping.risks, func(risk review.RiskFlag) bool { return leavesOut(risk, path) })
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
	for _, risk := range r.scoping.risks {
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
	c.logger.WithContext(ctx).Info("no Scout is run: the change has not moved, so its last plan and risks stand",
		logging.PreviousHead(r.scoping.since), logging.Unchanged(len(plan.ExaminedEarlier)))
}

// Which open findings have something new to weigh, and what the review says of
// it. Replies carry no time, so one weighed before is weighed again.
func (r *reviewing) toWeigh(open []review.Finding) (weighed []review.Finding, told string) {
	edited := changedAround(r.request.Previous.Change, r.request.Change)
	for _, finding := range open {
		lensOn := slices.ContainsFunc(raisedBy(finding), func(lens review.Lens) bool { return slices.Contains(r.applied.Lenses, lens) })
		if lensOn && (edited != "" || len(r.replies[finding.ID]) > 0) {
			weighed = append(weighed, finding)
		}
	}
	said := []string{"The change has not moved since the last review, so none of it was examined afresh."}
	switch {
	case len(open) == 0:
		said = append(said, "No finding was open to re-check.")
	case edited != "":
		said = append(said, fmt.Sprintf("Its %s changed, so open findings were sent to a re-check: %d of %d.", edited, len(weighed), len(open)))
	case len(weighed) == 0:
		said = append(said, fmt.Sprintf("No open finding was re-checked (0 of %d): the description and linked issues are the same, and none has a reply for Panel to weigh.", len(open)))
	default:
		said = append(said, fmt.Sprintf("Open findings with a reply were sent to a re-check: %d of %d.", len(weighed), len(open)))
	}
	if slices.ContainsFunc(r.carried, func(f review.Finding) bool { return f.Closure != nil && len(r.replies[f.ID]) > 0 }) {
		said = append(said, "Replies on closed findings were not weighed.")
	}
	if unread := r.request.UnreadComments; unread > 0 {
		said = append(said, fmt.Sprintf("Comments on the change itself are not read: %d since the last review, counting any that asked for this one.", unread))
	} else {
		said = append(said, "Comments on the change itself are not read.")
	}
	return weighed, strings.Join(said, " ")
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
