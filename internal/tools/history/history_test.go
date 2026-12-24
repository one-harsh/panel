package history

import (
	"context"
	"encoding/json"
	"fmt"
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
	tip  = review.Revision("tip")
)

func newToolset(t *testing.T) (*Toolset, *repository.MockReader, *tools.Reads) {
	reader := repository.NewMockReader(t)
	reads := tools.NewReads()
	return New(reader, tools.Trees{Standing: review.Standing{Head: head, MergeBase: base, Target: "main"}, Base: tip}, reads), reader, reads
}

func run(t *testing.T, tool tools.Tool, input string) (string, error) {
	t.Helper()
	return tool.Run(t.Context(), json.RawMessage(input))
}

func TestToolset_EveryToolReadsAndTakesAJSONObject(t *testing.T) {
	s, _, _ := newToolset(t)
	for _, tool := range []tools.Tool{s.FileHistory(), s.Diff(), s.Blame(), s.ShowCommit()} {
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
	reader.EXPECT().Diff(mock.Anything, base, head, []string{"a.go"}, repository.DiffContext{Lines: tools.ContextLines}).Return(repository.Patch{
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
		`{}`:                                  {Lines: tools.ContextLines},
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
		"an unknown side":      {input: `{"path":"a.go","at":"target"}`, want: "at must be head, merge_base or base"},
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

const fullHash = review.Revision("0123456789abcdef0123456789abcdef01234567")

func shownCommit(parents ...review.Revision) repository.ShownCommit {
	return repository.ShownCommit{
		Commit:  repository.Commit{Revision: fullHash, Date: "2026-03-02T10:00:00+01:00", Author: "Ada", Subject: "Fix double charge"},
		Message: "Fix double charge\n\nA retry charged twice.",
		Parents: parents,
		Patch:   repository.Patch{Text: patchText, New: []review.CodeRef{{Path: "a.go", StartLine: 4, EndLine: 6}}},
	}
}

// A past commit is context, so nothing it shows counts as read.
func TestShowCommit_ShowsACommitInTheChangesHistory(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().Resolve(mock.Anything, "0123456789ab").Return(fullHash, nil)
	reader.EXPECT().IsAncestor(mock.Anything, fullHash, head).Return(true, nil)
	reader.EXPECT().Show(mock.Anything, fullHash, []string{"a.go"}, repository.DiffContext{Lines: tools.ContextLines}).
		Return(shownCommit("fedcba9876543210"), nil)

	shown, err := run(t, s.ShowCommit(), `{"commit":" 0123456789AB ","paths":["./a.go"]}`)

	require.NoError(t, err)
	assert.Equal(t, "commit "+string(fullHash)+"\n"+
		"Parent: fedcba987654\n"+
		"Author: Ada, 2026-03-02T10:00:00+01:00\n\n"+
		"    Fix double charge\n\n"+
		"    A retry charged twice.\n\n"+patchText, shown)
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 4, EndLine: 4}))
}

func TestShowCommit_SaysWhatKindOfCommitAndDiffItIs(t *testing.T) {
	cases := map[string]struct {
		shown repository.ShownCommit
		input string
		want  string
	}{
		"a root":  {shownCommit(), `{"commit":"0123"}`, "A root commit, with no parent; its diff is everything it added.\n"},
		"a merge": {shownCommit("aaaa", "bbbb"), `{"commit":"0123"}`, "Parents: aaaa, bbbb. A merge; its diff is against its first parent.\n"},
		"no change to the paths": {func() repository.ShownCommit { c := shownCommit("aaaa"); c.Patch = repository.Patch{}; return c }(),
			`{"commit":"0123","paths":["a.go","b.go"]}`, "It left a.go, b.go as they were.\n"},
		"no change at all": {func() repository.ShownCommit { c := shownCommit("aaaa"); c.Patch = repository.Patch{}; return c }(),
			`{"commit":"0123"}`, "It changed no file.\n"},
		"a diff too long": {func() repository.ShownCommit {
			c := shownCommit("aaaa")
			c.Patch = repository.Patch{Text: strings.Repeat("x", maxDiffBytes+1)}
			return c
		}(), `{"commit":"0123"}`, "name fewer paths"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, reader, _ := newToolset(t)
			reader.EXPECT().Resolve(mock.Anything, "0123").Return(fullHash, nil)
			reader.EXPECT().IsAncestor(mock.Anything, fullHash, head).Return(true, nil)
			reader.EXPECT().Show(mock.Anything, fullHash, mock.Anything, mock.Anything).Return(c.shown, nil)

			shown, err := run(t, s.ShowCommit(), c.input)

			require.NoError(t, err)
			assert.Contains(t, shown, c.want)
			assert.Contains(t, shown, "    Fix double charge\n")
		})
	}
}

