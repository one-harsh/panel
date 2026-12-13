package files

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

func lines(count int) string {
	var content strings.Builder
	for number := 1; number <= count; number++ {
		fmt.Fprintf(&content, "line %d\n", number)
	}
	return content.String()
}

func TestToolset_EveryToolReadsAndTakesAJSONObject(t *testing.T) {
	s, _, _ := newToolset(t)
	for _, tool := range []tools.Tool{s.ReadFile(), s.Search(), s.ListDirectory(), s.FindFiles()} {
		assert.Equal(t, tools.KindRead, tool.Kind, tool.Definition.Name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Definition.InputSchema, &schema), tool.Definition.Name)
		assert.Equal(t, "object", schema["type"], tool.Definition.Name)
	}
}

func TestReadFile_ShowsNumberedLinesAndCountsThemAsRead(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().File(mock.Anything, head, "a.go").Return([]byte("package a\n\nfunc A() {}\n"), nil)

	shown, err := run(t, s.ReadFile(), `{"path":"./a.go"}`)

	require.NoError(t, err)
	assert.Equal(t, "a.go at the change's head, lines 1–3 of 3\n     1\tpackage a\n     2\t\n     3\tfunc A() {}\n", shown)
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 3}))
}

// The code a change replaced is read at the merge base, and counts as read
// there only: the same line number at the head is other code.
func TestReadFile_ReadsTheMergeBaseAndCountsItAsReadThere(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().File(mock.Anything, base, "a.go").Return([]byte("package a\n"), nil)

	shown, err := run(t, s.ReadFile(), `{"path":"a.go","at":"merge_base"}`)

	require.NoError(t, err)
	assert.Equal(t, "a.go at the merge base, lines 1–1 of 1\n     1\tpackage a\n", shown)
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 1, At: review.SideMergeBase}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 1}))
}

// The project's notes are read at the base revision, and count as read there
// only, so a finding cites the copy that was read.
func TestReadFile_ReadsTheBaseRevisionAndCountsItAsReadThere(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().File(mock.Anything, tip, "AGENTS.md").Return([]byte("Round every amount.\n"), nil)

	shown, err := run(t, s.ReadFile(), `{"path":"AGENTS.md","at":"base"}`)

	require.NoError(t, err)
	assert.Equal(t, "AGENTS.md at the base revision, lines 1–1 of 1\n     1\tRound every amount.\n", shown)
	assert.True(t, reads.Covers(review.CodeRef{Path: "AGENTS.md", StartLine: 1, EndLine: 1, At: review.SideBase}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "AGENTS.md", StartLine: 1, EndLine: 1, At: review.SideMergeBase}))
}

func TestReadFile_ReadsARangeAndCountsOnlyThatAsRead(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().File(mock.Anything, head, "a.go").Return([]byte(lines(20)), nil)

	shown, err := run(t, s.ReadFile(), `{"path":"a.go","start_line":5,"end_line":7}`)

	require.NoError(t, err)
	assert.Contains(t, shown, "lines 5–7 of 20")
	assert.Contains(t, shown, "Lines 8–20 are not shown; read them with start_line 8.")
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 5, EndLine: 7}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 4, EndLine: 7}))
}

func TestReadFile_ALongFileComesBackInPages(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().File(mock.Anything, head, "a.go").Return([]byte(lines(1000)), nil)

	shown, err := run(t, s.ReadFile(), `{"path":"a.go"}`)

	require.NoError(t, err)
	assert.Contains(t, shown, fmt.Sprintf("lines 1–%d of 1000", maxLinesPerRead))
	assert.Contains(t, shown, fmt.Sprintf("read them with start_line %d", maxLinesPerRead+1))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: maxLinesPerRead, EndLine: maxLinesPerRead + 1}))
}

func TestReadFile_StopsAtItsSizeAllowanceButAlwaysMovesForward(t *testing.T) {
	s, reader, _ := newToolset(t)
	wide := strings.Repeat("x", maxBytesPerRead/3)
	huge := strings.Repeat("y", maxBytesPerRead*2)
	reader.EXPECT().File(mock.Anything, head, "wide.txt").Return([]byte(strings.Repeat(wide+"\n", 5)), nil)
	reader.EXPECT().File(mock.Anything, head, "huge.txt").Return([]byte(huge+"\nnext\n"), nil)

	shown, err := run(t, s.ReadFile(), `{"path":"wide.txt"}`)
	require.NoError(t, err)
	assert.Contains(t, shown, "lines 1–2 of 5")

	shown, err = run(t, s.ReadFile(), `{"path":"huge.txt"}`)
	require.NoError(t, err)
	assert.Contains(t, shown, "lines 1–1 of 2")
	assert.Contains(t, shown, "…")
	assert.LessOrEqual(t, len(shown), maxBytesPerRead+200)
}

