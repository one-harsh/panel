package herald

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var (
	started = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cost    = 0.0123

	advisory = review.Finding{
		ID: "p2-tests-1", Lens: review.LensTests, Severity: review.SeverityAdvisory,
		Anchor:    review.Anchor{Kind: review.AnchorChange},
		Substance: review.Substance{Problem: "Nothing tests Y.", Impact: "Y can break unseen.", Remedy: "Test Y."},
	}
	merged = review.Finding{
		ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityBlocking,
		Anchor: review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3},
		Substance: review.Substance{Problem: "The amount is not rounded.", Impact: "Totals drift.", Remedy: "Round it.",
			Proposal: "amount = round(price * quantity, 2)\n"},
		MergedFrom: []review.Origin{
			{ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory},
			{ID: "p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityBlocking,
				Substance: review.Substance{Problem: "A buyer can be credited.", Impact: "Money moves the wrong way."}},
		},
	}
)

func artifact() review.Artifact {
	return review.Artifact{
		Plan: review.Plan{Excluded: []review.Exclusion{
			{Hunk: review.Hunk{Path: "gen/x_pb2.py", NewStart: 1, NewLines: 2}, Reason: "generated: protoc"},
			{Hunk: review.Hunk{Path: "gen/x_pb2.py", NewStart: 9, NewLines: 1}, Reason: "generated: protoc"},
		}},
		Findings: []review.Finding{advisory, merged},
		Risks: []review.RiskFlag{
			{Source: review.RiskFromScout, Reason: "Drops the orders table."},
			{Source: review.RiskFromRules, Reason: "gen/x_pb2.py was left out on the Scout's judgement"},
		},
		Coverage: review.Coverage{Shortfalls: []review.Shortfall{
			{Partition: "p2", Lens: review.LensSecurity, Reason: "its budget ran out", Hunks: []review.Hunk{
				{Path: "app/orders.py", NewStart: 1, NewLines: 3}, {Path: "app/orders.py", NewStart: 9, NewLines: 2}, {Path: "app/discount.py", NewStart: 1, NewLines: 4},
			}},
			{Partition: "p2", Lens: review.LensTests, Reason: "its budget ran out", Hunks: []review.Hunk{{Path: "tests/test_orders.py", NewStart: 1, NewLines: 5}}},
			{Partition: "p2", Lens: review.LensTests, Reason: "a claim cited code its lens had not read", Claim: "Y is unused."},
			{Reason: "the Synthesizer did not finish"},
		}},
		RulesNotApplied: []review.RuleNotApplied{{
			File: ".panel.yaml", Rule: "lenses.off: security", Reason: "the operator has not released the security lens, so it examines every change",
		}},
		Verdict: review.Verdict{Outcome: review.OutcomeBlocked, Holds: []review.Outcome{review.OutcomeBlocked, review.OutcomeNeedsPerson, review.OutcomeIncomplete}},
		Summary: "One unrounded amount matters most.",
		Usage: []review.PersonaUsage{
			{Persona: "scout", InputTokens: 10, CacheWriteTokens: 20, CachedTokens: 30, OutputTokens: 40, EstimatedCost: &cost, DurationMillis: 1500},
			{Persona: "specialist", Lens: review.LensSecurity, Partition: "p2", InputTokens: 1, DurationMillis: 500},
		},
		StartedAt:  started,
		FinishedAt: started.Add(28 * time.Second),
	}
}

const (
	reviewedHead = "9f2c0000000000000000000000000000000000aa"
	reviewedBase = "41ab0000000000000000000000000000000000bb"
)

func onAHost() review.Artifact {
	a := artifact()
	a.Change = review.Change{Repository: "acme/shop", Standing: review.Standing{Head: reviewedHead, MergeBase: reviewedBase, Target: "main"}}
	a.Currency = "EUR"
	cited, quoted := merged, advisory
	cited.Citations = []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 3}, {Path: "AGENTS.md", StartLine: 1, EndLine: 1, At: review.SideBase}}
	cited.PlacedAt, cited.MergedFrom = reviewedHead, slices.Clone(cited.MergedFrom)
	cited.MergedFrom[1].RaisedAt = reviewedBase
	quoted.Quotes = []review.Quote{{Source: review.QuoteIssue, Reference: "#12", Text: "Totals must add up."}}
	quoted.RemainsOf = "p0-tests-2"
	a.Findings = []review.Finding{quoted, cited}
	return a
}

