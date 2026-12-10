package history

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	head = review.Revision("head")
	base = review.Revision("base")
)

func newToolset(t *testing.T) (*Toolset, *repository.MockReader, *tools.Reads) {
	reader := repository.NewMockReader(t)
	reads := tools.NewReads()
	return New(reader, review.Standing{Head: head, MergeBase: base, Target: "main"}, reads), reader, reads
}

func run(t *testing.T, tool tools.Tool, input string) (string, error) {
	t.Helper()
	return tool.Run(t.Context(), json.RawMessage(input))
}

func TestToolset_EveryToolReadsAndTakesAJSONObject(t *testing.T) {
	s, _, _ := newToolset(t)
	for _, tool := range []tools.Tool{s.FileHistory(), s.Diff()} {
		assert.Equal(t, tools.KindRead, tool.Kind, tool.Definition.Name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Definition.InputSchema, &schema), tool.Definition.Name)
		assert.Equal(t, "object", schema["type"], tool.Definition.Name)
	}
}

func TestFileHistory_ListsCommitsUpToItsLimit(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().History(mock.Anything, head, "a.go", defaultHistory).Return([]repository.Commit{
		{Revision: "0123456789abcdef", Date: "2026-12-08T10:00:00Z", Author: "Ada", Subject: "Fix the bound"},
	}, nil)
	reader.EXPECT().History(mock.Anything, head, "a.go", maxHistory).Return(nil, nil)

	shown, err := run(t, s.FileHistory(), `{"path":"./a.go"}`)
	require.NoError(t, err)
	assert.Equal(t, "0123456789ab 2026-12-08T10:00:00Z Ada: Fix the bound\n", shown)

	shown, err = run(t, s.FileHistory(), `{"path":"a.go","limit":500}`)
	require.NoError(t, err)
	assert.Equal(t, "No commit up to the change's head changed a.go.", shown)
}

func TestFileHistory_SaysWhyNothingCameBack(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().History(mock.Anything, head, "a.go", defaultHistory).Return(nil, assert.AnError)

	_, err := run(t, s.FileHistory(), `{"path":"a.go"}`)
	assert.ErrorIs(t, err, assert.AnError)

	_, err = run(t, s.FileHistory(), `{"path":1}`)
	assert.ErrorContains(t, err, "not what file_history takes")
}

const patchText = "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -4,3 +4,3 @@\n x\n-old\n+new\n x\n"

// The diff shows both sides, so its old lines count as read at the merge
// base and its new lines at the head.
func TestDiff_ShowsTheChangeAndCountsBothSidesAsRead(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().Diff(mock.Anything, base, head, []string{"a.go"}, repository.DiffContext{Lines: defaultContext}).Return(repository.Patch{
		Text: patchText,
		Old:  []review.CodeRef{{Path: "a.go", StartLine: 4, EndLine: 6}},
		New:  []review.CodeRef{{Path: "a.go", StartLine: 4, EndLine: 6}},
	}, nil)

	shown, err := run(t, s.Diff(), `{"paths":["./a.go",""]}`)

	require.NoError(t, err)
	assert.Equal(t, patchText, shown)
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 4, EndLine: 6, At: review.SideMergeBase}))
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 4, EndLine: 6}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 3, EndLine: 4}))
}

func TestDiff_TakesTheContextAskedFor(t *testing.T) {
	cases := map[string]repository.DiffContext{
		`{}`:                                  {Lines: defaultContext},
		`{"context":0}`:                       {Lines: 0},
		`{"context":20}`:                      {Lines: 20},
		`{"whole_function":true}`:             {Lines: 0, WholeFunction: true},
		`{"whole_function":true,"context":2}`: {Lines: 2, WholeFunction: true},
	}
	for input, around := range cases {
		t.Run(input, func(t *testing.T) {
			s, reader, _ := newToolset(t)
			reader.EXPECT().Diff(mock.Anything, base, head, []string(nil), around).Return(repository.Patch{Text: patchText}, nil)

			_, err := run(t, s.Diff(), input)

			require.NoError(t, err)
		})
	}
}

func TestDiff_SaysWhenThereIsNothingToShow(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Diff(mock.Anything, base, head, []string(nil), mock.Anything).Return(repository.Patch{}, nil)
	reader.EXPECT().Diff(mock.Anything, base, head, []string{"a.go", "b.go"}, mock.Anything).Return(repository.Patch{}, nil)

	shown, err := run(t, s.Diff(), `{}`)
	require.NoError(t, err)
	assert.Equal(t, "The change changes nothing.", shown)

	shown, err = run(t, s.Diff(), `{"paths":["a.go","b.go"]}`)
	require.NoError(t, err)
	assert.Equal(t, "The change leaves a.go, b.go as they were.", shown)
}

// A diff cut short would hold a hunk that no longer matches its header, so
// one too long is refused whole, and nothing of it counts as read.
func TestDiff_ATooLongDiffIsNotShown(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().Diff(mock.Anything, base, head, []string(nil), mock.Anything).Return(repository.Patch{
		Text: strings.Repeat("x", maxDiffBytes+1),
		New:  []review.CodeRef{{Path: "a.go", StartLine: 1, EndLine: 5}},
	}, nil)

	_, err := run(t, s.Diff(), `{}`)

	assert.ErrorContains(t, err, "name fewer paths")
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 1}))
}

func TestDiff_SaysWhyNothingCameBack(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Diff(mock.Anything, base, head, []string(nil), mock.Anything).Return(repository.Patch{}, assert.AnError)

	_, err := run(t, s.Diff(), `{}`)
	assert.ErrorIs(t, err, assert.AnError)

	_, err = run(t, s.Diff(), `{"context":-1}`)
	assert.ErrorContains(t, err, "context must be between 0 and 100 lines")

	_, err = run(t, s.Diff(), `{"paths":"a.go"}`)
	assert.ErrorContains(t, err, "not what diff takes")
}
