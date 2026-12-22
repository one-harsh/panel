package convener

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/rules/settings"
	"github.com/one-harsh/panel/internal/tools"
)

// A runner whose personas each end without finishing, recording what each
// was assigned.
func recording(t *testing.T, during func(persona.Assignment)) (*MockRunner, func() []persona.Assignment) {
	var mu sync.Mutex
	var given []persona.Assignment
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
			mu.Lock()
			given = append(given, a)
			mu.Unlock()
			if during != nil {
				during(a)
			}
			return persona.Result{Shortfall: "its budget ran out before it finished"}, nil
		}).Maybe()
	return runner, func() []persona.Assignment {
		mu.Lock()
		defer mu.Unlock()
		return append([]persona.Assignment(nil), given...)
	}
}

// Lenses share what the Synthesizer's share and the closing reserve, 5% of
// the cap, leave; each may wait on the review's pool for more.
func TestExamine_EachLensIsGivenItsShareOfWhatIsLeft(t *testing.T) {
	for name, tc := range map[string]struct {
		tokenCap, share int
	}{
		"plenty": {1_040_000, lensTokens},
		// 70,000 less the Synthesizer's 40,000 and 3,500 held for closing,
		// over three lenses.
		"not so much": {70_000, 8_833},
	} {
		t.Run(name, func(t *testing.T) {
			runner, given := recording(t, nil)
			c := newConvener(t, runner, newReader(t, files(), changePatch()), tc.tokenCap)

			r := afterPlan(partitionPlan(), time.Time{})
			err := c.examine(t.Context(), r)

			require.NoError(t, err)
			require.Len(t, given(), 3)
			for _, a := range given() {
				assert.Equal(t, "specialist", a.Persona)
				assert.Equal(t, "some-model", a.Model)
				assert.Equal(t, "medium", a.Effort)
				assert.Equal(t, persona.Budget{Tokens: tc.share}, a.Budget)
				assert.NotNil(t, a.Pool)
				assert.Equal(t, settings.DefaultCacheLifetime-settings.KeepAliveMargin, a.KeepAlive)
			}
		})
	}
}

func TestExamine_TheLensesShareWhatTheScoutLeftOfTheCap(t *testing.T) {
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 160_000)
	r := afterPlan(partitionPlan(), time.Time{})
	r.used = []spent{{persona: "scout", result: persona.Result{Usage: inference.Usage{InputTokens: 20_000, CachedTokens: 50_000, CacheWriteTokens: 4_000, OutputTokens: 6_000}}}}

	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	require.Len(t, given(), 3)
	for _, a := range given() {
		assert.Equal(t, 27_333, a.Budget.Tokens, "160,000 less the Synthesizer's 40,000, the 8,000 held for closing and the Scout's 30,000, over three lenses; what it reused is not charged")
	}
}

func TestExamine_ALensThatDoesNotFinishIsAShortfallOverItsPartition(t *testing.T) {
	runner, _ := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	assert.Equal(t, []review.Shortfall{
		{Partition: "p1", Lens: review.LensCorrectness, Hunks: []review.Hunk{editOrders, newTest}, Reason: "its budget ran out before it finished"},
		{Partition: "p1", Lens: review.LensSecurity, Hunks: []review.Hunk{editOrders, newTest}, Reason: "its budget ran out before it finished"},
		{Partition: "p2", Lens: review.LensIntentAndScope, Hunks: []review.Hunk{addY}, Reason: "its budget ran out before it finished"},
	}, r.shortfalls)
	assert.Len(t, r.used, 3)
	assert.Empty(t, r.findings)
}

func TestExamine_NothingLeftForTheLensesIsAShortfallForEach(t *testing.T) {
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 2+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	assert.Empty(t, given())
	require.Len(t, r.shortfalls, 3)
	for _, shortfall := range r.shortfalls {
		assert.Equal(t, "the budget left nothing for it", shortfall.Reason)
	}
	assert.Empty(t, r.used)
}

func TestExamine_EachLensStopsExaminingAtTheReviewsTime(t *testing.T) {
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), fixed.Add(time.Hour))
	r.until.planned = fixed.Add(20 * time.Minute)
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	require.Len(t, given(), 3)
	for _, a := range given() {
		assert.Equal(t, fixed.Add(time.Hour), a.Budget.Until)
		assert.True(t, a.Budget.Awaited.IsZero(), "only the Scout is waited on")
	}
}

// Nothing is silently lost: a lens the review's time leaves no room for is
// not started, and says why.
func TestExamine_ALensThatWouldStartPastTheReviewsTimeIsNotStarted(t *testing.T) {
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), fixed)
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	assert.Empty(t, given())
	require.Len(t, r.shortfalls, 3)
	for _, shortfall := range r.shortfalls {
		assert.Equal(t, "the review ran out of time", shortfall.Reason)
		assert.NotEmpty(t, shortfall.Hunks)
	}
	assert.Empty(t, r.used)
}