var asReviewed = surfacev1.Change{Repository: "acme/shop", Head: reviewedHead, Target: "main", MergeBase: reviewedBase}

func standing(stands bool, now *surfacev1.Change) surfacev1.StillStandsResult {
	return surfacev1.StillStandsResult{Stands: stands, Now: now}
}

var noRetryWait = Retry{Attempts: 3}

func TestPublicationOf_TheReviewInPanelsOwnTermsWithNothingLeftOut(t *testing.T) {
	publication := publicationOf(onAHost(), "powered by [Panel](https://example.com)")

	encoded, err := json.Marshal(publication)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"verdict": {"outcome": "blocked", "holds": ["blocked", "needs_a_person", "incomplete"]},
		"summary": "One unrounded amount matters most.",
		"risks": [
			{"source": "scout", "reason": "Drops the orders table."},
			{"source": "rules", "reason": "gen/x_pb2.py was left out on the Scout's judgement"}
		],
		"shortfalls": [
			{"reason": "its budget ran out", "partition": "p2", "lens": "security", "hunks": [
				{"path": "app/orders.py", "old_start": 0, "old_lines": 0, "new_start": 1, "new_lines": 3},
				{"path": "app/orders.py", "old_start": 0, "old_lines": 0, "new_start": 9, "new_lines": 2},
				{"path": "app/discount.py", "old_start": 0, "old_lines": 0, "new_start": 1, "new_lines": 4}]},
			{"reason": "its budget ran out", "partition": "p2", "lens": "tests", "hunks": [
				{"path": "tests/test_orders.py", "old_start": 0, "old_lines": 0, "new_start": 1, "new_lines": 5}]},
			{"reason": "a claim cited code its lens had not read", "partition": "p2", "lens": "tests", "claim": "Y is unused."},
			{"reason": "the Synthesizer did not finish", "partition": ""}
		],
		"findings": [
			{"id": "p2-tests-1", "lens": "tests", "severity": "advisory", "anchor": {"kind": "change"},
			 "substance": {"problem": "Nothing tests Y.", "impact": "Y can break unseen.", "remedy": "Test Y."},
			 "quotes": [{"source": "issue", "reference": "#12", "text": "Totals must add up."}], "remains_of": "p0-tests-2"},
			{"id": "p1-correctness-1", "lens": "correctness", "severity": "blocking",
			 "anchor": {"kind": "lines", "path": "app/orders.py", "start_line": 2, "end_line": 3},
			 "substance": {"problem": "The amount is not rounded.", "impact": "Totals drift.", "remedy": "Round it.", "proposal": "amount = round(price * quantity, 2)\n"},
			 "citations": [{"path": "app/orders.py", "start_line": 2, "end_line": 3}, {"path": "AGENTS.md", "start_line": 1, "end_line": 1, "at": "base"}],
			 "placed_at": "9f2c0000000000000000000000000000000000aa",
			 "merged_from": [
				{"id": "p1-correctness-1", "lens": "correctness", "severity": "advisory", "anchor": {"kind": ""}, "substance": {"problem": "", "impact": "", "remedy": ""}},
				{"id": "p1-security-1", "lens": "security", "severity": "blocking", "anchor": {"kind": ""},
				 "substance": {"problem": "A buyer can be credited.", "impact": "Money moves the wrong way.", "remedy": ""},
				 "placed_at": "41ab0000000000000000000000000000000000bb"}]}
		],
		"excluded": [
			{"hunk": {"path": "gen/x_pb2.py", "old_start": 0, "old_lines": 0, "new_start": 1, "new_lines": 2}, "reason": "generated: protoc"},
			{"hunk": {"path": "gen/x_pb2.py", "old_start": 0, "old_lines": 0, "new_start": 9, "new_lines": 1}, "reason": "generated: protoc"}
		],
		"rules_not_applied": [{"file": ".panel.yaml", "rule": "lenses.off: security", "reason": "the operator has not released the security lens, so it examines every change"}],
		"usage": [
			{"persona": "scout", "input_tokens": 10, "cached_tokens": 30, "cache_write_tokens": 20, "output_tokens": 40, "estimated_cost": 0.0123, "duration_ms": 1500},
			{"persona": "specialist", "lens": "security", "partition": "p2", "input_tokens": 1, "cached_tokens": 0, "cache_write_tokens": 0, "output_tokens": 0, "duration_ms": 500}
		],
		"currency": "EUR",
		"started_at": "2026-12-10T12:00:00Z",
		"finished_at": "2026-12-10T12:00:28Z",
		"trailer": "powered by [Panel](https://example.com)"
	}`, string(encoded))
}

func TestPublicationOf_AnEmptyReviewStillCarriesEveryList(t *testing.T) {
	encoded, err := json.Marshal(publicationOf(review.Artifact{Verdict: review.Verdict{Outcome: review.OutcomeApprovableClean}}, ""))

	require.NoError(t, err)
	assert.JSONEq(t, `{"verdict":{"outcome":"approvable_clean","holds":[]},"summary":"","risks":[],"shortfalls":[],"findings":[],`+
		`"excluded":[],"rules_not_applied":[],"usage":[]}`, string(encoded))
}

func TestActionsFor_OnlyWhatTheVerdictCallsForAndTheRulesEnabled(t *testing.T) {
	all := &review.EnabledActions{Acting: true, RequestChanges: true}
	for name, tc := range map[string]struct {
		outcome review.Outcome
		enabled *review.EnabledActions
		want    surfacev1.Actions
	}{
		"blocked":                    {review.OutcomeBlocked, all, surfacev1.Actions{RequestChanges: "set", Check: "failure"}},
		"needs a person":             {review.OutcomeNeedsPerson, all, surfacev1.Actions{RequestChanges: "withdraw", Check: "none"}},
		"incomplete":                 {review.OutcomeIncomplete, all, surfacev1.Actions{RequestChanges: "withdraw", Check: "none"}},
		"approvable with advisories": {review.OutcomeApprovableWithAdvisories, all, surfacev1.Actions{RequestChanges: "withdraw", Approve: true, Check: "success"}},
		"approvable clean":           {review.OutcomeApprovableClean, all, surfacev1.Actions{RequestChanges: "withdraw", Approve: true, Check: "success"}},
		"only acting enabled, on a blocked change": {review.OutcomeBlocked, &review.EnabledActions{Acting: true},
			surfacev1.Actions{RequestChanges: "withdraw", Check: "failure"}},
		"only acting enabled, on an approvable change": {review.OutcomeApprovableClean, &review.EnabledActions{Acting: true},
			surfacev1.Actions{RequestChanges: "withdraw", Approve: true, Check: "success"}},
		"only requesting changes enabled": {review.OutcomeBlocked, &review.EnabledActions{RequestChanges: true}, surfacev1.Actions{RequestChanges: "set", Check: "none"}},
		"nothing enabled, as for a guest": {review.OutcomeBlocked, &review.EnabledActions{}, surfacev1.Actions{RequestChanges: "withdraw", Check: "none"}},
		"an artifact that recorded none":  {review.OutcomeApprovableClean, nil, surfacev1.Actions{RequestChanges: "withdraw", Check: "none"}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, actionsFor(tc.outcome, tc.enabled))
		})
	}
}

func TestKeyOf_TheSameForOneReviewAndAnotherForAnother(t *testing.T) {
	a := onAHost()
	later := onAHost()
	later.StartedAt = a.StartedAt.Add(time.Minute)

	assert.Equal(t, keyOf(a), keyOf(onAHost()))
	assert.NotEqual(t, keyOf(a), keyOf(later))
	assert.Len(t, keyOf(a), 64)
}

func TestRelay_PublishesOnlyOnceTheChangeStillStands(t *testing.T) {
	adapter := NewMockAdapter(t)
	now := asReviewed
	asked := adapter.EXPECT().StillStands(mock.Anything, surfacev1.StillStandsParams{Change: asReviewed}).Return(standing(true, &now), nil).Once()
	var params surfacev1.PublishParams
	adapter.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, p surfacev1.PublishParams) (surfacev1.PublishResult, error) {
		params = p
		return surfacev1.PublishResult{}, nil
	}).Once().NotBefore(asked)
	reviewed := onAHost()
	reviewed.EnabledActions = &review.EnabledActions{RequestChanges: true}

	err := NewRelay(adapter, surfacev1.Capabilities{}, "trailer", noRetryWait, logging.Nop()).Publish(t.Context(), reviewed)

	require.NoError(t, err)
	assert.Equal(t, keyOf(onAHost()), params.Key)
	assert.Equal(t, asReviewed, params.Change)
	assert.Equal(t, surfacev1.Actions{RequestChanges: "set", Check: "none"}, params.Actions, "the actions are the artifact's")
	assert.Len(t, params.Review.Findings, 2)
}

func TestRelay_AnOutdatedReviewPublishesNothing(t *testing.T) {
	moved := asReviewed
	moved.Head = "aaaa0000000000000000000000000000000000aa"
	retargeted := asReviewed
	retargeted.Target = "release"
	same := asReviewed
	for name, answer := range map[string]surfacev1.StillStandsResult{
		"the host says it does not stand":     standing(false, &same),
		"the head moved":                      standing(true, &moved),
		"the target moved":                    standing(true, &retargeted),
		"the host no longer holds the change": standing(false, nil),
	} {
		t.Run(name, func(t *testing.T) {
			adapter := NewMockAdapter(t)
			adapter.EXPECT().StillStands(mock.Anything, surfacev1.StillStandsParams{Change: asReviewed}).Return(answer, nil).Once()

			err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())

			assert.ErrorIs(t, err, ErrOutdated)
		})
	}
}

func TestRelay_AFailedReadOfStandingIsAFailureNeverAnAnswer(t *testing.T) {
	adapter := NewMockAdapter(t)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(surfacev1.StillStandsResult{}, &surfacev1.NotPermitted{Message: "no"}).Once()

	err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())

	assert.NotErrorIs(t, err, ErrOutdated)
	assert.ErrorContains(t, err, "whether the change still stands could not be read")
}

func TestRelay_ARetryableReadOfStandingUsesAnAttempt(t *testing.T) {
	now := asReviewed
	retryable := &surfacev1.CouldNotRead{Message: "timeout", Retryable: true}

	adapter := NewMockAdapter(t)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(surfacev1.StillStandsResult{}, retryable).Once()
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Once()
	adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, nil).Once()
	require.NoError(t, NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost()))

	exhausted := NewMockAdapter(t)
	exhausted.EXPECT().StillStands(mock.Anything, mock.Anything).Return(surfacev1.StillStandsResult{}, retryable).Times(3)
	err := NewRelay(exhausted, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())
	assert.ErrorIs(t, err, retryable)
	assert.ErrorContains(t, err, "herald: whether the change still stands could not be read: could not be read")
}

func TestRelay_ReadsAndPublicationsShareOneBoundOfAttempts(t *testing.T) {
	now := asReviewed
	adapter := NewMockAdapter(t)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(surfacev1.StillStandsResult{}, &surfacev1.CouldNotRead{Retryable: true}).Once()
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Twice()
	adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Retryable: true}).Twice()

	err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())

	assert.ErrorContains(t, err, "herald: could not publish")
}

func TestRelay_AChangeThatMovedAfterAFailedPublicationEndsItAtOnce(t *testing.T) {
	now := asReviewed
	moved := asReviewed
	moved.Head = "aaaa0000000000000000000000000000000000aa"
	adapter := NewMockAdapter(t)
	first := adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Once()
	failed := adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Retryable: true}).Once().NotBefore(first)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &moved), nil).Once().NotBefore(failed)

	err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())

	assert.Equal(t, ErrOutdated, err)
}

func TestRelay_APublicationIsRetriedOnlyWhenTheAdapterSaysItMayHelp(t *testing.T) {
	now := asReviewed
	for name, tc := range map[string]struct {
		failures  []error
		publishes int
		want      string
	}{
		"retryable, then published": {[]error{&surfacev1.CouldNotPublish{Retryable: true}}, 2, ""},
		"retryable until the bound": {[]error{&surfacev1.CouldNotPublish{Retryable: true}, &surfacev1.CouldNotPublish{Retryable: true},
			&surfacev1.CouldNotPublish{Retryable: true}}, 3, "herald: could not publish"},
		"visible, its record refused, then kept":  {[]error{&surfacev1.CouldNotPublish{Published: true, Retryable: true}}, 2, ""},
		"visible, and trying again will not help": {[]error{&surfacev1.CouldNotPublish{Published: true}}, 1, "herald: could not publish"},
		"not retryable": {[]error{&surfacev1.CouldNotPublish{}}, 1, "herald: could not publish"},
		"not permitted": {[]error{&surfacev1.NotPermitted{Message: "read-only"}}, 1, "not permitted: read-only"},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := NewMockAdapter(t)
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Times(tc.publishes)
			var keys []string
			attempt := 0
			adapter.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, p surfacev1.PublishParams) (surfacev1.PublishResult, error) {
				keys = append(keys, p.Key)
				attempt++
				if attempt <= len(tc.failures) {
					return surfacev1.PublishResult{}, tc.failures[attempt-1]
				}
				return surfacev1.PublishResult{}, nil
			}).Times(tc.publishes)

			err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())

			if tc.want == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tc.want)
			}
			for _, key := range keys {
				assert.Equal(t, keyOf(onAHost()), key, "every attempt carries the same key")
			}
		})
	}
}

func TestRelay_AReviewOnceVisibleIsReportedSoHoweverItsRetriesEnd(t *testing.T) {
	now, moved := asReviewed, asReviewed
	moved.Head = "aaaa0000000000000000000000000000000000aa"
	refused := &surfacev1.CouldNotPublish{Message: "the record", Published: true, Retryable: true}
	for name, again := range map[string]func(*MockAdapter){
		"refused until the bound": func(adapter *MockAdapter) {
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Twice()
			adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, refused).Twice()
		},
		"the change moved": func(adapter *MockAdapter) {
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &moved), nil).Once()
		},
		"the next attempt failed before it found the review": func(adapter *MockAdapter) {
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Once()
			adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Message: "502"}).Once()
		},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := NewMockAdapter(t)
			adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Once()
			adapter.EXPECT().Publish(mock.Anything, mock.Anything).Return(surfacev1.PublishResult{}, refused).Once()
			again(adapter)

			err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Publish(t.Context(), onAHost())

			assert.NotErrorIs(t, err, ErrOutdated)
			assert.ErrorIs(t, err, refused)
		})
	}
}

func TestRelay_AReviewGivenUpOnWhileWaitingToRetryPublishesNothingMore(t *testing.T) {
	now := asReviewed
	ctx, cancel := context.WithCancel(t.Context())
	adapter := NewMockAdapter(t)
	adapter.EXPECT().StillStands(mock.Anything, mock.Anything).Return(standing(true, &now), nil).Once()
	adapter.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, surfacev1.PublishParams) (surfacev1.PublishResult, error) {
		cancel()
		return surfacev1.PublishResult{}, &surfacev1.CouldNotPublish{Retryable: true}
	}).Once()
	retry := Retry{Attempts: 3, Backoff: time.Hour}

	err := NewRelay(adapter, surfacev1.Capabilities{}, "", retry, logging.Nop()).Publish(ctx, onAHost())

	assert.ErrorIs(t, err, context.Canceled)
}

func TestPublicationOf_ARiskTheScoutRaisedSaysWhereTheChangeDoesIt(t *testing.T) {
	removed := review.CodeRef{Path: "app/orders.py", StartLine: 2, EndLine: 4, At: review.SideMergeBase}
	added := review.CodeRef{Path: "app/refunds.py", StartLine: 7, EndLine: 9}
	path, start, end := added.Path, added.StartLine, added.EndLine

	risks := publicationOf(review.Artifact{Risks: []review.RiskFlag{
		{ID: "r1", Source: review.RiskFromScout, Reason: "Moves refunds.", Citations: []review.CodeRef{removed, added}},
		{ID: "r2", Source: review.RiskFromScout, Reason: "Drops totals.", Citations: []review.CodeRef{removed}},
		{Source: review.RiskFromRules, Reason: "the change edits .panel.yaml"},
	}}, "").Risks

	assert.Equal(t, "r1", *risks[0].ID)
	assert.Equal(t, surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}, *risks[0].Anchor)
	assert.Equal(t, surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &removed.Path}, *risks[1].Anchor, "removed lines are not at the head")
	assert.Nil(t, risks[2].ID)
	assert.Nil(t, risks[2].Anchor)
}

func TestPublicationOf_AClosedRiskIsApartFromThoseThatStand(t *testing.T) {
	path, line := "app/orders.py", 3
	closed := review.ClosedRisk{Cause: review.RiskNoLongerStands, At: "9f2c",
		Risk: review.RiskFlag{ID: "r1", Source: review.RiskFromScout, Reason: "Drops totals.", Citations: []review.CodeRef{{Path: path, StartLine: line, EndLine: line}}}}

	publication := publicationOf(review.Artifact{ClosedRisks: []review.ClosedRisk{closed}}, "")

	assert.Empty(t, publication.Risks)
	assert.Equal(t, []surfacev1.ClosedRisk{{ID: "r1", Risk: "Drops totals.", Cause: surfacev1.ClosedRiskCauseNoLongerStands, At: "9f2c",
		Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &line, EndLine: &line}}}, publication.ClosedRisks)
}

func TestPublicationOf_SaysWhichRisksTheRulesBlockOnAndWhichAreAboutAFinding(t *testing.T) {
	publication := publicationOf(review.Artifact{Risks: []review.RiskFlag{
		{Source: review.RiskFromRules, Category: review.RulesUnreadable, Reason: "the rules do not parse"},
		{Source: review.RiskFromRules, Category: "repository_rules_changed", Reason: "the change edits .panel.yaml"},
		{Source: review.RiskFromScout, Category: review.RulesUnreadable, Reason: "the rules look odd"},
		{Source: review.RiskFromRules, Reason: "a finding was accepted", Finding: "f1"},
	}}, "")

	encoded, err := json.Marshal(publication.Risks)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"source": "rules", "category": "repository_rules_unreadable", "reason": "the rules do not parse", "blocks": true},
		{"source": "rules", "category": "repository_rules_changed", "reason": "the change edits .panel.yaml"},
		{"source": "scout", "category": "repository_rules_unreadable", "reason": "the rules look odd"},
		{"source": "rules", "reason": "a finding was accepted", "finding": "f1"}
	]`, string(encoded))
}

