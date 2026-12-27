package convener

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// A review that exhausts its budget still publishes what it found: with no
// plan, every changed hunk is listed as not examined, and no lens runs.
func TestReview_AScoutThatDoesNotPlanLeavesEveryChangedHunkNotExamined(t *testing.T) {
	for name, tc := range map[string]struct {
		tokenCap, scoutTokens int
	}{
		"its full allowance":     {500_000, scoutTokens},
		"what the cap leaves it": {100_000, 100_000 - synthesizerTokens},
	} {
		t.Run(name, func(t *testing.T) {
			runner := NewMockRunner(t)
			var given persona.Assignment
			runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
					given = a
					return persona.Result{Shortfall: "its budget ran out before it finished", RanOut: true}, nil
				}).Once()
			c := newConvener(t, runner, newReader(t, files(), changePatch()), tc.tokenCap)
			c.gate.(*MockGate).EXPECT().Decide([]review.Finding(nil), mock.Anything, mock.Anything).Return(review.Verdict{Outcome: review.OutcomeIncomplete}).Once()

			artifact, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

			require.NoError(t, err)
			require.Len(t, artifact.Coverage.Shortfalls, 1)
			shortfall := artifact.Coverage.Shortfalls[0]
			assert.Equal(t, "the Scout did not plan the review (its budget ran out before it finished)", shortfall.Reason)
			var paths []string
			for _, hunk := range shortfall.Hunks {
				paths = append(paths, hunk.Path)
			}
			assert.Equal(t, []string{"app/orders.py", "proto/x.proto", "gen/x_pb2.py", "tests/test_orders.py"}, paths)
			assert.Empty(t, artifact.Plan.Partitions)
			require.Len(t, artifact.Usage, 1, "the Scout's usage is kept")
			assert.Equal(t, review.OutcomeIncomplete, artifact.Verdict.Outcome)
			assert.Equal(t, "scout", given.Persona)
			assert.Equal(t, "some-model", given.Model)
			assert.Equal(t, "medium", given.Effort)
			assert.Equal(t, "<assignment role=\"scout\">\nThis change is examined as one partition. Submit one, without its blocks: Panel places them.\n</assignment>", given.Task)
			assert.Equal(t, persona.Budget{Tokens: tc.scoutTokens}, given.Budget)
		})
	}
}

func patchTooLargeToPlan() repository.Patch {
	var patch repository.Patch
	for i := range 4_000 {
		path := fmt.Sprintf("app/%04d.py", i)
		patch.Text += "diff --git a/" + path + " b/" + path + "\n--- /dev/null\n+++ b/" + path + "\n@@ -0,0 +1,1 @@\n+x\n"
		patch.Hunks = append(patch.Hunks, review.Hunk{Path: path, NewStart: 1, NewLines: 1})
	}
	return patch
}

// Nothing is silently lost: a change too large to plan runs no persona, and
// still lists every changed hunk.
func TestReview_AChangeTooLargeToPlanLeavesEveryChangedHunkNotExamined(t *testing.T) {
	patch := patchTooLargeToPlan()
	c := newConvener(t, NewMockRunner(t), newReaderOf(t, files(), patch, patch.Hunks), 500_000)
	c.gate.(*MockGate).EXPECT().Decide([]review.Finding(nil), mock.Anything, mock.Anything).Return(review.Verdict{Outcome: review.OutcomeIncomplete}).Once()

	artifact, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	require.NoError(t, err)
	require.Len(t, artifact.Coverage.Shortfalls, 1)
	assert.Equal(t, patch.Hunks, artifact.Coverage.Shortfalls[0].Hunks)
	assert.Contains(t, artifact.Coverage.Shortfalls[0].Reason, "the change is too large to plan: ")
	assert.Empty(t, artifact.Usage)
}

// A Scout whose model failed, rather than ran out, leaves nothing to publish.
func TestReview_AScoutWhoseModelFailedReviewsNothing(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{Shortfall: "its model refused to continue"}, nil).Once()
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000)

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	require.ErrorIs(t, err, ErrNotPlanned)
	assert.ErrorContains(t, err, "its model refused to continue")
}

func TestReview_AScoutThatCannotRunIsAnError(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{}, context.Canceled).Once()
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000)

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	assert.ErrorIs(t, err, context.Canceled)
}

func TestReview_ACapNoLargerThanWhatIsHeldBackReviewsNothing(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), synthesizerTokens)

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	assert.ErrorContains(t, err, "leaves nothing past")
}