func TestReadFile_SaysWhyNothingCameBack(t *testing.T) {
	cases := map[string]struct {
		input   string
		content []byte
		failure error
		want    string
	}{
		"no such file":          {`{"path":"gone.go"}`, nil, repository.ErrNotFound, "gone.go does not exist at the change's head"},
		"added by the change":   {`{"path":"new.go","at":"merge_base"}`, nil, repository.ErrNotFound, "new.go does not exist at the merge base"},
		"an unknown side":       {`{"path":"a.go","at":"target"}`, nil, nil, `at must be head, merge_base or base, not "target"`},
		"a directory":           {`{"path":"dir"}`, nil, repository.ErrNotAFile, "list_directory"},
		"a binary file":         {`{"path":"logo.png"}`, []byte("\x89PNG\x00"), nil, "binary"},
		"beyond its end":        {`{"path":"a.go","start_line":9}`, []byte(lines(3)), nil, "no line 9"},
		"a range the wrong way": {`{"path":"a.go","start_line":3,"end_line":2}`, []byte(lines(3)), nil, "comes before"},
		"input it cannot read":  {`{"path":7}`, nil, nil, "not what read_file takes"},
		"a read that failed":    {`{"path":"a.go"}`, nil, assert.AnError, assert.AnError.Error()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, reader, _ := newToolset(t)
			if c.content != nil || c.failure != nil {
				reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).Return(c.content, c.failure)
			}

			_, err := run(t, s.ReadFile(), c.input)

			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestReadFile_AnEmptyFileSaysSo(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().File(mock.Anything, head, "empty.go").Return([]byte{}, nil)

	shown, err := run(t, s.ReadFile(), `{"path":"empty.go"}`)

	require.NoError(t, err)
	assert.Equal(t, "empty.go is empty.", shown)
}

func TestSearch_ShowsMatchesAndCountsEachMatchedLineAsRead(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().Search(mock.Anything, head, "Fix").Return([]repository.Match{
		{Path: "a.go", Line: 4, Text: "// Fix it"},
		{Path: "b.go", Line: 9, Text: strings.Repeat("z", maxMatchLength+10)},
	}, nil)

	shown, err := run(t, s.Search(), `{"pattern":"Fix"}`)

	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(shown, "Matches at the change's head:\na.go:4: // Fix it\n"), shown)
	assert.Contains(t, shown, "b.go:9: "+strings.Repeat("z", maxMatchLength)+"…\n")
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 4, EndLine: 4}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 3, EndLine: 4}))
}

func TestSearch_SearchesTheMergeBaseAndCountsMatchesAsReadThere(t *testing.T) {
	s, reader, reads := newToolset(t)
	reader.EXPECT().Search(mock.Anything, base, "Old").Return([]repository.Match{{Path: "a.go", Line: 2, Text: "Old()"}}, nil)
	reader.EXPECT().Search(mock.Anything, base, "Gone").Return(nil, nil)

	shown, err := run(t, s.Search(), `{"pattern":"Old","at":"merge_base"}`)
	require.NoError(t, err)
	assert.Equal(t, "Matches at the merge base:\na.go:2: Old()\n", shown)
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 2, At: review.SideMergeBase}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 2}))

	shown, err = run(t, s.Search(), `{"pattern":"Gone","at":"merge_base"}`)
	require.NoError(t, err)
	assert.Equal(t, "No line matches Gone at the merge base.", shown)
}

func TestSearch_ShowsAtMostItsAllowanceAndSaysHowManyMore(t *testing.T) {
	s, reader, reads := newToolset(t)
	var many []repository.Match
	for line := 1; line <= maxSearchMatches+5; line++ {
		many = append(many, repository.Match{Path: "a.go", Line: line, Text: "x"})
	}
	reader.EXPECT().Search(mock.Anything, head, "x").Return(many, nil)

	shown, err := run(t, s.Search(), `{"pattern":"x"}`)

	require.NoError(t, err)
	assert.Contains(t, shown, "5 more matches are not shown")
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: maxSearchMatches + 1, EndLine: maxSearchMatches + 1}))
}