const closedAt = "7e1d0000000000000000000000000000000000cc"

// An earlier finding fixed, one a person resolved, and one still open.
func reReviewed() review.Artifact {
	a := onAHost()
	fixed, resolved := advisory, merged
	fixed.ID, fixed.Closure = "41ab000-p1-tests-1", &review.Closure{Cause: review.ClosureFixed, At: closedAt}
	fixed.Rechecks = []review.Recheck{
		{Lens: review.LensTests, Result: review.RecheckFixed, Reason: "A test covers Y.", At: closedAt},
		{Lens: review.LensCorrectness, Result: review.RecheckFixed, Reason: "Y is checked.", At: closedAt},
		{Lens: review.LensSecurity, Result: review.RecheckHolds, Reason: "Y is still open.", At: "41ab"},
	}
	resolved.ID, resolved.Closure = "41ab000-p1-correctness-1", &review.Closure{Cause: review.ClosureResolvedByPerson, By: "reviewer", FoundAgain: reviewedHead}
	a.Findings = append([]review.Finding{fixed, resolved}, a.Findings...)
	return a
}

func TestPublicationOf_AClosedFindingIsListedApartFromTheOpenOnes(t *testing.T) {
	publication := publicationOf(reReviewed(), "")

	encoded, err := json.Marshal(publication.Closed)
	require.NoError(t, err)
	assert.JSONEq(t, `[
		{"id": "41ab000-p1-tests-1", "anchor": {"kind": "change"}, "problem": "Nothing tests Y.", "cause": "fixed", "at": "`+closedAt+`", "reason": "A test covers Y. Y is checked."},
		{"id": "41ab000-p1-correctness-1", "anchor": {"kind": "lines", "path": "app/orders.py", "start_line": 2, "end_line": 3},
		 "problem": "The amount is not rounded.", "cause": "resolved_by_person", "by": "reviewer", "found_again": "`+reviewedHead+`"}
	]`, string(encoded))
	var open []string
	for _, finding := range publication.Findings {
		open = append(open, finding.ID)
	}
	assert.Equal(t, []string{"p2-tests-1", "p1-correctness-1"}, open, "a closed finding is never also an open one")
}

