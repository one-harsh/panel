package herald

import (
	"cmp"
	"strings"

	"github.com/one-harsh/panel/internal/gate"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func changeOf(change review.Change) surfacev1.Change {
	return surfacev1.Change{
		Repository: change.Repository,
		Head:       surfacev1.Revision(change.Standing.Head),
		Target:     change.Standing.Target,
		MergeBase:  surfacev1.Revision(change.Standing.MergeBase),
	}
}

// Rules decide the verdict and which actions are enabled, and the actions
// follow from both; withholding approval on needs a person or incomplete is
// what sends the change to a person.
func actionsFor(outcome review.Outcome, recorded *review.EnabledActions) surfacev1.Actions {
	var enabled review.EnabledActions
	if recorded != nil {
		enabled = *recorded
	}
	approvable := outcome == review.OutcomeApprovableClean || outcome == review.OutcomeApprovableWithAdvisories
	// With requesting changes off, Panel's own standing request is withdrawn
	// rather than left stranded.
	taken := surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesWithdraw, Check: surfacev1.ActionsCheckNone}
	if enabled.RequestChanges && outcome == review.OutcomeBlocked {
		taken.RequestChanges = surfacev1.ActionsRequestChangesSet
	}
	taken.Approve = enabled.Acting && approvable
	if enabled.Acting {
		switch {
		case outcome == review.OutcomeBlocked:
			taken.Check = surfacev1.ActionsCheckFailure
		case approvable:
			taken.Check = surfacev1.ActionsCheckSuccess
		}
	}
	return taken
}

func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

// The review in Panel's own terms, never rendered text: the adapter lays it
// out and escapes it for its host. Nothing is silently lost, so every finding,
// shortfall, exclusion and rule not applied crosses whole.
func publicationOf(artifact review.Artifact, trailer string) surfacev1.Publication {
	publication := surfacev1.Publication{
		Verdict:         surfacev1.Verdict{Outcome: surfacev1.Outcome(artifact.Verdict.Outcome), Holds: []surfacev1.Outcome{}},
		Summary:         artifact.Summary,
		Risks:           []surfacev1.Risk{},
		Shortfalls:      []surfacev1.Shortfall{},
		Findings:        []surfacev1.Finding{},
		Excluded:        []surfacev1.Exclusion{},
		RulesNotApplied: []surfacev1.RuleNotApplied{},
		Usage:           []surfacev1.PersonaUsage{},
		Currency:        optional(artifact.Currency),
		StartedAt:       optional(artifact.StartedAt),
		FinishedAt:      optional(artifact.FinishedAt),
		Trailer:         optional(trailer),
	}
	for _, holds := range artifact.Verdict.Holds {
		publication.Verdict.Holds = append(publication.Verdict.Holds, surfacev1.Outcome(holds))
	}
	for _, risk := range artifact.Risks {
		publication.Risks = append(publication.Risks, riskOf(risk))
	}
	for _, closed := range artifact.ClosedRisks {
		publication.ClosedRisks = append(publication.ClosedRisks, surfacev1.ClosedRisk{ID: string(closed.Risk.ID), Anchor: anchorOf(whereItIs(closed.Risk)),
			Risk: closed.Risk.Reason, Cause: surfacev1.ClosedRiskCause(closed.Cause), By: optional(closed.By), Reason: optional(closed.Reason), At: surfacev1.Revision(closed.At)})
	}
	for _, shortfall := range artifact.Coverage.Shortfalls {
		publication.Shortfalls = append(publication.Shortfalls, surfacev1.Shortfall{
			Reason: shortfall.Reason, Partition: string(shortfall.Partition), Lens: optional(string(shortfall.Lens)),
			Hunks: hunksOf(shortfall.Hunks), Claim: optional(shortfall.Claim),
		})
	}
	// Apart, since a closed finding among the open ones would read as open.
	for _, finding := range artifact.Findings {
		if finding.Closure == nil {
			publication.Findings = append(publication.Findings, findingOf(finding))
		} else {
			publication.Closed = append(publication.Closed, closedOf(finding))
		}
	}
	for _, exclusion := range artifact.Plan.Excluded {
		publication.Excluded = append(publication.Excluded, surfacev1.Exclusion{Hunk: hunkOf(exclusion.Hunk), Reason: exclusion.Reason, Unmarked: optional(exclusion.Unmarked)})
	}
	for _, rule := range artifact.RulesNotApplied {
		publication.RulesNotApplied = append(publication.RulesNotApplied, surfacev1.RuleNotApplied{File: rule.File, Rule: rule.Rule, Reason: rule.Reason})
	}
	for _, used := range artifact.Usage {
		usage := surfacev1.PersonaUsage{
			Persona: used.Persona, Lens: optional(string(used.Lens)), Partition: optional(string(used.Partition)),
			InputTokens: used.InputTokens, CachedTokens: used.CachedTokens, CacheWriteTokens: used.CacheWriteTokens,
			OutputTokens: used.OutputTokens, DurationMS: int(used.DurationMillis),
		}
		if used.EstimatedCost != nil {
			cost := *used.EstimatedCost
			usage.EstimatedCost = &cost
		}
		publication.Usage = append(publication.Usage, usage)
	}
	return publication
}