func TestReview_ATimeLimitNoLargerThanWhatIsHeldBackReviewsNothing(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 500_000)
	c.budget.TimeLimit = closingTime + synthesizerTime

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	assert.ErrorContains(t, err, "a time limit of 5m0s leaves nothing past the 5m0s held back for closing and the Synthesizer")
}

// The Scout and Specialists stop early enough for a turn already sent, the
// closing turns and the Synthesizer's share of the time.
func TestReview_TheScoutStopsExaminingAheadOfTheReviewsTime(t *testing.T) {
	runner := NewMockRunner(t)
	var given persona.Assignment
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
			given = a
			return persona.Result{Shortfall: "the review ran out of time", RanOut: true}, nil
		}).Once()
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000)
	c.budget.TimeLimit = 25 * time.Minute
	c.gate.(*MockGate).EXPECT().Decide(mock.Anything, mock.Anything, mock.Anything).Return(review.Verdict{}).Once()

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	require.NoError(t, err)
	assert.Equal(t, fixed.Add(20*time.Minute), given.Budget.Until)
	assert.Equal(t, fixed.Add(10*time.Minute), given.Budget.Awaited, "the lenses wait on the Scout from 40% of the review's time")
}

// A share ending at or after the Scout's own deadline would tell it of
// minutes it does not have, so under a short time limit it has none.
func TestReview_UnderAShortTimeLimitTheScoutHasNoShare(t *testing.T) {
	for name, tc := range map[string]struct {
		limit, until time.Duration
	}{
		"after the Scout's deadline": {8 * time.Minute, 3 * time.Minute},
		"at the Scout's deadline":    {8*time.Minute + 20*time.Second, 3*time.Minute + 20*time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			runner := NewMockRunner(t)
			var given persona.Assignment
			runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
					given = a
					return persona.Result{Shortfall: "the review ran out of time", RanOut: true}, nil
				}).Once()
			c := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000)
			c.budget.TimeLimit = tc.limit
			c.gate.(*MockGate).EXPECT().Decide(mock.Anything, mock.Anything, mock.Anything).Return(review.Verdict{}).Once()

			_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

			require.NoError(t, err)
			assert.Equal(t, fixed.Add(tc.until), given.Budget.Until)
			assert.True(t, given.Budget.Awaited.IsZero(), "40% of the limit ends %s", name)
		})
	}
}

func TestReview_ARequestWithoutABaseRevisionReviewsNothing(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000)

	_, err := c.Review(t.Context(), Request{Change: change})

	assert.ErrorContains(t, err, "needs the base revision")
}

func TestReview_AReaderThatFailsReviewsNothing(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(mock.Anything, base, ".panel.yaml").Return(nil, repository.ErrNotFound)
	reader.EXPECT().Hunks(mock.Anything, base, head).Return(nil, errors.New("git is gone"))
	c := newConvener(t, NewMockRunner(t), reader, 500_000)

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	assert.ErrorContains(t, err, "git is gone")
}

func TestReview_AHeadWhoseFingerprintsCannotBeReadReviewsNothing(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(mock.Anything, base, ".panel.yaml").Return(nil, repository.ErrNotFound)
	reader.EXPECT().Hunks(mock.Anything, base, head).Return(changePatch().Hunks, nil)
	reader.EXPECT().Diff(mock.Anything, base, head, mock.Anything, mock.Anything).Return(changePatch(), nil)
	reader.EXPECT().Fingerprints(mock.Anything, head).Return(nil, errors.New("git is gone"))
	c := newConvener(t, NewMockRunner(t), reader, 500_000)

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	assert.ErrorContains(t, err, "git is gone")
}

func TestIdentify_GivesOnlyTheScoutsRisksAnIDAndKeepsOneAlreadyGiven(t *testing.T) {
	carried := scoutRisk("It drops w.")
	carried.ID = "0a1b2c3d4e5f-risk-1"
	risks := []review.RiskFlag{{Source: review.RiskFromRules, Reason: "it edits REVIEW.md"}, carried, scoutRisk("It adds x.")}

	identify(risks, "9f2c41ab07de55")

	assert.Equal(t, []review.RiskID{"", carried.ID, "9f2c41ab07de-risk-3"}, []review.RiskID{risks[0].ID, risks[1].ID, risks[2].ID})
}

func TestLeftOutRisks_FlagsEachFileFromTheRules(t *testing.T) {
	risks := leftOutRisks([]declare.LeftOut{{Path: "gen/x_pb2.py", Source: "proto/x.proto"}})

	assert.Equal(t, []review.RiskFlag{{
		Source: review.RiskFromRules, Category: "left_out_as_generated",
		Reason: "gen/x_pb2.py was left out of the review as generated from proto/x.proto, on the Scout's judgement; excluding its path in .panel.yaml leaves it out by rule, unless the rules never skip a lens on it",
	}}, risks)
	assert.Empty(t, leftOutRisks(nil))
}

