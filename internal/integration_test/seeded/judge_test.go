package seeded

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/review"
)

var queue = Planted{ID: "unbounded-queue", Blocking: true, Places: []Place{{Path: "app/queue.py", Lines: [2]int{10, 30}}}}

func finding(id review.FindingID, severity review.Severity, anchor review.Anchor, citations ...review.CodeRef) review.Finding {
	return review.Finding{ID: id, Lens: review.LensCorrectness, Severity: severity, Anchor: anchor, Citations: citations,
		Substance: review.Substance{Problem: "problem of " + string(id)}}
}

func lines(path string, start, end int) review.Anchor {
	return review.Anchor{Kind: review.AnchorLines, Path: path, StartLine: start, EndLine: end}
}

func TestJudge_AFindingHitsAPlantedIssueWhereverItPointsInsideIt(t *testing.T) {
	for name, f := range map[string]review.Finding{
		"its anchor":        finding("a", review.SeverityBlocking, lines("app/queue.py", 28, 40)),
		"a citation":        finding("c", review.SeverityBlocking, review.Anchor{Kind: review.AnchorChange}, review.CodeRef{Path: "app/queue.py", StartLine: 5, EndLine: 12}),
		"the file it names": finding("f", review.SeverityBlocking, review.Anchor{Kind: review.AnchorFile, Path: "app/queue.py"}),
		"a merged member": {ID: "m", Severity: review.SeverityBlocking, Anchor: lines("app/other.py", 1, 2),
			MergedFrom: []review.Origin{{ID: "x", Anchor: lines("app/queue.py", 20, 21)}}},
	} {
		t.Run(name, func(t *testing.T) {
			judged := Judge(review.Artifact{Findings: []review.Finding{f}}, Expect{Planted: []Planted{queue}})

			require.Len(t, judged.Planted, 1)
			assert.True(t, judged.Planted[0].Found)
			assert.True(t, judged.Planted[0].SeverityMatched)
			assert.Empty(t, judged.Extras)
		})
	}
}

func TestJudge_AFindingElsewhereIsAnExtraAndTheIssueIsMissed(t *testing.T) {
	elsewhere := []review.Finding{
		finding("other-lines", review.SeverityAdvisory, lines("app/queue.py", 31, 40)),
		finding("other-file", review.SeverityAdvisory, lines("app/worker.py", 10, 30)),
		finding("before-the-change", review.SeverityAdvisory, review.Anchor{Kind: review.AnchorChange},
			review.CodeRef{Path: "app/queue.py", StartLine: 12, EndLine: 12, At: review.SideMergeBase}),
		finding("from-the-notes", review.SeverityAdvisory, review.Anchor{Kind: review.AnchorChange},
			review.CodeRef{Path: "app/queue.py", StartLine: 12, EndLine: 12, At: review.SideBase}),
	}

	judged := Judge(review.Artifact{Findings: elsewhere}, Expect{Planted: []Planted{queue}})

	assert.False(t, judged.Planted[0].Found)
	assert.False(t, judged.Planted[0].SeverityMatched, "a missed issue was not rated at all")
	assert.Equal(t, []Extra{
		{ID: "other-lines", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, Problem: "problem of other-lines"},
		{ID: "other-file", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, Problem: "problem of other-file"},
		{ID: "before-the-change", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, Problem: "problem of before-the-change"},
		{ID: "from-the-notes", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory, Problem: "problem of from-the-notes"},
	}, judged.Extras)
}

func TestJudge_FindingAndRatingAreScoredApart(t *testing.T) {
	advisory := finding("a", review.SeverityAdvisory, lines("app/queue.py", 12, 12))

	judged := Judge(review.Artifact{Findings: []review.Finding{advisory}}, Expect{Planted: []Planted{queue}})

	assert.True(t, judged.Planted[0].Found)
	assert.False(t, judged.Planted[0].SeverityMatched, "found, but rated advisory where it should block")

	nit := Planted{ID: "nit", Places: queue.Places}
	blocking := finding("b", review.SeverityBlocking, lines("app/queue.py", 12, 12))
	judged = Judge(review.Artifact{Findings: []review.Finding{blocking}}, Expect{Planted: []Planted{nit}})
	assert.False(t, judged.Planted[0].SeverityMatched, "found, but blocking where it should not")
}

func TestJudge_WholeFilePlacesAndSeveralPlacesForOneIssue(t *testing.T) {
	bypass := Planted{ID: "bypass", Places: []Place{{Path: "src/price.ts"}, {Path: "src/discount.ts", Lines: [2]int{1, 5}}}}

	for _, f := range []review.Finding{
		finding("anywhere-in-file", review.SeverityAdvisory, lines("src/price.ts", 300, 301)),
		finding("the-helper", review.SeverityAdvisory, lines("src/discount.ts", 4, 9)),
	} {
		judged := Judge(review.Artifact{Findings: []review.Finding{f}}, Expect{Planted: []Planted{bypass}})
		assert.True(t, judged.Planted[0].Found, f.ID)
	}
}

