package convener

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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

// With no finding standing, new or carried, there is nothing to merge or
// summarize, so the Synthesizer is not run; nor is it when an unmoved change
// has nothing to re-check. When it does not finish, or what it returns fails
// the check, the findings are kept as the Specialists recorded them: only
// the merging is in doubt, and the review is marked incomplete rather than
// approved on a merge Panel cannot vouch for.
func (c *Convener) compose(ctx context.Context, r *reviewing) error {
	findings := r.findings
	earlier, closed := stillOpen(r.carried), alreadyClosed(r.carried)
	r.findings = inOrder(r.carried, slices.Concat(earlier, findings))
	r.summary = r.told
	if len(findings) == 0 && len(earlier) == 0 || r.unmoved() && !r.rechecking {
		return nil
	}
	spare := max(0, c.budget.TokenCap-synthesizerTokens-r.charged())
	unmerged := func(reason string) {
		r.shortfalls = append(r.shortfalls, review.Shortfall{Reason: reason})
	}

	synthesized, err := opening.PrepareSynthesis(opening.Synthesis{Change: r.request.Change, Plan: r.planned.Plan, Mapped: len(r.surveyed.Mapped()) > 0, Findings: findings, Earlier: earlier, Closed: closed})
	if err != nil {
		return fmt.Errorf("convener: %w", err)
	}
	synthesize := func(task string, tokens int) (declare.Reviewed, persona.Result, error) {
		synthesizer := kit.NewSynthesizer(earlier, findings, closed, c.logger)
		started := c.now()
		result, err := c.runner.Run(logging.Bind(ctx, logging.Persona("synthesizer"), logging.Model(c.model.Name)), persona.Assignment{
			Persona:       "synthesizer",
			Model:         c.model.Name,
			Charter:       charter.Synthesizer(),
			Opening:       synthesized.Opening(),
			Task:          task,
			OutputCeiling: c.outputCeiling,
			Effort:        c.model.Effort,
			Budget:        persona.Budget{Tokens: tokens, Until: r.until.synthesis},
		}, synthesizer.Box)
		if err != nil {
			return declare.Reviewed{}, persona.Result{}, fmt.Errorf("convener: %w", err)
		}
		r.used = append(r.used, spent{persona: "synthesizer", result: result, took: c.now().Sub(started)})
		return synthesizer.Synthesis.Reviewed(), result, nil
	}
	budget := synthesizerTokens + min(synthesizerTokensPerFinding*(len(earlier)+len(findings)+len(closed)), spare)
	reviewed, result, err := synthesize(synthesized.Assignment(), budget)
	if err != nil {
		return err
	}
	if !reviewed.Finished {
		c.logger.WithContext(ctx).Warn("findings left unmerged: the Synthesizer did not finish")
		unmerged("the Synthesizer did not finish, so the findings are not merged: " + result.Shortfall)
		return nil
	}
	if err := intact(earlier, findings, closed, reviewed.Findings); err != nil {
		c.logger.WithContext(ctx).Error("merged findings do not match those recorded", logging.Error(err))
		unmerged("the merged findings did not match those recorded, so they are not merged")
		return nil
	}
	standing, joined, err := c.joinClosed(ctx, r, reviewed.Findings)
	if err != nil {
		return err
	}
	summary := reviewed.Summary
	if len(joined) > 0 {
		var again declare.Reviewed
		if left := budget - charged(result); left > 0 && !result.RanOut {
			// Only its summary is taken: the findings are checked and decided.
			if again, _, err = synthesize(synthesized.SummaryAgain(joined), left); err != nil {
				return err
			}
		}
		summary = again.Summary
		if !again.Finished {
			c.logger.WithContext(ctx).Warn("review left without a summary: the one written describes findings that stay closed")
			summary = "This review has no written summary: the one written described issues that stay closed."
		}
	}
	r.findings, r.summary = inOrder(r.carried, standing), strings.TrimSpace(r.told+" "+summary)
	return nil
}