// An author's word alone never clears the way to approval: only a blocking
// finding accepted without Panel concurring needs a person.
func TestAcceptedRisks_FlagsOnlyABlockerAcceptedWithoutConcurrence(t *testing.T) {
	accepted := blocking
	accepted.Anchor = review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3}
	accepted.Closure = &review.Closure{Cause: review.ClosureAccepted, By: "the author"}
	agreed := blocking
	agreed.Closure = &review.Closure{Cause: review.ClosureAccepted, By: "the author", Concurs: true}
	fixedOne := blocking
	fixedOne.Closure = &review.Closure{Cause: review.ClosureFixed}
	acceptedAdvisory := advisory
	acceptedAdvisory.Closure = &review.Closure{Cause: review.ClosureAccepted, By: "the author"}

	risks := acceptedRisks([]review.Finding{blocking, accepted, agreed, fixedOne, acceptedAdvisory})

	assert.Equal(t, []review.RiskFlag{{
		Source: review.RiskFromRules, Category: "accepted_without_concurrence",
		Reason:  "the blocking finding on app/orders.py:2–3 was accepted by the author, and Panel does not agree it is harmless, so a person approves the change",
		Finding: accepted.ID,
	}}, risks)
}

func TestPlaceOf(t *testing.T) {
	for want, anchor := range map[string]review.Anchor{
		"app/orders.py:2–3":     {Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3},
		"app/orders.py:2":       {Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 2},
		"app/orders.py":         {Kind: review.AnchorFile, Path: "app/orders.py"},
		"the change as a whole": {Kind: review.AnchorChange},
	} {
		assert.Equal(t, want, placeOf(anchor))
	}
}

func TestPriced_RecordsEachPersonasUsageAtTheOperatorsPrices(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 500_000)
	used := inference.Usage{InputTokens: 100, CachedTokens: 1000, CacheWriteTokens: 50, OutputTokens: 20}

	got := c.priced([]spent{{persona: "specialist", lens: review.LensTests, partition: "p2", result: persona.Result{Usage: used}}})

	require.Len(t, got, 1)
	require.NotNil(t, got[0].EstimatedCost)
	assert.InDelta(t, (100*3+1000*0.3+50*3.75+20*15)/1e6, *got[0].EstimatedCost, 1e-12)
	got[0].EstimatedCost = nil
	assert.Equal(t, review.PersonaUsage{
		Persona: "specialist", Lens: review.LensTests, Partition: "p2",
		InputTokens: 100, CachedTokens: 1000, CacheWriteTokens: 50, OutputTokens: 20,
	}, got[0])
}

func TestCost_IsUnknownWithoutPricesAndZeroOnlyWhenFree(t *testing.T) {
	assert.Nil(t, cost(nil, inference.Usage{InputTokens: 1e6, OutputTokens: 1e6}))

	free := cost(&settings.Prices{}, inference.Usage{InputTokens: 1e6})
	require.NotNil(t, free)
	assert.Zero(t, *free)

	priced := cost(&settings.Prices{Fresh: 3, Stored: 3.75, Reused: 0.3, Output: 15},
		inference.Usage{InputTokens: 1e6, CacheWriteTokens: 1e6, CachedTokens: 1e6, OutputTokens: 1e6})
	require.NotNil(t, priced)
	assert.InDelta(t, 3+3.75+0.3+15, *priced, 1e-9)
}

func TestExcerpt_OrientationThatCannotBeReadSaysWhy(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), newReader(t, files(), changePatch()), 500_000)
	for name, tc := range map[string]struct {
		ref  review.CodeRef
		want string
	}{
		"a file that is not there": {review.CodeRef{Path: "gone.py", StartLine: 1, EndLine: 1}, "gone.py does not exist at the change's head"},
		"past the file's end":      {review.CodeRef{Path: "proto/x.proto", StartLine: 1, EndLine: 9, At: review.SideMergeBase}, "proto/x.proto has 1 lines at the merge base"},
		"an unknown side":          {review.CodeRef{Path: "proto/x.proto", StartLine: 1, EndLine: 1, At: "tip"}, `at must be head, merge_base or base, not "tip"`},
	} {
		t.Run(name, func(t *testing.T) {
			got := c.excerpt(t.Context(), trees, tc.ref)

			assert.Equal(t, tc.ref, got.Ref)
			assert.Empty(t, got.Lines)
			assert.Equal(t, tc.want, got.Unread)
		})
	}

	got := c.excerpt(t.Context(), trees, review.CodeRef{Path: "proto/x.proto", StartLine: 2, EndLine: 2})
	assert.Equal(t, []string{"message Y {}"}, got.Lines)
	assert.Empty(t, got.Unread)
}

