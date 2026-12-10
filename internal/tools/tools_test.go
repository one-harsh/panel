package tools

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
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