func TestClosedOf_TheReasonIsThatOfTheLensesThatAnsweredSo(t *testing.T) {
	accepted := advisory
	accepted.Closure = &review.Closure{Cause: review.ClosureAccepted, By: "ann", At: closedAt}
	accepted.Rechecks = []review.Recheck{
		{Lens: review.LensTests, Result: review.RecheckAccepted, Reason: "The author calls it rare.", At: closedAt},
		{Lens: review.LensCorrectness, Result: review.RecheckHolds, Reason: "It still drifts.", At: closedAt},
	}

	assert.Equal(t, "The author calls it rare.", *closedOf(accepted).Reason)
}

func TestFindingOf_AReopenedFindingSaysWhyItStillHolds(t *testing.T) {
	open := advisory
	assert.Nil(t, findingOf(open).Reopen)
	assert.Nil(t, findingOf(open).Reason)

	open.Reopen = true
	assert.Equal(t, open.Substance.Problem, *findingOf(open).Reason, "with no re-check that holds, its own problem")
	open.Rechecks = []review.Recheck{
		{Lens: review.LensSecurity, Result: review.RecheckHolds, Reason: "Y was open then.", At: "41ab"},
		{Lens: review.LensTests, Result: review.RecheckHolds, Reason: "Nothing tests Y yet.", At: closedAt},
		{Lens: review.LensCorrectness, Result: review.RecheckHolds, Reason: "Y is unchecked.", At: closedAt},
	}
	reopened := findingOf(open)
	assert.True(t, *reopened.Reopen)
	assert.Equal(t, "Nothing tests Y yet. Y is unchecked.", *reopened.Reason, "what each lens said at its last re-check")
}