func TestReview_AnEmptyChangeIsNotReviewed(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), newReaderOf(t, files(), repository.Patch{}, nil), 500_000)

	_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	require.ErrorIs(t, err, ErrNothingToReview)
	assert.ErrorContains(t, err, "head adds nothing to main")
}

func TestReview_AChangeWhollyExcludedByRuleRunsNoPersona(t *testing.T) {
	tree, patch := regeneratedOnly()
	c := newConvener(t, NewMockRunner(t), newReaderOf(t, tree, patch, []review.Hunk{regenerated}), 500_000)
	clean := review.Verdict{Outcome: review.OutcomeApprovableClean, Holds: []review.Outcome{review.OutcomeApprovableClean}}
	c.gate.(*MockGate).EXPECT().Decide([]review.Finding(nil), []review.RiskFlag(nil), review.Coverage{}).Return(clean).Once()

	artifact, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

	require.NoError(t, err)
	assert.Empty(t, artifact.Plan.Partitions)
	require.Len(t, artifact.Plan.Excluded, 1)
	assert.Equal(t, regenerated, artifact.Plan.Excluded[0].Hunk)
	assert.Empty(t, artifact.Usage)
	assert.Equal(t, clean, artifact.Verdict)
}

func TestReview_TheSynthesizerGrowsOnlyIntoWhatTheOtherPersonasLeftOfTheCap(t *testing.T) {
	plan := `{"intent":"Name the amount, and add message Y.","risks":[],"partitions":[` +
		`{"questions":["Does total still return the product?"],"lenses":["correctness","security","intent_and_scope"],` +
		`"skips":[{"lens":"tests","reason":"The test is in this partition."}]}],` +
		`"generated":[{"path":"gen/x_pb2.py","decision":"exclude","source":"proto/x.proto"}]}`
	finding := `{"severity":"advisory","anchor":{"kind":"lines","path":"app/orders.py","start_line":2,"end_line":3},` +
		`"problem":"The amount is not rounded.","impact":"Totals drift.","remedy":"Round it.",` +
		`"citations":[{"path":"app/orders.py","start_line":1,"end_line":3}]}`
	// The Scout charges 30,000 and each of the three lenses 10,000.
	const othersCharge = 60_000
	for name, tc := range map[string]struct {
		tokenCap, budget int
	}{
		"room to grow":         {500_000, synthesizerTokens + synthesizerTokensPerFinding},
		"room for only part":   {synthesizerTokens + othersCharge + 500, synthesizerTokens + 500},
		"nothing past the cap": {synthesizerTokens + othersCharge - 5_000, synthesizerTokens},
	} {
		t.Run(name, func(t *testing.T) {
			var synthesizer persona.Assignment
			runner := NewMockRunner(t)
			runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
					switch {
					case a.Persona == "scout":
						_, err := box.Run(ctx, "submit_plan", []byte(plan))
						return persona.Result{Usage: inference.Usage{InputTokens: 30_000}}, err
					case a.Persona == "synthesizer":
						synthesizer = a
						return persona.Result{Shortfall: "its model refused to continue"}, nil
					case a.Lens == review.LensCorrectness:
						if _, err := box.Run(ctx, "record_finding", []byte(finding)); err != nil {
							return persona.Result{}, err
						}
					}
					_, err := box.Run(ctx, "finish", []byte(`{}`))
					return persona.Result{Usage: inference.Usage{OutputTokens: 10_000}}, err
				})
			c := newConvener(t, runner, newReader(t, files(), changePatch()), tc.tokenCap)
			c.gate.(*MockGate).EXPECT().Decide(mock.Anything, mock.Anything, mock.Anything).Return(review.Verdict{}).Once()

			_, err := c.Review(t.Context(), Request{Change: change, BaseRevision: base})

			require.NoError(t, err)
			assert.Equal(t, persona.Budget{Tokens: tc.budget}, synthesizer.Budget)
		})
	}
}

func TestCurrency_IsThePricesOwnAndNoneWithoutPrices(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 500_000)
	c.model.Prices = &settings.Prices{Currency: "€"}
	assert.Equal(t, "€", c.currency())

	c.model.Prices = &settings.Prices{}
	assert.Equal(t, "$", c.currency(), "however the model's prices were built")

	c.model.Prices = nil
	assert.Empty(t, c.currency())
}
