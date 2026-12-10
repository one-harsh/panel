package declare

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// A toolset whose persona has read a.go lines 1–10.
func newToolset() *Toolset {
	reads := tools.NewReads()
	reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10})
	return New(reads, logging.Nop())
}

func run(t *testing.T, tool tools.Tool, input string) (string, error) {
	t.Helper()
	return tool.Run(t.Context(), json.RawMessage(input))
}

func finding(citations string) string {
	return `{"severity":"blocking","anchor":{"kind":"lines","path":"a.go","start_line":3,"end_line":4},` +
		`"problem":"p","impact":"i","remedy":"r","citations":` + citations + `}`
}

func TestToolset_EveryToolDeclaresAndTakesAJSONObject(t *testing.T) {
	s := newToolset()
	for _, tool := range []tools.Tool{s.RecordFinding(review.LensCorrectness, "p1"), s.Finish()} {
		assert.Equal(t, tools.KindDeclare, tool.Kind, tool.Definition.Name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Definition.InputSchema, &schema), tool.Definition.Name)
		assert.Equal(t, "object", schema["type"], tool.Definition.Name)
	}
}

// A claim resting on code its Specialist did not read is not a finding, and
// nothing is silently lost: the refused claim is kept.
func TestRecordFinding_RefusesACitationNotReadAndKeepsTheClaim(t *testing.T) {
	s := newToolset()

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"),
		finding(`[{"path":"a.go","start_line":3,"end_line":4},{"path":"b.go","start_line":1,"end_line":2}]`))

	assert.ErrorContains(t, err, "you have not read b.go lines 1–2")
	declared := s.Declared()
	assert.Empty(t, declared.Findings)
	require.Len(t, declared.Unsupported, 1)
	assert.Equal(t, []review.CodeRef{{Path: "b.go", StartLine: 1, EndLine: 2}}, declared.Unsupported[0].Unread)
	assert.Equal(t, "p", declared.Unsupported[0].Substance.Problem)
}

func TestRecordFinding_RecordsAFindingWhoseCitationsWereRead(t *testing.T) {
	s := newToolset()
	s.reads.Mark(review.CodeRef{Path: "a.go", StartLine: 11, EndLine: 20})

	recorded, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"./a.go","start_line":8,"end_line":14}]`))

	require.NoError(t, err)
	assert.Equal(t, "Recorded as p1-correctness-1.", recorded)
	assert.Equal(t, []review.Finding{{
		ID:        "p1-correctness-1",
		Lens:      review.LensCorrectness,
		Severity:  review.SeverityBlocking,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "a.go", StartLine: 3, EndLine: 4},
		Substance: review.Substance{Problem: "p", Impact: "i", Remedy: "r"},
		Citations: []review.CodeRef{{Path: "a.go", StartLine: 8, EndLine: 14}},
	}}, s.Declared().Findings)
}

// Code read at the merge base supports a citation there and nowhere else, and
// a citation on the head is written without its side.
func TestRecordFinding_ACitationIsCheckedOnTheSideItNames(t *testing.T) {
	s := newToolset()
	s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 1, EndLine: 5, At: review.SideMergeBase})
	record := s.RecordFinding(review.LensCorrectness, "p1")

	_, err := run(t, record, finding(`[{"path":"b.go","start_line":2,"end_line":3}]`))
	assert.ErrorContains(t, err, "you have not read b.go lines 2–3. Read")

	_, err = run(t, record, finding(`[{"path":"a.go","start_line":2,"end_line":3,"at":"merge_base"}]`))
	assert.ErrorContains(t, err, "you have not read a.go lines 2–3 at the merge base")

	_, err = run(t, record, finding(`[{"path":"b.go","start_line":2,"end_line":3,"at":"merge_base"},{"path":"a.go","start_line":1,"end_line":2,"at":"head"}]`))
	require.NoError(t, err)
	assert.Equal(t, []review.CodeRef{
		{Path: "b.go", StartLine: 2, EndLine: 3, At: review.SideMergeBase},
		{Path: "a.go", StartLine: 1, EndLine: 2},
	}, s.Declared().Findings[0].Citations)
}

func TestRecordFinding_RefusesAFindingItCannotUse(t *testing.T) {
	cases := map[string]string{
		"an unknown severity":      `{"severity":"urgent","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"an unknown anchor":        `{"severity":"advisory","anchor":{"kind":"repo"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"lines without a range":    `{"severity":"advisory","anchor":{"kind":"lines","path":"a.go"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"a file without a path":    `{"severity":"advisory","anchor":{"kind":"file"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"no remedy":                `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":" ","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"no citation":              `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[]}`,
		"a citation without lines": `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":0,"end_line":0}]}`,
		"a citation on no side":    `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1,"at":"target"}]}`,
		"input it cannot read":     `{"severity":1}`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			s := newToolset()

			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), input)

			assert.Error(t, err)
			assert.Equal(t, Declared{}, s.Declared(), "a malformed finding is neither recorded nor kept as a claim")
		})
	}
}

func TestFinish_EndsWhatThePersonaMayDeclare(t *testing.T) {
	s := newToolset()
	assert.False(t, s.Finished())

	done, err := run(t, s.Finish(), `{}`)
	require.NoError(t, err)
	assert.Equal(t, "Finished.", done)
	assert.True(t, s.Finished())
	assert.True(t, s.Declared().Finished)

	_, err = run(t, s.Finish(), `{}`)
	assert.ErrorIs(t, err, errFinished)
	_, err = run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	assert.ErrorIs(t, err, errFinished)
	assert.Empty(t, s.Declared().Findings)
}