func TestRiskOf_AReopenedRiskSaysWhyItStillStands(t *testing.T) {
	risk := review.RiskFlag{ID: "r1", Source: review.RiskFromScout, Reason: "Drops totals.", RaisedAt: closedAt,
		Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2}}}
	assert.Nil(t, riskOf(risk).Reopen)
	assert.Nil(t, riskOf(risk).ReopenReason)

	for reopen, want := range map[review.RiskReopen]string{
		review.RiskReopenUnchanged:   "its lines are unchanged since " + closedAt[:7] + ", so this still stands",
		review.RiskReopenRaisedAgain: "raised again on the code as it now is",
	} {
		risk.Reopen = reopen
		reopened := riskOf(risk)
		assert.True(t, *reopened.Reopen)
		assert.Equal(t, want, *reopened.ReopenReason)
		assert.Equal(t, "Drops totals.", reopened.Reason)
	}
}

func TestRiskOf_AnAnswerNamesTheReplyItAnswers(t *testing.T) {
	risk := review.RiskFlag{ID: "r1", Reason: "Drops totals.", Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2}}}
	assert.Nil(t, riskOf(risk).Answer)

	risk.Answer = &review.Answer{To: "1", Reason: "Nothing keeps them."}
	assert.Equal(t, &surfacev1.Answer{To: "1", Reason: "Nothing keeps them."}, riskOf(risk).Answer)
}

