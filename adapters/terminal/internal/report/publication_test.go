package report

import (
	"time"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func ptr[T any](value T) *T {
	return &value
}

func lines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: ptr(path), StartLine: ptr(start), EndLine: ptr(end)}
}

var wholeChange = surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}

var (
	started = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cost    = 0.0123
)

func advisory() surfacev1.Finding {
	return surfacev1.Finding{
		ID: "p2-tests-1", Lens: "tests", Severity: surfacev1.FindingSeverityAdvisory, Anchor: wholeChange,
		Substance: surfacev1.Substance{Problem: "Nothing tests Y.", Impact: "Y can break unseen.", Remedy: "Test Y."},
	}
}

func merged() surfacev1.Finding {
	return surfacev1.Finding{
		ID: "p1-correctness-1", Lens: "correctness", Severity: surfacev1.FindingSeverityBlocking,
		Anchor: lines("app/orders.py", 2, 3),
		Substance: surfacev1.Substance{Problem: "The amount is not rounded.", Impact: "Totals drift.", Remedy: "Round it.",
			Proposal: ptr("amount = round(price * quantity, 2)\n")},
		MergedFrom: []surfacev1.Origin{
			{ID: "p1-correctness-1", Lens: "correctness", Severity: surfacev1.OriginSeverityAdvisory, Anchor: lines("app/orders.py", 2, 3)},
			{ID: "p1-security-1", Lens: "security", Severity: surfacev1.OriginSeverityBlocking, Anchor: lines("app/orders.py", 1, 3),
				Substance: surfacev1.Substance{Problem: "A buyer can be credited.", Impact: "Money moves the wrong way."}},
		},
	}
}

func publication() surfacev1.Publication {
	return surfacev1.Publication{
		Excluded: []surfacev1.Exclusion{
			{Hunk: surfacev1.Hunk{Path: "gen/x_pb2.py", NewStart: 1, NewLines: 2}, Reason: "generated: protoc"},
			{Hunk: surfacev1.Hunk{Path: "gen/x_pb2.py", NewStart: 9, NewLines: 1}, Reason: "generated: protoc"},
		},
		Findings: []surfacev1.Finding{advisory(), merged()},
		Risks: []surfacev1.Risk{
			{Source: surfacev1.RiskSourceScout, Reason: "Drops the orders table."},
			{Source: surfacev1.RiskSourceRules, Reason: "gen/x_pb2.py was left out on the Scout's judgement"},
		},
		Shortfalls: []surfacev1.Shortfall{
			{Partition: "p2", Lens: ptr("security"), Reason: "its budget ran out", Hunks: []surfacev1.Hunk{
				{Path: "app/orders.py", NewStart: 1, NewLines: 3}, {Path: "app/orders.py", NewStart: 9, NewLines: 2}, {Path: "app/discount.py", NewStart: 1, NewLines: 4},
			}},
			{Partition: "p2", Lens: ptr("tests"), Reason: "its budget ran out", Hunks: []surfacev1.Hunk{{Path: "tests/test_orders.py", NewStart: 1, NewLines: 5}}},
			{Partition: "p2", Lens: ptr("tests"), Reason: "a claim cited code its lens had not read", Claim: ptr("Y is unused.")},
			{Reason: "the Synthesizer did not finish"},
		},
		RulesNotApplied: []surfacev1.RuleNotApplied{{
			File: ".panel.yaml", Rule: "lenses.off: security", Reason: "the operator has not released the security lens, so it examines every change",
		}},
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked, surfacev1.OutcomeNeedsAPerson, surfacev1.OutcomeIncomplete}},
		Summary: "One unrounded amount matters most.",
		Usage: []surfacev1.PersonaUsage{
			{Persona: "scout", InputTokens: 10, CacheWriteTokens: 20, CachedTokens: 30, OutputTokens: 40, EstimatedCost: &cost, DurationMS: 1500},
			{Persona: "specialist", Lens: ptr("security"), Partition: ptr("p2"), InputTokens: 1, DurationMS: 500},
		},
		StartedAt:  ptr(started),
		FinishedAt: ptr(started.Add(28 * time.Second)),
	}
}