func TestExamine_APartitionWhoseMaterialCannotBePreparedIsAShortfall(t *testing.T) {
	broken := changePatch()
	broken.Hunks = broken.Hunks[1:]
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), broken), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	require.Len(t, given(), 1, "only p2 could be prepared")
	assert.Equal(t, review.PartitionID("p2"), given()[0].Partition)
	assert.Contains(t, r.shortfalls[0].Reason, "its material could not be prepared")
	assert.Equal(t, review.PartitionID("p1"), r.shortfalls[0].Partition)
}

func TestExamine_APartitionsOtherLensesStartOnceTheFirstHasAnswered(t *testing.T) {
	var mu sync.Mutex
	var events []string
	note := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}
	runner, _ := recording(t, func(a persona.Assignment) {
		if a.Partition != "p1" {
			return
		}
		note(string(a.Lens) + " started")
		if a.Answered != nil {
			time.Sleep(20 * time.Millisecond)
			note(string(a.Lens) + " answered")
			a.Answered()
		}
	})
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	assert.Equal(t, []string{"correctness started", "correctness answered", "security started"}, events)
}

func TestExamine_AFirstLensThatNeverAnswersStillLetsTheRestStart(t *testing.T) {
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	assert.Len(t, given(), 3)
}

func TestExamine_NoMoreThanEightAssignmentsRunAtOnce(t *testing.T) {
	var mu sync.Mutex
	running, most := 0, 0
	runner, given := recording(t, func(a persona.Assignment) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		if a.Answered != nil {
			a.Answered()
		}
		time.Sleep(10 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
	})
	every := []review.Lens{review.LensCorrectness, review.LensSecurity, review.LensIntentAndScope, review.LensTests}
	plan := review.Plan{Partitions: []review.Partition{
		{ID: "p1", Hunks: []review.Hunk{editOrders}, Lenses: every},
		{ID: "p2", Hunks: []review.Hunk{addY}, Lenses: every},
		{ID: "p3", Hunks: []review.Hunk{newTest}, Lenses: every},
	}}
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 10_000_000+synthesizerTokens)

	r := afterPlan(plan, time.Time{})
	err := c.examine(t.Context(), r)

	require.NoError(t, err)
	assert.Len(t, given(), 12)
	assert.LessOrEqual(t, most, maxAtOnce)
}

func TestExamine_ALensThatCannotRunIsAnError(t *testing.T) {
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{}, errors.New("an assignment names its model")).Maybe()
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(t.Context(), r)

	assert.ErrorContains(t, err, "an assignment names its model")
}

func TestExamine_ACancelledReviewIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	runner, _ := recording(t, func(persona.Assignment) { cancel() })
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(ctx, r)

	assert.ErrorIs(t, err, context.Canceled)
}

func TestExamine_APartitionThatCannotBeReadOnACancelledReviewIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	reader := repository.NewMockReader(t)
	reader.EXPECT().Diff(mock.Anything, base, head, mock.Anything, mock.Anything).Return(repository.Patch{}, context.Canceled)
	c := newConvener(t, NewMockRunner(t), reader, 1_000_000+synthesizerTokens)

	r := afterPlan(partitionPlan(), time.Time{})
	err := c.examine(ctx, r)

	assert.ErrorIs(t, err, context.Canceled)
}

// The plan decides what is too large, so a partition it accepted is examined
// even where its diff, made again from its own paths, comes out larger.
func TestExamine_OnlyAPartitionThePlanFoundTooLargeIsNotExamined(t *testing.T) {
	grown := changePatch()
	grown.Text += "+" + strings.Repeat("x", 2*tools.MaxPartitionBytes) + "\n"
	surveyed, err := opening.PrepareSurvey(opening.Survey{Diff: grown, Hunks: []review.Hunk{editOrders, addY, newClient, newTest}, Rules: rules.Merge(rules.Operator{}, rules.Repository{})})
	require.NoError(t, err)
	require.NotEmpty(t, surveyed.Mapped())
	runner, given := recording(t, nil)
	c := newConvener(t, runner, newReader(t, files(), grown), 1_000_000)
	r := afterPlan(partitionPlan(), time.Time{})
	r.surveyed, r.planned.TooLarge = surveyed, []review.PartitionID{"p2"}

	require.NoError(t, c.examine(t.Context(), r))

	require.Len(t, given(), 2)
	for _, assignment := range given() {
		assert.Equal(t, review.PartitionID("p1"), assignment.Partition)
	}
	last := r.shortfalls[len(r.shortfalls)-1]
	assert.Equal(t, review.PartitionID("p2"), last.Partition)
	assert.Equal(t, "its material could not be prepared: its one block is over the 256 KiB of diff a Specialist can be given", last.Reason)
}