func TestFindingOf_AnAnswerNamesTheReplyItAnswers(t *testing.T) {
	assert.Nil(t, findingOf(review.Finding{ID: "f1"}).Answer)
	assert.Equal(t, &surfacev1.Answer{To: "1", Reason: "It drifts."}, findingOf(review.Finding{ID: "f1", Answer: &review.Answer{To: "1", Reason: "It drifts."}}).Answer)
}

func TestRiskOf_AReopenedRiskNotKnownToBeRaisedEarlierNamesNoRevision(t *testing.T) {
	risk := review.RiskFlag{ID: "r1", Source: review.RiskFromScout, Reason: "Drops totals.", Reopen: review.RiskReopenUnchanged,
		Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2}}}

	assert.Equal(t, "its lines are unchanged, so this still stands", *riskOf(risk).ReopenReason)
}

func TestFindingOf_OnlyAFindingMovedAtThisReviewSaysWhereItWas(t *testing.T) {
	open := merged
	assert.Nil(t, findingOf(open).MovedFrom)

	open.MovedFrom = &review.Anchor{Kind: review.AnchorLines, Path: "app/billing.py", StartLine: 7, EndLine: 8}
	start, end := 7, 8
	path := "app/billing.py"
	assert.Equal(t, &surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}, findingOf(open).MovedFrom)
}