// Only a hash names a commit: a branch name moves, and a name with a dash
// could be read as an option.
func TestShowCommit_RefusesWhatIsNotAHashInTheChangesHistory(t *testing.T) {
	for _, input := range []string{`{"commit":"main"}`, `{"commit":"--output=x"}`, `{"commit":"012"}`, `{"commit":"HEAD~1"}`} {
		s, _, _ := newToolset(t)
		_, err := run(t, s.ShowCommit(), input)
		assert.ErrorContains(t, err, "is not a commit's hash", input)
	}

	s, reader, _ := newToolset(t)
	reader.EXPECT().Resolve(mock.Anything, "aaaa").Return("", repository.ErrUnknownRef)
	reader.EXPECT().Resolve(mock.Anything, "bbbb").Return("", assert.AnError)
	reader.EXPECT().Resolve(mock.Anything, "cccc").Return("cccc1", nil)
	reader.EXPECT().Resolve(mock.Anything, "dddd").Return("dddd1", nil)
	reader.EXPECT().Resolve(mock.Anything, "eeee").Return("eeee1", nil)
	reader.EXPECT().IsAncestor(mock.Anything, review.Revision("cccc1"), head).Return(false, nil)
	reader.EXPECT().IsAncestor(mock.Anything, review.Revision("dddd1"), head).Return(false, assert.AnError)
	reader.EXPECT().IsAncestor(mock.Anything, review.Revision("eeee1"), head).Return(true, nil)
	reader.EXPECT().Show(mock.Anything, review.Revision("eeee1"), []string(nil), mock.Anything).Return(repository.ShownCommit{}, assert.AnError)

	_, err := run(t, s.ShowCommit(), `{"commit":"aaaa"}`)
	assert.ErrorContains(t, err, "no commit is named aaaa")
	_, err = run(t, s.ShowCommit(), `{"commit":"bbbb"}`)
	assert.ErrorIs(t, err, assert.AnError)
	_, err = run(t, s.ShowCommit(), `{"commit":"cccc"}`)
	assert.ErrorContains(t, err, "cccc is not in the change's history")
	_, err = run(t, s.ShowCommit(), `{"commit":"dddd"}`)
	assert.ErrorIs(t, err, assert.AnError)
	_, err = run(t, s.ShowCommit(), `{"commit":"eeee"}`)
	assert.ErrorIs(t, err, assert.AnError)
	_, err = run(t, s.ShowCommit(), `{"commit":1}`)
	assert.ErrorContains(t, err, "not what show_commit takes")
}

func mapped(sizes ...int) tools.Blocks {
	var blocks tools.Blocks
	for i, size := range sizes {
		blocks = append(blocks, tools.Block{Number: fmt.Sprintf("h%d", i+1), Path: "a.txt", Header: "diff --git a/a.txt b/a.txt\n",
			Text: "@@ -0,0 +1,1 @@\n" + strings.Repeat("+x\n", size/3)})
	}
	return blocks
}

func TestReadBlocks_ShowsEachBlockNamedOnceInTheDiffsOrder(t *testing.T) {
	s, _, _ := newToolset(t)
	blocks := mapped(3, 3, 3, 3)

	shown, err := run(t, s.ReadBlocks(blocks), `{"blocks":["h2-h3","h1","h3"]}`)

	require.NoError(t, err)
	assert.Equal(t, blocks[:3].Show(), shown)
}

func TestReadBlocks_SaysWhatPastItsAllowanceIsNotShown(t *testing.T) {
	s, _, _ := newToolset(t)
	blocks := mapped(20<<10, 20<<10, 20<<10, 100<<10, 3)

	shown, err := run(t, s.ReadBlocks(blocks), `{"blocks":["h1-h4"]}`)
	require.NoError(t, err)
	assert.Equal(t, blocks[:2].Show()+"Nothing from h3 on is shown, past what one call returns; read it with another.\n", shown)

	shown, err = run(t, s.ReadBlocks(blocks), `{"blocks":["h4","h5"]}`)
	require.NoError(t, err)
	assert.Less(t, len(shown), maxDiffBytes+200)
	assert.Contains(t, shown, "\n+x\nOnly the start of h4 is shown; read the rest of a.txt with read_file.\nNothing from h5 on is shown")
}

// Both blocks fit in the limit only if the "[h2]" label is not counted.
func TestReadBlocks_WhatFitsOnlyWithoutItsNumbersIsNotCut(t *testing.T) {
	s, _, _ := newToolset(t)
	first := tools.Block{Number: "h1", Path: "a.txt", Text: strings.Repeat("+a\n", 8<<10)}
	left := maxDiffBytes - len(tools.Blocks{first}.Show())
	blocks := tools.Blocks{first, {Number: "h2", Path: "b.txt", Text: strings.Repeat("x", left-1) + "\n"}}

	shown, err := run(t, s.ReadBlocks(blocks), `{"blocks":["h1-h2"]}`)

	require.NoError(t, err)
	assert.Equal(t, blocks[:1].Show()+"Nothing from h2 on is shown, past what one call returns; read it with another.\n", shown)
}

func TestReadBlocks_RefusesWhatPanelNeverIssued(t *testing.T) {
	s, _, _ := newToolset(t)
	for input, reason := range map[string]string{
		`{"blocks":["h1","h1-h40"]}`: `"h1-h40" is not a number in the map`,
		`{"blocks":["a.txt"]}`:       `"a.txt" is not a number in the map`,
		`{"blocks":[]}`:              "name at least one block",
		`{"blocks":"h1"}`:            "the input is not what read_blocks takes",
	} {
		_, err := run(t, s.ReadBlocks(mapped(3)), input)
		assert.ErrorContains(t, err, reason, input)
	}
}

func TestReadBlocks_ABlockWithNoWholeLineToShowIsNotShown(t *testing.T) {
	s, _, _ := newToolset(t)
	for name, header := range map[string]string{"under its header": "diff --git a/min.js b/min.js\n", "alone": ""} {
		t.Run(name, func(t *testing.T) {
			long := tools.Block{Number: "h1", Path: "min.js", Header: header, Text: "@@ -0,0 +1,1 @@\n+" + strings.Repeat("x", maxDiffBytes) + "\n"}

			shown, err := run(t, s.ReadBlocks(tools.Blocks{long, {Number: "h2", Text: "@@ -1,1 +1,1 @@\n"}}), `{"blocks":["h1-h2"]}`)

			require.NoError(t, err)
			assert.Equal(t, "h1 is not shown, as no line of it ends within the 48 KiB one call returns; read min.js with read_file instead.\n"+
				"Nothing from h2 on is shown, past what one call returns; read it with another.\n", shown)
		})
	}
}