func TestSearch_NoMatchIsAnAnswer(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Search(mock.Anything, head, "absent").Return(nil, nil)

	shown, err := run(t, s.Search(), `{"pattern":"absent"}`)

	require.NoError(t, err)
	assert.Equal(t, "No line matches absent at the change's head.", shown)
}

func TestSearch_ASearchThatRunsTooLongIsCutShort(t *testing.T) {
	s, reader, _ := newToolset(t)
	s.searchTimeout = 10 * time.Millisecond
	killed := &repository.ExitError{Code: -1, Stderr: "signal: killed"}
	reader.EXPECT().Search(mock.Anything, head, "slow").RunAndReturn(
		func(ctx context.Context, _ review.Revision, _ string) ([]repository.Match, error) {
			<-ctx.Done()
			return nil, killed
		})

	_, err := run(t, s.Search(), `{"pattern":"slow"}`)

	assert.ErrorContains(t, err, "narrow the pattern")
}

func TestSearch_IsGivenItsDeadline(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Search(mock.Anything, head, "x").RunAndReturn(
		func(ctx context.Context, _ review.Revision, _ string) ([]repository.Match, error) {
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			assert.WithinDuration(t, time.Now().Add(searchTimeout), deadline, time.Second)
			return nil, nil
		})

	_, err := run(t, s.Search(), `{"pattern":"x"}`)

	require.NoError(t, err)
}

func TestSearch_AFailedSearchIsAnErrorAndAPatternIsNeeded(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Search(mock.Anything, head, "(").Return(nil, assert.AnError)

	_, err := run(t, s.Search(), `{"pattern":"("}`)
	assert.ErrorIs(t, err, assert.AnError)

	_, err = run(t, s.Search(), `{"pattern":""}`)
	assert.ErrorContains(t, err, "needs a pattern")

	_, err = run(t, s.Search(), `{"pattern":1}`)
	assert.ErrorContains(t, err, "not what search takes")

	_, err = run(t, s.Search(), `{"pattern":"x","at":"target"}`)
	assert.ErrorContains(t, err, "at must be head, merge_base or base")
}

func TestListDirectory_ListsWhatADirectoryHolds(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().List(mock.Anything, head, "").Return([]string{"a.go", "docs/"}, nil)
	reader.EXPECT().List(mock.Anything, head, "docs").Return(nil, nil)
	reader.EXPECT().List(mock.Anything, head, "gone").Return(nil, repository.ErrNotFound)
	reader.EXPECT().List(mock.Anything, head, "broken").Return(nil, assert.AnError)
	reader.EXPECT().List(mock.Anything, base, "old").Return([]string{"old.go"}, nil)
	reader.EXPECT().List(mock.Anything, base, "new").Return(nil, repository.ErrNotFound)

	shown, err := run(t, s.ListDirectory(), `{}`)
	require.NoError(t, err)
	assert.Equal(t, "a.go\ndocs/\n", shown)

	shown, err = run(t, s.ListDirectory(), `{"path":"docs/"}`)
	require.NoError(t, err)
	assert.Equal(t, "The directory is empty.", shown)

	_, err = run(t, s.ListDirectory(), `{"path":"gone"}`)
	assert.ErrorContains(t, err, "gone is not a directory at the change's head")

	shown, err = run(t, s.ListDirectory(), `{"path":"old","at":"merge_base"}`)
	require.NoError(t, err)
	assert.Equal(t, "old.go\n", shown)

	_, err = run(t, s.ListDirectory(), `{"path":"new","at":"merge_base"}`)
	assert.ErrorContains(t, err, "new is not a directory at the merge base")

	_, err = run(t, s.ListDirectory(), `{"at":"target"}`)
	assert.ErrorContains(t, err, "at must be head, merge_base or base")

	_, err = run(t, s.ListDirectory(), `{"path":"broken"}`)
	assert.ErrorIs(t, err, assert.AnError)

	_, err = run(t, s.ListDirectory(), `{"path":1}`)
	assert.ErrorContains(t, err, "not what list_directory takes")
}