func TestFindingOf_AMemberOnTheChangeAsAWholeIsAtEveryHead(t *testing.T) {
	finding := merged
	finding.MergedFrom = []review.Origin{
		{ID: "p1-correctness-1", Lens: review.LensCorrectness, Anchor: merged.Anchor, RaisedAt: reviewedBase},
		{ID: "p2-tests-1", Lens: review.LensTests, Anchor: review.Anchor{Kind: review.AnchorChange}, RaisedAt: reviewedBase},
	}

	members := findingOf(finding).MergedFrom

	assert.Equal(t, surfacev1.Revision(reviewedBase), *members[0].PlacedAt)
	assert.Nil(t, members[1].PlacedAt, "no head is named for what names no lines")
}

func TestClosedOf_OnlyAnAcceptedFindingSaysWhetherPanelConcurs(t *testing.T) {
	for _, concurs := range []bool{true, false} {
		accepted := advisory
		accepted.Closure = &review.Closure{Cause: review.ClosureAccepted, Concurs: concurs}

		assert.Equal(t, &concurs, closedOf(accepted).Concurs)
	}
	fixed := advisory
	fixed.Closure = &review.Closure{Cause: review.ClosureFixed}
	assert.Nil(t, closedOf(fixed).Concurs)
}

func TestClosedOf_EachCauseCrossesUnderItsProtocolName(t *testing.T) {
	for cause, want := range map[review.ClosureCause]surfacev1.ClosedFindingCause{
		review.ClosureFixed:            surfacev1.ClosedFindingCauseFixed,
		review.ClosureWithdrawn:        surfacev1.ClosedFindingCauseWithdrawn,
		review.ClosureAccepted:         surfacev1.ClosedFindingCauseAccepted,
		review.ClosureResolvedByPerson: surfacev1.ClosedFindingCauseResolvedByPerson,
	} {
		finding := advisory
		finding.Closure = &review.Closure{Cause: cause, By: "the author", At: closedAt}

		closed := closedOf(finding)

		assert.Equal(t, want, closed.Cause, string(cause))
		assert.Equal(t, "the author", *closed.By, string(cause))
	}
}