func riskOf(risk review.RiskFlag) surfacev1.Risk {
	out := surfacev1.Risk{Source: surfacev1.RiskSource(risk.Source), Category: optional(risk.Category), Reason: risk.Reason, Blocks: optional(gate.Blocks(risk)), Finding: optional(string(risk.Finding)), RecursOf: optional(string(risk.RecursOf))}
	if risk.ID != "" {
		anchor := anchorOf(whereItIs(risk))
		out.ID, out.Anchor = optional(string(risk.ID)), &anchor
	}
	if reason := reopenedRiskFor(risk); reason != "" {
		reopen := true
		out.Reopen, out.ReopenReason = &reopen, &reason
	}
	out.Answer = answerOf(risk.Answer)
	return out
}

func answerOf(answer *review.Answer) *surfacev1.Answer {
	if answer == nil {
		return nil
	}
	return &surfacev1.Answer{To: answer.To, Reason: answer.Reason}
}

func reopenedRiskFor(risk review.RiskFlag) string {
	switch risk.Reopen {
	case review.RiskReopenUnchanged:
		if risk.RaisedAt == "" {
			return "its lines are unchanged, so this still stands"
		}
		return "its lines are unchanged since " + string(risk.RaisedAt[:min(len(risk.RaisedAt), 7)]) + ", so this still stands"
	case review.RiskReopenRaisedAgain:
		return "raised again on the code as it now is"
	}
	return ""
}

// Lines the change removed have no place at the head but their file.
func whereItIs(risk review.RiskFlag) review.Anchor {
	for _, cited := range risk.Citations {
		if cited.At == "" {
			return review.Anchor{Kind: review.AnchorLines, Path: cited.Path, StartLine: cited.StartLine, EndLine: cited.EndLine}
		}
	}
	return review.Anchor{Kind: review.AnchorFile, Path: risk.Citations[0].Path}
}

func findingOf(finding review.Finding) surfacev1.Finding {
	out := surfacev1.Finding{
		ID: string(finding.ID), Lens: string(finding.Lens), Severity: surfacev1.FindingSeverity(finding.Severity),
		Anchor: anchorOf(finding.Anchor), Substance: substanceOf(finding.Substance), RecursOf: optional(string(finding.RecursOf)), RaisedAt: optional(surfacev1.Revision(finding.RaisedAt)),
		PlacedAt:  optional(surfacev1.Revision(finding.PlacedAt)),
		RemainsOf: optional(string(finding.RemainsOf)), Answer: answerOf(finding.Answer),
	}
	if finding.Reopen {
		out.Reopen, out.Reason = &finding.Reopen, optional(reopenedFor(finding))
	}
	if finding.MovedFrom != nil {
		movedFrom := anchorOf(*finding.MovedFrom)
		out.MovedFrom = &movedFrom
	}
	out.Citations = refsOf(finding.Citations)
	for _, quote := range finding.Quotes {
		out.Quotes = append(out.Quotes, surfacev1.Quote{Source: surfacev1.QuoteSource(quote.Source), Reference: optional(quote.Reference), Text: quote.Text})
	}
	for _, origin := range finding.MergedFrom {
		placedAt := cmp.Or(origin.PlacedAt, origin.RaisedAt)
		// The change as a whole names no lines, so it is at every head.
		if origin.Anchor.Kind == review.AnchorChange {
			placedAt = ""
		}
		out.MergedFrom = append(out.MergedFrom, surfacev1.Origin{
			ID: string(origin.ID), Lens: string(origin.Lens), Severity: surfacev1.OriginSeverity(origin.Severity),
			Anchor: anchorOf(origin.Anchor), Substance: substanceOf(origin.Substance), PlacedAt: optional(surfacev1.Revision(placedAt)),
		})
	}
	return out
}

