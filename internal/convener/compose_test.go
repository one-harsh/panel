package convener

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

var (
	advisory = review.Finding{
		ID: "p1-correctness-1", Lens: review.LensCorrectness, Severity: review.SeverityAdvisory,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Substance: review.Substance{Problem: "a", Impact: "i", Remedy: "r"},
	}
	blocking = review.Finding{
		ID: "p1-security-1", Lens: review.LensSecurity, Severity: review.SeverityBlocking,
		Anchor: review.Anchor{Kind: review.AnchorChange}, Substance: review.Substance{Problem: "b", Impact: "i", Remedy: "r"},
	}
)

func TestCompose_WithNoFindingsTheSynthesizerIsNotRun(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 500_000+synthesizerTokens)

	r := afterExamining(nil, time.Time{})
	err := c.compose(t.Context(), r)

	require.NoError(t, err)
	assert.Equal(t, afterExamining(nil, time.Time{}), r)
}

func TestCompose_ASynthesizerThatDoesNotFinishLeavesTheFindingsUnmerged(t *testing.T) {
	runner := NewMockRunner(t)
	var given persona.Assignment
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
			given = a
			return persona.Result{Shortfall: "its model refused to continue"}, nil
		}).Once()
	c := newConvener(t, runner, repository.NewMockReader(t), 500_000+synthesizerTokens)
	findings := []review.Finding{advisory, blocking}

	r := afterExamining(findings, fixed.Add(time.Minute))
	err := c.compose(t.Context(), r)

	require.NoError(t, err)
	assert.Equal(t, "medium", given.Effort)
	assert.Equal(t, findings, r.findings)
	assert.Empty(t, r.summary)
	assert.Equal(t, []review.Shortfall{{Reason: "the Synthesizer did not finish, so the findings are not merged: its model refused to continue"}}, r.shortfalls)
	require.Len(t, r.used, 1)
	assert.Equal(t, "synthesizer", r.used[0].persona)
	assert.Equal(t, `<assignment role="synthesizer"/>`, given.Task)
	assert.Equal(t, persona.Budget{Tokens: 44_000, Turns: synthesizerTurns, Until: fixed.Add(time.Minute)}, given.Budget)
	assert.Equal(t, 9_600, given.MaxOutputTokens)
}

func TestCompose_TheSynthesizersReplyAndBudgetGrowWithTheFindings(t *testing.T) {
	for name, tc := range map[string]struct {
		findings, spare, budget, reply int
	}{
		"one finding":                       {1, 500_000, 42_000, 8_800},
		"twenty-one findings":               {21, 500_000, 82_000, 24_800},
		"more than the ceiling allows":      {40, 500_000, 120_000, synthesizerOutputCeiling},
		"no more than the Specialists left": {21, 5_000, 45_000, 24_800},
		"nothing left past what is held":    {21, 0, synthesizerTokens, 24_800},
	} {
		t.Run(name, func(t *testing.T) {
			runner := NewMockRunner(t)
			var given persona.Assignment
			runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
					given = a
					return persona.Result{Shortfall: "its model refused to continue"}, nil
				}).Once()
			c := newConvener(t, runner, repository.NewMockReader(t), tc.spare+synthesizerTokens)
			findings := make([]review.Finding, tc.findings)
			for i := range findings {
				findings[i] = advisory
				findings[i].ID = review.FindingID(fmt.Sprintf("p1-correctness-%d", i+1))
			}

			r := afterExamining(findings, time.Time{})
			err := c.compose(t.Context(), r)

			require.NoError(t, err)
			assert.Equal(t, persona.Budget{Tokens: tc.budget, Turns: synthesizerTurns}, given.Budget)
			assert.Equal(t, tc.reply, given.MaxOutputTokens)
		})
	}
}

func TestCompose_ASynthesizerThatCannotRunIsAnError(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{}, context.Canceled).Once()
	c := newConvener(t, runner, repository.NewMockReader(t), 500_000+synthesizerTokens)

	r := afterExamining([]review.Finding{advisory}, time.Time{})
	err := c.compose(t.Context(), r)

	assert.ErrorIs(t, err, context.Canceled)
}

func origin(f review.Finding) review.Origin {
	return review.Origin{ID: f.ID, Lens: f.Lens, Severity: f.Severity, Anchor: f.Anchor, Substance: f.Substance}
}

func TestIntact_AcceptsFindingsKeptOrMergedWhole(t *testing.T) {
	mergedWhole := advisory
	mergedWhole.Severity = review.SeverityBlocking
	mergedWhole.MergedFrom = []review.Origin{origin(advisory), origin(blocking)}

	assert.NoError(t, intact([]review.Finding{advisory, blocking}, []review.Finding{advisory, blocking}))
	assert.NoError(t, intact([]review.Finding{advisory, blocking}, []review.Finding{mergedWhole}))
}

func TestIntact_RefusesAFindingDroppedSoftenedOrAltered(t *testing.T) {
	recorded := []review.Finding{advisory, blocking}
	merged := func(change func(*review.Finding)) []review.Finding {
		f := advisory
		f.Severity = review.SeverityBlocking
		f.MergedFrom = []review.Origin{origin(advisory), origin(blocking)}
		change(&f)
		return []review.Finding{f}
	}
	reworded := blocking
	reworded.Substance.Problem = "softer"
	unknown := advisory
	unknown.ID = "p9-tests-1"

	for name, tc := range map[string]struct {
		reviewed []review.Finding
		want     string
	}{
		"one dropped":                {[]review.Finding{advisory}, "p1-security-1 was dropped"},
		"one shown twice":            {[]review.Finding{advisory, blocking, blocking}, "p1-security-1 appears more than once"},
		"one never recorded":         {[]review.Finding{advisory, blocking, unknown}, "p9-tests-1 was never recorded"},
		"one changed without merge":  {[]review.Finding{advisory, reworded}, "p1-security-1 changed without being merged"},
		"a merge softer than member": {merged(func(f *review.Finding) { f.Severity = review.SeverityAdvisory }), "less severe than its member p1-security-1"},
		"a member reworded": {merged(func(f *review.Finding) { f.MergedFrom[1].Substance.Problem = "softer" }),
			"does not carry p1-security-1 as it was recorded"},
		"a lead outside its merge": {merged(func(f *review.Finding) { f.MergedFrom = []review.Origin{origin(blocking)} }),
			"p1-correctness-1 is not one of its own members"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorContains(t, intact(recorded, tc.reviewed), tc.want)
		})
	}
}
