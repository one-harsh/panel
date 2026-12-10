package history

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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
	for _, tool := range []tools.Tool{s.FileHistory(), s.Diff(), s.Blame()} {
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

func blamed(number int, text, revision, subject string) repository.BlamedLine {
	return repository.BlamedLine{Number: number, Text: text, Commit: repository.Commit{
		Revision: review.Revision(revision), Date: "2026-03-02T10:00:00+01:00", Author: "Ada", Subject: subject,
	}}
}

func TestBlame_ShowsEachCommitOnceAboveItsLinesAndCountsThemAsRead(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().File(mock.Anything, base, "a.go").Return([]byte(strings.Repeat("x\n", 10)), nil)
	reader.EXPECT().Blame(mock.Anything, base, "a.go", 2, 4).Return([]repository.BlamedLine{
		blamed(2, "if retried {", "0123456789abcdef", "Fix double charge on retry"),
		blamed(3, "\treturn", "0123456789abcdef", "Fix double charge on retry"),
		blamed(4, "}", "fedcba9876543210", "First"),
	}, nil)

	shown, err := run(t, s.Blame(), `{"path":"./a.go","start_line":2,"end_line":4,"at":"merge_base"}`)

	require.NoError(t, err)
	assert.Equal(t, "a.go at the merge base, lines 2–4 of 10, each under the commit that last changed it\n"+
		"0123456789ab 2026-03-02T10:00:00+01:00 Ada: Fix double charge on retry\n"+
		"     2\tif retried {\n"+
		"     3\t\treturn\n"+
		"fedcba987654 2026-03-02T10:00:00+01:00 Ada: First\n"+
		"     4\t}\n"+
		"Lines 5–10 are not shown; blame them with start_line 5.\n", shown)
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 4, At: review.SideMergeBase}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 4}))
}

func TestBlame_ALongFileIsBlamedInPagesAndALongLineIsCut(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().File(mock.Anything, head, "a.go").Return([]byte(strings.Repeat("x\n", 1000)), nil)
	reader.EXPECT().Blame(mock.Anything, head, "a.go", 1, maxBlameLines).Return([]repository.BlamedLine{
		blamed(1, strings.Repeat("y", maxBlameText+10), "c1", "First"),
	}, nil)

	shown, err := run(t, s.Blame(), `{"path":"a.go"}`)

	require.NoError(t, err)
	assert.Contains(t, shown, strings.Repeat("y", maxBlameText)+"…\n")
}

func TestBlame_AnEmptyFileSaysSo(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().File(mock.Anything, head, "empty.go").Return([]byte{}, nil)

	shown, err := run(t, s.Blame(), `{"path":"empty.go"}`)

	require.NoError(t, err)
	assert.Equal(t, "empty.go is empty.", shown)
}

func TestBlame_ABlameThatRunsTooLongIsCutShort(t *testing.T) {
	s, reader, _ := newToolset(t)
	s.blameTimeout = 10 * time.Millisecond
	reader.EXPECT().File(mock.Anything, head, "a.go").Return([]byte("x\n"), nil)
	reader.EXPECT().Blame(mock.Anything, head, "a.go", 1, 1).RunAndReturn(
		func(ctx context.Context, _ review.Revision, _ string, _, _ int) ([]repository.BlamedLine, error) {
			<-ctx.Done()
			return nil, &repository.ExitError{Code: -1, Stderr: "signal: killed"}
		})

	_, err := run(t, s.Blame(), `{"path":"a.go"}`)

	assert.ErrorContains(t, err, "ask for fewer lines")
}

func TestBlame_SaysWhyNothingCameBack(t *testing.T) {
	cases := map[string]struct {
		input   string
		content []byte
		missing error
		blame   []repository.BlamedLine
		failure error
		want    string
	}{
		"input it cannot read": {input: `{"path":1}`, want: "not what blame takes"},
		"an unknown side":      {input: `{"path":"a.go","at":"target"}`, want: "at must be head or merge_base"},
		"no such file":         {input: `{"path":"a.go"}`, missing: repository.ErrNotFound, want: "a.go does not exist at the change's head"},
		"beyond its end":       {input: `{"path":"a.go","start_line":5}`, content: []byte("x\n"), want: "no line 5"},
		"a failed blame":       {input: `{"path":"a.go"}`, content: []byte("x\n"), failure: assert.AnError, want: assert.AnError.Error()},
		"a blame of nothing":   {input: `{"path":"a.go"}`, content: []byte("x\n"), want: "blame returned no lines"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, reader, _ := newToolset(t)
			if c.content != nil || c.missing != nil {
				reader.EXPECT().File(mock.Anything, head, "a.go").Return(c.content, c.missing)
			}
			if c.content != nil && !strings.Contains(c.input, "start_line") {
				reader.EXPECT().Blame(mock.Anything, head, "a.go", 1, 1).Return(c.blame, c.failure)
			}

			_, err := run(t, s.Blame(), c.input)

			assert.ErrorContains(t, err, c.want)
		})
	}
}