func refsOf(citations []review.CodeRef) []surfacev1.CodeRef {
	var refs []surfacev1.CodeRef
	for _, citation := range citations {
		refs = append(refs, surfacev1.CodeRef{
			Path: citation.Path, StartLine: citation.StartLine, EndLine: citation.EndLine, At: optional(surfacev1.CodeRefAt(citation.At)),
		})
	}
	return refs
}

// Each lens keeps only its latest re-check, appended last, so the last that
// holds is at the head where the finding was last found holding.
func reopenedFor(finding review.Finding) string {
	var at review.Revision
	for _, recheck := range finding.Rechecks {
		if recheck.Result == review.RecheckHolds {
			at = recheck.At
		}
	}
	var reasons []string
	for _, recheck := range finding.Rechecks {
		if recheck.Result == review.RecheckHolds && recheck.At == at && recheck.Reason != "" {
			reasons = append(reasons, recheck.Reason)
		}
	}
	if len(reasons) == 0 {
		return finding.Substance.Problem
	}
	return strings.Join(reasons, " ")
}

func closedOf(finding review.Finding) surfacev1.ClosedFinding {
	closure := finding.Closure
	var reasons []string
	for _, recheck := range finding.Rechecks {
		if string(recheck.Result) == string(closure.Cause) && recheck.At == closure.At && recheck.Reason != "" {
			reasons = append(reasons, recheck.Reason)
		}
	}
	closed := surfacev1.ClosedFinding{
		ID: string(finding.ID), Anchor: anchorOf(finding.Anchor), Problem: finding.Substance.Problem,
		Cause: surfacev1.ClosedFindingCause(closure.Cause), At: optional(surfacev1.Revision(closure.At)), By: optional(closure.By),
		Reason: optional(strings.Join(reasons, " ")), FoundAgain: optional(surfacev1.Revision(closure.FoundAgain)),
	}
	if closure.Cause == review.ClosureAccepted {
		// Not concurring is an answer of its own, so false is sent too.
		closed.Concurs = &closure.Concurs
	}
	return closed
}

func anchorOf(anchor review.Anchor) surfacev1.Anchor {
	out := surfacev1.Anchor{Kind: surfacev1.AnchorKind(anchor.Kind), Path: optional(anchor.Path)}
	if anchor.Kind == review.AnchorLines {
		out.StartLine, out.EndLine = &anchor.StartLine, &anchor.EndLine
	}
	return out
}

func substanceOf(substance review.Substance) surfacev1.Substance {
	return surfacev1.Substance{Problem: substance.Problem, Impact: substance.Impact, Remedy: substance.Remedy, Proposal: optional(substance.Proposal)}
}

func hunksOf(hunks []review.Hunk) []surfacev1.Hunk {
	var out []surfacev1.Hunk
	for _, hunk := range hunks {
		out = append(out, hunkOf(hunk))
	}
	return out
}

func hunkOf(hunk review.Hunk) surfacev1.Hunk {
	return surfacev1.Hunk{Path: hunk.Path, OldPath: optional(hunk.OldPath), OldStart: hunk.OldStart, OldLines: hunk.OldLines, NewStart: hunk.NewStart, NewLines: hunk.NewLines}
}
