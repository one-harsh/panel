package tools

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

func TestReads_JoinsAdjacentAndOverlappingReads(t *testing.T) {
	reads := NewReads()
	reads.Mark(
		review.CodeRef{Path: "a.go", StartLine: 10, EndLine: 20},
		review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 5},
		review.CodeRef{Path: "a.go", StartLine: 6, EndLine: 9},
		review.CodeRef{Path: "a.go", StartLine: 30, EndLine: 40},
		review.CodeRef{Path: "a.go", StartLine: 35, EndLine: 50},
	)

	assert.Equal(t, []span{{1, 20}, {30, 50}}, reads.spans[file{at: review.SideHead, name: "a.go"}])
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 19}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 15, EndLine: 31}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "b.go", StartLine: 1, EndLine: 1}))
}

func TestReads_APathIsTheSameHoweverItIsSpelled(t *testing.T) {
	reads := NewReads()
	reads.Mark(review.CodeRef{Path: "./pkg/../a.go", StartLine: 1, EndLine: 3})

	assert.True(t, reads.Covers(review.CodeRef{Path: "/a.go", StartLine: 2, EndLine: 3}))
	assert.Equal(t, "a.go", CleanPath("./a.go"))
	assert.Equal(t, "", CleanPath(""))
}

// A change can move a line, so having read it on one side says nothing of
// the other; a citation naming no side is on the head.
func TestReads_EachSideIsReadOnItsOwn(t *testing.T) {
	reads := NewReads()
	reads.Mark(
		review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10, At: review.SideMergeBase},
		review.CodeRef{Path: "a.go", StartLine: 20, EndLine: 30},
	)

	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 3, At: review.SideMergeBase}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 3}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 2, EndLine: 3, At: review.SideHead}))
	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 21, EndLine: 22, At: review.SideHead}))
	assert.False(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 21, EndLine: 22, At: review.SideMergeBase}))
}

func TestReads_MarksFromParallelReadsAreAllKept(t *testing.T) {
	reads := NewReads()
	var wg sync.WaitGroup
	for line := 1; line <= 100; line++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reads.Mark(review.CodeRef{Path: "a.go", StartLine: line, EndLine: line})
		}()
	}
	wg.Wait()

	assert.True(t, reads.Covers(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 100}))
}

func TestDecode_NoInputIsAnEmptyObject(t *testing.T) {
	var args struct {
		Path string `json:"path"`
	}
	require.NoError(t, Decode(nil, &args))
	assert.Empty(t, args.Path)
	assert.Error(t, Decode(json.RawMessage(`{"path":7}`), &args))
}

func TestBox_OffersItsToolsInOrderAndRunsThemByName(t *testing.T) {
	finished := false
	box := NewBox([]Tool{
		{Definition: inference.Tool{Name: "look"}, Kind: KindRead, Run: func(_ context.Context, input json.RawMessage) (string, error) {
			return "looked at " + string(input), nil
		}},
		{Definition: inference.Tool{Name: "done"}, Kind: KindDeclare},
	}, func() bool { return finished })

	assert.Equal(t, []inference.Tool{{Name: "look"}, {Name: "done"}}, box.Definitions())
	kind, ok := box.Kind("done")
	assert.True(t, ok)
	assert.Equal(t, KindDeclare, kind)
	_, ok = box.Kind("write_file")
	assert.False(t, ok)

	out, err := box.Run(t.Context(), "look", json.RawMessage(`{"path":"a.go"}`))
	require.NoError(t, err)
	assert.Equal(t, `looked at {"path":"a.go"}`, out)
	_, err = box.Run(t.Context(), "write_file", nil)
	assert.EqualError(t, err, `there is no tool named "write_file"`)

	assert.False(t, box.Finished())
	finished = true
	assert.True(t, box.Finished())
}

func TestTrees_TheHeadUnlessAnotherSideIsNamed(t *testing.T) {
	trees := Trees{Standing: review.Standing{Head: "h1", MergeBase: "m1", Target: "main"}, Base: "b1"}
	for at, want := range map[review.Side]review.Revision{"": "h1", review.SideHead: "h1", review.SideMergeBase: "m1", review.SideBase: "b1"} {
		side, revision, err := trees.Resolve(at)
		require.NoError(t, err)
		assert.Equal(t, want, revision, at)
		assert.NotEmpty(t, side)
	}
	_, _, err := trees.Resolve("target")
	assert.ErrorContains(t, err, `not "target"`)
	assert.Equal(t, "the merge base", Where(review.SideMergeBase))
	assert.Equal(t, "the base revision", Where(review.SideBase))
	assert.Equal(t, "the change's head", Where(review.SideHead))
}

func TestReadLines_ReadsATextFileOrSaysWhyNot(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(mock.Anything, review.Revision("m1"), "a.go").Return([]byte("one\ntwo\n"), nil)
	reader.EXPECT().File(mock.Anything, review.Revision("m1"), "empty.go").Return([]byte{}, nil)
	reader.EXPECT().File(mock.Anything, review.Revision("m1"), "new.go").Return(nil, repository.ErrNotFound)
	reader.EXPECT().File(mock.Anything, review.Revision("m1"), "dir").Return(nil, repository.ErrNotAFile)
	reader.EXPECT().File(mock.Anything, review.Revision("m1"), "logo.png").Return([]byte("\x89PNG\x00"), nil)
	reader.EXPECT().File(mock.Anything, review.Revision("m1"), "broken.go").Return(nil, assert.AnError)
	read := func(name string) ([]string, error) {
		return ReadLines(t.Context(), reader, "m1", review.SideMergeBase, name)
	}

	lines, err := read("./a.go")
	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two"}, lines)

	lines, err = read("empty.go")
	require.NoError(t, err)
	assert.Empty(t, lines)

	_, err = read("new.go")
	assert.ErrorContains(t, err, "new.go does not exist at the merge base")
	_, err = read("dir")
	assert.ErrorContains(t, err, "list_directory")
	_, err = read("logo.png")
	assert.ErrorContains(t, err, "binary")
	_, err = read("broken.go")
	assert.ErrorIs(t, err, assert.AnError)
}

func TestLineRange_SettlesWhatARangeAsksFor(t *testing.T) {
	cases := []struct {
		start, end, wantStart, wantEnd int
	}{
		{0, 0, 1, 10},
		{3, 0, 3, 12},
		{3, 5, 3, 5},
		{3, 50, 3, 12},
		{1, 0, 1, 10},
	}
	for _, c := range cases {
		start, end, err := LineRange("a.go", 20, c.start, c.end, 10)
		require.NoError(t, err)
		assert.Equal(t, []int{c.wantStart, c.wantEnd}, []int{start, end}, "%d–%d", c.start, c.end)
	}
	start, end, err := LineRange("a.go", 20, 15, 0, 10)
	require.NoError(t, err)
	assert.Equal(t, []int{15, 20}, []int{start, end})

	_, _, err = LineRange("a.go", 20, 21, 0, 10)
	assert.ErrorContains(t, err, "a.go has 20 lines, so there is no line 21")
	_, _, err = LineRange("a.go", 20, 5, 4, 10)
	assert.ErrorContains(t, err, "end_line 4 comes before start_line 5")
}