func TestListDirectory_ShowsAtMostItsAllowance(t *testing.T) {
	s, reader, _ := newToolset(t)
	names := make([]string, maxListed+3)
	for i := range names {
		names[i] = fmt.Sprintf("f%d.go", i)
	}
	reader.EXPECT().List(mock.Anything, head, "").Return(names, nil)

	shown, err := run(t, s.ListDirectory(), `{}`)

	require.NoError(t, err)
	assert.Contains(t, shown, "3 more entries are not shown")
}

var tree = []string{"README.md", "cmd/panel/main.go", "internal/a.go", "internal/a_test.go", "internal/tools/files/files.go", "docs/README.md"}

func TestFindFiles_APatternWithoutASlashIsAFileNameInAnyDirectory(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Files(mock.Anything, head).Return(tree, nil)

	shown, err := run(t, s.FindFiles(), `{"pattern":"README.md"}`)
	require.NoError(t, err)
	assert.Equal(t, "Files at the change's head matching README.md:\nREADME.md\ndocs/README.md\n", shown)

	shown, err = run(t, s.FindFiles(), `{"pattern":"*_test.go"}`)
	require.NoError(t, err)
	assert.Equal(t, "Files at the change's head matching *_test.go:\ninternal/a_test.go\n", shown)
}

func TestFindFiles_APatternWithASlashIsAPathFromTheRoot(t *testing.T) {
	cases := map[string][]string{
		"internal/*.go":     {"internal/a.go", "internal/a_test.go"},
		"internal/**/*.go":  {"internal/a.go", "internal/a_test.go", "internal/tools/files/files.go"},
		"**/main.go":        {"cmd/panel/main.go"},
		"/*.md":             {"README.md"},
		"./docs/README.md":  {"docs/README.md"},
		"internal/**":       {"internal/a.go", "internal/a_test.go", "internal/tools/files/files.go"},
		"cmd/**/panel/*.go": {"cmd/panel/main.go"},
		"internal/tools/*":  nil,
		"**/files/**/x.go":  nil,
	}
	for text, want := range cases {
		t.Run(text, func(t *testing.T) {
			p, err := compile(text)
			require.NoError(t, err)
			var found []string
			for _, name := range tree {
				if p.matches(name) {
					found = append(found, name)
				}
			}
			assert.Equal(t, want, found)
		})
	}
}

func TestFindFiles_FindsAtTheMergeBase(t *testing.T) {
	s, reader, _ := newToolset(t)
	reader.EXPECT().Files(mock.Anything, base).Return([]string{"old.go"}, nil)

	shown, err := run(t, s.FindFiles(), `{"pattern":"*.go","at":"merge_base"}`)
	require.NoError(t, err)
	assert.Equal(t, "Files at the merge base matching *.go:\nold.go\n", shown)

	shown, err = run(t, s.FindFiles(), `{"pattern":"new.go","at":"merge_base"}`)
	require.NoError(t, err)
	assert.Equal(t, "No file at the merge base matches new.go.", shown)
}

func TestFindFiles_ShowsAtMostItsAllowance(t *testing.T) {
	s, reader, _ := newToolset(t)
	names := make([]string, maxFound+4)
	for i := range names {
		names[i] = fmt.Sprintf("f%d.go", i)
	}
	reader.EXPECT().Files(mock.Anything, head).Return(names, nil)

	shown, err := run(t, s.FindFiles(), `{"pattern":"*.go"}`)

	require.NoError(t, err)
	assert.Contains(t, shown, "f199.go\n4 more files are not shown; narrow the pattern.\n")
	assert.NotContains(t, shown, "f200.go")
}

func TestFindFiles_SaysWhyNothingCameBack(t *testing.T) {
	cases := map[string]struct {
		input string
		want  string
	}{
		"no pattern":           {`{"pattern":" "}`, "needs a pattern"},
		"a malformed pattern":  {`{"pattern":"src/[a"}`, "src/[a is not a pattern find_files can use"},
		"an unknown side":      {`{"pattern":"*.go","at":"target"}`, "at must be head, merge_base or base"},
		"input it cannot read": {`{"pattern":1}`, "not what find_files takes"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, _, _ := newToolset(t)

			_, err := run(t, s.FindFiles(), c.input)

			assert.ErrorContains(t, err, c.want)
		})
	}

	s, reader, _ := newToolset(t)
	reader.EXPECT().Files(mock.Anything, head).Return(nil, assert.AnError)
	_, err := run(t, s.FindFiles(), `{"pattern":"*.go"}`)
	assert.ErrorIs(t, err, assert.AnError)
}