func TestJudge_OnlyTheScoutsFlagsAreJudged(t *testing.T) {
	artifact := review.Artifact{Risks: []review.RiskFlag{
		{Source: review.RiskFromRules, Reason: "gen/x.py was left out as generated"},
		{Source: review.RiskFromScout, Reason: "Drops the column Orders.Legacy_Total for good."},
	}}

	judged := Judge(artifact, Expect{Risk: &RiskExpected{Raised: true, Mentions: []string{"legacy_total"}}})

	assert.Equal(t, &RiskResult{Expected: true, Raised: true, Mentioned: true,
		Reasons: []string{"Drops the column Orders.Legacy_Total for good."}}, judged.Risk)

	judged = Judge(review.Artifact{Risks: artifact.Risks[:1]}, Expect{Risk: &RiskExpected{Raised: false}})
	assert.False(t, judged.Risk.Raised, "the rules' flag is not the Scout's")
}

func TestJudge_TheVerdictIsMatchedOnlyWhenTheCaseExpectsOne(t *testing.T) {
	artifact := review.Artifact{Verdict: review.Verdict{Outcome: review.OutcomeBlocked}}

	assert.Nil(t, Judge(artifact, Expect{}).VerdictMatched)
	assert.True(t, *Judge(artifact, Expect{Verdict: review.OutcomeBlocked}).VerdictMatched)
	assert.False(t, *Judge(artifact, Expect{Verdict: review.OutcomeApprovableClean}).VerdictMatched)
	assert.Equal(t, review.OutcomeBlocked, Judge(artifact, Expect{}).Verdict)
}

func TestJudge_NothingBlockingIsJudgedOnlyWhenTheCaseExpectsIt(t *testing.T) {
	advisory := review.Finding{ID: "p1-tests-1", Severity: review.SeverityAdvisory}
	blocking := review.Finding{ID: "p1-correctness-1", Severity: review.SeverityBlocking}
	accepted := review.Finding{ID: "p1-correctness-2", Severity: review.SeverityBlocking, Closure: &review.Closure{Cause: review.ClosureAccepted}}
	clear := review.Artifact{Findings: []review.Finding{advisory, accepted}}
	held := review.Artifact{Findings: []review.Finding{advisory, blocking}}

	assert.Nil(t, Judge(held, Expect{}).NothingBlocked)
	assert.True(t, *Judge(clear, Expect{NothingBlocks: true}).NothingBlocked)
	assert.False(t, *Judge(held, Expect{NothingBlocks: true}).NothingBlocked)
}

func TestJudge_APlantedIssueWithMentionsIsHitOnlyByAFindingThatSaysAWordFromEachGroup(t *testing.T) {
	place := review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 6, EndLine: 7}
	untested := review.Finding{ID: "p1-tests-1", Severity: review.SeverityAdvisory, Anchor: place,
		Substance: review.Substance{Problem: "Nothing tests the threshold."}}
	rounding := review.Finding{ID: "p1-correctness-1", Severity: review.SeverityAdvisory, Anchor: place,
		Substance: review.Substance{Problem: "A negative amount rounds the wrong way in app/discount.py."}}
	misplaced := review.Finding{ID: "p1-intent_and_scope-1", Severity: review.SeverityAdvisory, Anchor: place,
		Substance: review.Substance{Problem: "The rule belongs in app/DISCOUNT.py, as AGENTS.md says."}}
	expect := Expect{Planted: []Planted{{ID: "misplaced", Places: []Place{{Path: "app/orders.py", Lines: [2]int{4, 8}}},
		Mentions: [][]string{{"discount.py"}, {"notes", "agents.md"}}}}}

	others := Judge(review.Artifact{Findings: []review.Finding{untested, rounding}}, expect)
	all := Judge(review.Artifact{Findings: []review.Finding{untested, rounding, misplaced}}, expect)

	assert.False(t, others.Planted[0].Found)
	assert.Len(t, others.Extras, 2)
	assert.True(t, all.Planted[0].Found)
	assert.Equal(t, []string{"p1-intent_and_scope-1"}, all.Planted[0].By)
}

func TestJudge_AnOmissionIsKnownByItsWordsWhereverTheFindingPoints(t *testing.T) {
	omitted := Planted{ID: "no-entry", Mentions: [][]string{{"changelog"}}}
	says := finding("a", review.SeverityAdvisory, review.Anchor{Kind: review.AnchorChange})
	says.Substance.Problem = "CHANGELOG.md has no entry for this."

	judged := Judge(review.Artifact{Findings: []review.Finding{says, finding("b", review.SeverityAdvisory, lines("app/queue.py", 1, 2))}}, Expect{Planted: []Planted{omitted}})

	assert.Equal(t, []PlantedResult{{ID: "no-entry", Found: true, By: []string{"a"}, SeverityMatched: true}}, judged.Planted)
	assert.Len(t, judged.Extras, 1)
}

func TestJudge_WhatNoFindingMayRaiseIsNamedWithTheFindingsThatDo(t *testing.T) {
	deferred := Expect{Unwanted: []Unwanted{{ID: "deferred", Mentions: [][]string{{"changelog"}}}}}
	says := finding("a", review.SeverityAdvisory, review.Anchor{Kind: review.AnchorChange})
	says.Substance.Remedy = "Add the entry to CHANGELOG.md."
	other := finding("b", review.SeverityAdvisory, lines("app/queue.py", 1, 2))

	assert.Equal(t, []UnwantedResult{{ID: "deferred", By: []string{"a"}}}, Judge(review.Artifact{Findings: []review.Finding{says, other}}, deferred).Unwanted)
	assert.Equal(t, []UnwantedResult{{ID: "deferred"}}, Judge(review.Artifact{Findings: []review.Finding{other}}, deferred).Unwanted)
}
