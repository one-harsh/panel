package scenarios

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/tools"
)

func TestSurvey_EveryHunkOfARealChangeHasExactlyOneNumber(t *testing.T) {
	fixture, mergeBase := changeUnderReview(t)
	reader := repository.NewGit(fixture.Dir, repository.Exec{}, logging.Nop())
	ctx := t.Context()
	head, err := reader.Resolve(ctx, "change")
	require.NoError(t, err)
	hunks, err := reader.Hunks(ctx, mergeBase, head)
	require.NoError(t, err)
	diff, err := reader.Diff(ctx, mergeBase, head, nil, repository.DiffContext{Lines: tools.ContextLines})
	require.NoError(t, err)

	surveyed, err := opening.PrepareSurvey(opening.Survey{Diff: diff, Hunks: hunks, Rules: rules.Merge(rules.Operator{}, rules.Repository{})})
	require.NoError(t, err)

	var numbered []review.Hunk
	for _, within := range surveyed.Hunks() {
		numbered = append(numbered, within...)
	}
	assert.ElementsMatch(t, hunks, numbered)
	assert.Len(t, surveyed.Hunks(), len(hunks)-1, "the two edits to near.txt are one block at three lines of context")
}