func TestRelay_AnAnswerIsPublishedWhereverTheChangeStandsAndRetriedWhenThatMayHelp(t *testing.T) {
	adapter := NewMockAdapter(t)
	text, next, line := "It carries a key.", surfacev1.AnswerNextReviewStarting, surfacev1.CodeRefAt(review.SideBase)
	params := surfacev1.AnswerParams{Message: "7", Change: asReviewed, Answer: surfacev1.MessageAnswer{
		Text: &text, Next: &next, Citations: []surfacev1.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2, At: &line}},
	}}
	adapter.EXPECT().Answer(mock.Anything, params).Return(&surfacev1.CouldNotPublish{Retryable: true}).Once()
	adapter.EXPECT().Answer(mock.Anything, params).Return(nil).Once()

	err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Answer(t.Context(), "7", asReviewed,
		review.MessageAnswer{Text: text, MayChangeVerdict: true, Citations: []review.CodeRef{{Path: "a.py", StartLine: 1, EndLine: 2, At: review.SideBase}}})

	assert.NoError(t, err)
}

func TestRelay_AnAnswerSaysOneThingAtMostOfWhatComesNext(t *testing.T) {
	starting, pending := surfacev1.AnswerNextReviewStarting, surfacev1.AnswerNextFirstReviewPending
	for name, tc := range map[string]struct {
		answer review.MessageAnswer
		want   *surfacev1.AnswerNext
	}{
		"nothing":                               {},
		"a review starts, even the first":       {review.MessageAnswer{MayChangeVerdict: true, Unreviewed: true}, &starting},
		"a review starts for a new problem":     {review.MessageAnswer{Reported: []review.Finding{{ID: "a1"}}}, &starting},
		"the first review has not finished":     {review.MessageAnswer{Unreviewed: true}, &pending},
		"a new problem, and no review finished": {review.MessageAnswer{Reported: []review.Finding{{ID: "a1"}}, Unreviewed: true}, &pending},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := NewMockAdapter(t)
			tc.answer.Text = "Yes."
			var record *string
			if len(tc.answer.Reported) > 0 {
				sealed, err := reportedOf(tc.answer.Reported)
				require.NoError(t, err)
				record = &sealed
			}
			adapter.EXPECT().Answer(mock.Anything, surfacev1.AnswerParams{Message: "7", Change: asReviewed,
				Answer: surfacev1.MessageAnswer{Text: &tc.answer.Text, Next: tc.want, Record: record}}).Return(nil).Once()

			assert.NoError(t, NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).Answer(t.Context(), "7", asReviewed, tc.answer))
		})
	}
}

func TestRelay_WhyThereIsNoAnswerIsPublishedInItsPlace(t *testing.T) {
	adapter := NewMockAdapter(t)
	reason := "the change is empty"
	adapter.EXPECT().Answer(mock.Anything, surfacev1.AnswerParams{Message: "7", Change: asReviewed, Answer: surfacev1.MessageAnswer{Failed: &reason}}).
		Return(&surfacev1.NotPermitted{Message: "read-only"}).Once()

	err := NewRelay(adapter, surfacev1.Capabilities{}, "", noRetryWait, logging.Nop()).CouldNotAnswer(t.Context(), "7", asReviewed, reason)

	assert.EqualError(t, err, "herald: not permitted: read-only")
}