// Checked apart from how merges are built, so a fault there cannot drop or
// soften a finding unseen: every finding recorded or carried open appears
// exactly once, as itself or as a merge's members with their own severity and
// wording, and no merge is less severe than a member. A finding keeps one
// identity across the reviews of its change, so a merge holding an earlier
// finding is led by it, and holds no other. The one change a finding may have is
// the closed finding whose issue a new one raises again.
func intact(earlier, recorded, closed, reviewed []review.Finding) error {
	byID := map[review.FindingID]review.Finding{}
	// Each finding as the origins it brings to a merge: itself, or, for an
	// earlier finding merged before, every member it already holds.
	owner := map[review.FindingID]review.FindingID{}
	expected := map[review.FindingID]review.Origin{}
	isEarlier := map[review.FindingID]bool{}
	for _, finding := range slices.Concat(earlier, recorded) {
		byID[finding.ID] = finding
		for _, origin := range originsOf(finding) {
			owner[origin.ID], expected[origin.ID] = finding.ID, origin
		}
	}
	for _, finding := range earlier {
		isEarlier[finding.ID] = true
	}
	seen, seenOrigin := map[review.FindingID]bool{}, map[review.FindingID]bool{}
	see := func(id review.FindingID) error {
		if _, known := byID[id]; !known {
			return fmt.Errorf("%s was never recorded", id)
		}
		if seen[id] {
			return fmt.Errorf("%s appears more than once", id)
		}
		seen[id] = true
		return nil
	}
	for _, finding := range reviewed {
		if before, known := byID[finding.ID]; known && finding.RecursOf != before.RecursOf {
			if isEarlier[finding.ID] || !slices.ContainsFunc(closed, func(f review.Finding) bool { return f.ID == finding.RecursOf }) {
				return fmt.Errorf("%s cannot raise %q again", finding.ID, finding.RecursOf)
			}
			before.RecursOf = finding.RecursOf
			byID[finding.ID] = before
		}
		if before, known := byID[finding.ID]; known && reflect.DeepEqual(finding, before) {
			if err := see(finding.ID); err != nil {
				return err
			}
			continue
		}
		if len(finding.MergedFrom) == 0 {
			if err := see(finding.ID); err != nil {
				return err
			}
			return fmt.Errorf("%s changed without being merged", finding.ID)
		}
		var members []review.FindingID
		brought := map[review.FindingID]int{}
		for _, origin := range finding.MergedFrom {
			member, known := owner[origin.ID]
			switch {
			case !known:
				return fmt.Errorf("%s was never recorded", origin.ID)
			case seenOrigin[origin.ID]:
				return fmt.Errorf("%s appears more than once", origin.ID)
			}
			seenOrigin[origin.ID] = true
			if brought[member] == 0 {
				if err := see(member); err != nil {
					return err
				}
				members = append(members, member)
			}
			brought[member]++
			if !sameOrigin(origin, expected[origin.ID]) {
				return fmt.Errorf("%s does not carry %s as it was recorded", finding.ID, origin.ID)
			}
			if origin.Severity == review.SeverityBlocking && finding.Severity != review.SeverityBlocking {
				return fmt.Errorf("%s is less severe than its member %s", finding.ID, origin.ID)
			}
		}
		for _, member := range members {
			if brought[member] != len(originsOf(byID[member])) {
				return fmt.Errorf("%s does not carry every member of %s", finding.ID, member)
			}
		}
		if !slices.Contains(members, finding.ID) {
			return fmt.Errorf("%s is not one of its own members", finding.ID)
		}
		var carried []review.FindingID
		for _, member := range members {
			if isEarlier[member] {
				carried = append(carried, member)
			}
		}
		switch {
		case len(carried) > 1:
			return fmt.Errorf("%s merges the earlier findings %v", finding.ID, carried)
		case len(carried) == 1 && carried[0] != finding.ID:
			return fmt.Errorf("%s is led by a new finding, not by the earlier %s it holds", finding.ID, carried[0])
		}
		if !sameIdentity(finding, byID[finding.ID]) {
			return fmt.Errorf("%s does not keep its lead's identity", finding.ID)
		}
	}
	for id := range byID {
		if !seen[id] {
			return errors.New(string(id) + " was dropped")
		}
	}
	return nil
}

func originsOf(finding review.Finding) []review.Origin {
	if len(finding.MergedFrom) > 0 {
		return finding.MergedFrom
	}
	return []review.Origin{{ID: finding.ID, Lens: finding.Lens, Severity: finding.Severity, Anchor: finding.Anchor, Substance: finding.Substance, RaisedAt: finding.RaisedAt, PlacedAt: finding.PlacedAt}}
}

func sameOrigin(a, b review.Origin) bool {
	return a.ID == b.ID && a.Lens == b.Lens && a.Severity == b.Severity && reflect.DeepEqual(a.Anchor, b.Anchor) && a.Substance == b.Substance && a.RaisedAt == b.RaisedAt && a.PlacedAt == b.PlacedAt
}

// Severity and evidence grow with a merge; nothing else of the lead changes.
func sameIdentity(merged, lead review.Finding) bool {
	return merged.Lens == lead.Lens && reflect.DeepEqual(merged.Anchor, lead.Anchor) && merged.Substance == lead.Substance &&
		merged.RecursOf == lead.RecursOf && merged.RemainsOf == lead.RemainsOf && merged.RaisedAt == lead.RaisedAt && merged.PlacedAt == lead.PlacedAt && reflect.DeepEqual(merged.Rechecks, lead.Rechecks) && reflect.DeepEqual(merged.Closure, lead.Closure) && reflect.DeepEqual(merged.Answer, lead.Answer)
}
