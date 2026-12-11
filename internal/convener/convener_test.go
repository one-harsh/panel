package convener

import (
	"context"
	"errors"
	"testing"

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

func TestReview_AScoutThatDoesNotPlanReviewsNothing(t *testing.T) {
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
					return persona.Result{Shortfall: "its model refused to continue"}, nil
				}).Once()
			c := newConvener(t, runner, newReader(t, files(), changePatch()), tc.tokenCap)

			_, err := c.Review(t.Context(), Request{Change: change})

			require.ErrorIs(t, err, ErrNotPlanned)
			assert.ErrorContains(t, err, "its model refused to continue")
			assert.Equal(t, "scout", given.Persona)
			assert.Equal(t, "some-model", given.Model)
			assert.Equal(t, "medium", given.Effort)
			assert.Equal(t, `<assignment role="scout"/>`, given.Task)
			assert.Equal(t, persona.Budget{Tokens: tc.scoutTokens, Turns: scoutTurns}, given.Budget)
		})
	}
}

func TestReview_AScoutThatCannotRunIsAnError(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{}, context.Canceled).Once()
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000)

	_, err := c.Review(t.Context(), Request{Change: change})

	assert.ErrorIs(t, err, context.Canceled)
}

func TestReview_ACapNoLargerThanWhatIsHeldBackReviewsNothing(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), synthesizerTokens)

	_, err := c.Review(t.Context(), Request{Change: change})

	assert.ErrorContains(t, err, "leaves nothing past")
}

func TestReview_AReaderThatFailsReviewsNothing(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Hunks(mock.Anything, base, head).Return(nil, errors.New("git is gone"))
	c := newConvener(t, NewMockRunner(t), reader, 500_000)

	_, err := c.Review(t.Context(), Request{Change: change})

	assert.ErrorContains(t, err, "git is gone")
}

func TestLeftOutRisks_FlagsEachFileFromTheRules(t *testing.T) {
	risks := leftOutRisks([]declare.LeftOut{{Path: "gen/x_pb2.py", Source: "proto/x.proto"}})

	assert.Equal(t, []review.RiskFlag{{
		Source: review.RiskFromRules, Category: "left_out_as_generated",
		Reason: "gen/x_pb2.py was left out of the review as generated from proto/x.proto, on the Scout's judgement",
	}}, risks)
	assert.Empty(t, leftOutRisks(nil))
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
		"an unknown side":          {review.CodeRef{Path: "proto/x.proto", StartLine: 1, EndLine: 1, At: "tip"}, `at must be head or merge_base, not "tip"`},
	} {
		t.Run(name, func(t *testing.T) {
			got := c.excerpt(t.Context(), standing, tc.ref)

			assert.Equal(t, tc.ref, got.Ref)
			assert.Empty(t, got.Lines)
			assert.Equal(t, tc.want, got.Unread)
		})
	}

	got := c.excerpt(t.Context(), standing, review.CodeRef{Path: "proto/x.proto", StartLine: 2, EndLine: 2})
	assert.Equal(t, []string{"message Y {}"}, got.Lines)
	assert.Empty(t, got.Unread)
}

func TestReview_AnEmptyChangeIsNotReviewed(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), newReaderOf(t, files(), repository.Patch{}, nil), 500_000)

	_, err := c.Review(t.Context(), Request{Change: change})

	require.ErrorIs(t, err, ErrNothingToReview)
	assert.ErrorContains(t, err, "head adds nothing to main")
}

func TestReview_AChangeWhollyExcludedByRuleRunsNoPersona(t *testing.T) {
	regenerated := review.Hunk{Path: "gen/x_pb2.py", OldStart: 2, OldLines: 1, NewStart: 2, NewLines: 1}
	tree := files()
	tree[base]["gen/x_pb2.py"] = "# Generated by the protocol buffer compiler.  DO NOT EDIT!\nY = 1\n"
	tree[head]["gen/x_pb2.py"] = "# Generated by the protocol buffer compiler.  DO NOT EDIT!\nY = 2\n"
	patch := repository.Patch{
		Text: "diff --git a/gen/x_pb2.py b/gen/x_pb2.py\n--- a/gen/x_pb2.py\n+++ b/gen/x_pb2.py\n@@ -1,2 +1,2 @@\n" +
			" # Generated by the protocol buffer compiler.  DO NOT EDIT!\n-Y = 1\n+Y = 2\n",
		Old:   []review.CodeRef{{Path: "gen/x_pb2.py", StartLine: 1, EndLine: 2}},
		New:   []review.CodeRef{{Path: "gen/x_pb2.py", StartLine: 1, EndLine: 2}},
		Hunks: []review.Hunk{{Path: "gen/x_pb2.py", OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 2}},
	}
	c := newConvener(t, NewMockRunner(t), newReaderOf(t, tree, patch, []review.Hunk{regenerated}), 500_000)
	clean := review.Verdict{Outcome: review.OutcomeApprovableClean, Holds: []review.Outcome{review.OutcomeApprovableClean}}
	c.gate.(*MockGate).EXPECT().Decide([]review.Finding(nil), []review.RiskFlag(nil), review.Coverage{}).Return(clean).Once()

	artifact, err := c.Review(t.Context(), Request{Change: change})

	require.NoError(t, err)
	assert.Empty(t, artifact.Plan.Partitions)
	require.Len(t, artifact.Plan.Excluded, 1)
	assert.Equal(t, regenerated, artifact.Plan.Excluded[0].Hunk)
	assert.Empty(t, artifact.Usage)
	assert.Equal(t, clean, artifact.Verdict)
}
