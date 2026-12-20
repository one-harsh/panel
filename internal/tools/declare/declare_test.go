package declare

import (
	"bytes"
	"encoding/json"
	"strings"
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
	return New(reads, review.Change{
		Description: "Orders of ten or more items get\n10 percent off.",
		Issues:      []review.Issue{{Reference: "#42", Title: "Bulk discount", Body: "Big orders should cost less."}},
	}, logging.Nop())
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
	for _, tool := range []tools.Tool{s.RecordFinding(review.LensCorrectness, "p1"), s.WithdrawFinding(), s.Finish()} {
		assert.Equal(t, tools.KindDeclare, tool.Kind, tool.Definition.Name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Definition.InputSchema, &schema), tool.Definition.Name)
		assert.Equal(t, "object", schema["type"], tool.Definition.Name)
	}
}

// A persona takes back its own finding rather than recording another to
// correct it, and an id is never given twice.
func TestWithdrawFinding_TakesBackOnlyARecordedFinding(t *testing.T) {
	cited := `[{"path":"a.go","start_line":3,"end_line":4}]`
	for name, tc := range map[string]struct {
		id, reason string
		finished   bool
		refusal    string
		left       []review.FindingID
	}{
		"its own finding":       {id: "p1-correctness-1", reason: "the caller checks first", left: []review.FindingID{"p1-correctness-2", "p1-correctness-3"}},
		"no such finding":       {id: "p1-correctness-9", reason: "r", refusal: `none of your findings is recorded as "p1-correctness-9"`, left: []review.FindingID{"p1-correctness-1", "p1-correctness-2"}},
		"no reason":             {id: "p1-correctness-1", reason: " ", refusal: "say why the finding is wrong", left: []review.FindingID{"p1-correctness-1", "p1-correctness-2"}},
		"after it has finished": {id: "p1-correctness-1", reason: "r", finished: true, refusal: errFinished.Error(), left: []review.FindingID{"p1-correctness-1", "p1-correctness-2"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset()
			record := s.RecordFinding(review.LensCorrectness, "p1")
			for range 2 {
				_, err := run(t, record, finding(cited))
				require.NoError(t, err)
			}
			if tc.finished {
				_, err := run(t, s.Finish(), `{}`)
				require.NoError(t, err)
			}

			_, err := run(t, s.WithdrawFinding(), `{"id":"`+tc.id+`","reason":"`+tc.reason+`"}`)
			if tc.refusal != "" {
				assert.EqualError(t, err, tc.refusal)
			} else {
				require.NoError(t, err)
				_, err = run(t, record, finding(cited))
				require.NoError(t, err)
			}

			var ids []review.FindingID
			for _, f := range s.Declared(t.Context()).Findings {
				ids = append(ids, f.ID)
			}
			assert.Equal(t, tc.left, ids)
		})
	}
}

// A claim resting on code its Specialist did not read is not a finding, and
// nothing is silently lost: the refused claim is kept.
func TestRecordFinding_RefusesACitationNotReadAndKeepsTheClaim(t *testing.T) {
	s := newToolset()

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"),
		finding(`[{"path":"a.go","start_line":3,"end_line":4},{"path":"b.go","start_line":1,"end_line":2}]`))

	assert.ErrorContains(t, err, "you have not read b.go lines 1–2")
	declared := s.Declared(t.Context())
	assert.Empty(t, declared.Findings)
	require.Len(t, declared.Unsupported, 1)
	assert.Equal(t, []review.CodeRef{{Path: "b.go", StartLine: 1, EndLine: 2}}, declared.Unsupported[0].Unread)
	assert.Equal(t, "p", declared.Unsupported[0].Substance.Problem)
}

// A refused claim rests on unread code only while that code stays unread: a
// persona told to read it and record the finding again, that does, has lost
// nothing, nor has one that drops the claim once it reads the code.
func TestDeclared_ARefusedClaimCountsOnlyWhileItsCodeStaysUnread(t *testing.T) {
	cited := `[{"path":"b.go","start_line":1,"end_line":2},{"path":"c.go","start_line":1,"end_line":2}]`
	for name, tc := range map[string]struct {
		read        []string
		again       bool
		findings    int
		unsupported int
	}{
		"never read":                 {unsupported: 1},
		"read, then recorded again":  {read: []string{"b.go", "c.go"}, again: true, findings: 1},
		"read, then dropped":         {read: []string{"b.go", "c.go"}},
		"recorded again, unread yet": {again: true, unsupported: 2},
		"half of what it cited read": {read: []string{"b.go"}, unsupported: 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset()
			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(cited))
			require.Error(t, err)
			for _, path := range tc.read {
				s.reads.Mark(review.CodeRef{Path: path, StartLine: 1, EndLine: 5})
			}
			if tc.again {
				_, _ = run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(cited))
			}

			declared := s.Declared(t.Context())

			assert.Len(t, declared.Findings, tc.findings)
			assert.Len(t, declared.Unsupported, tc.unsupported)
		})
	}
}

// A claim refused for code its Specialist never read, then recorded where it
// pointed on what was read, is carried by that finding while it stands.
func TestDeclared_ARefusedClaimCountsOnlyWhileNoFindingStandsWhereItPointed(t *testing.T) {
	elsewhere := `{"severity":"advisory","anchor":{"kind":"lines","path":"a.go","start_line":7,"end_line":8},` +
		`"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":7,"end_line":8}]}`
	for name, tc := range map[string]struct {
		again       string
		withdraw    bool
		findings    int
		unsupported int
	}{
		"recorded where it pointed":         {again: finding(`[{"path":"a.go","start_line":3,"end_line":4}]`), findings: 1},
		"recorded there, then withdrawn":    {again: finding(`[{"path":"a.go","start_line":3,"end_line":4}]`), withdraw: true, unsupported: 1},
		"a finding recorded somewhere else": {again: elsewhere, findings: 1, unsupported: 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset()
			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"c.go","start_line":1,"end_line":2}]`))
			require.Error(t, err)
			recorded, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), tc.again)
			require.NoError(t, err)
			if tc.withdraw {
				id := strings.TrimSuffix(strings.TrimPrefix(recorded, "Recorded as "), ".")
				_, err = run(t, s.WithdrawFinding(), `{"id":"`+id+`","reason":"wrong"}`)
				require.NoError(t, err)
			}

			declared := s.Declared(t.Context())

			assert.Len(t, declared.Findings, tc.findings)
			assert.Len(t, declared.Unsupported, tc.unsupported)
		})
	}
}

// Each refused claim is weighed on its own code: one whose code was read stops
// counting, and a dropped claim is logged, as it leaves no other trace.
func TestDeclared_EachRefusedClaimIsWeighedOnItsOwnCode(t *testing.T) {
	s, out := newLoggedToolset(t)
	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"b.go","start_line":1,"end_line":2}]`))
	require.Error(t, err)
	_, err = run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"c.go","start_line":1,"end_line":2}]`))
	require.Error(t, err)
	s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 1, EndLine: 2})
	out.Reset()

	declared := s.Declared(t.Context())

	require.Len(t, declared.Unsupported, 1)
	assert.Equal(t, []review.CodeRef{{Path: "c.go", StartLine: 1, EndLine: 2}}, declared.Unsupported[0].Unread)
	entry := logged(t, out)
	assert.Equal(t, "refused claims no longer unsupported: their code was read after", entry["msg"])
	assert.EqualValues(t, 1, entry[logging.KeyClaims])
}

func newLoggedToolset(t *testing.T) (*Toolset, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	logger, err := logging.New(logging.Config{Output: &out})
	require.NoError(t, err)
	s := newToolset()
	s.logger = logger
	return s, &out
}

func logged(t *testing.T, out *bytes.Buffer) map[string]any {
	t.Helper()
	var entry map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &entry))
	return entry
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
	}}, s.Declared(t.Context()).Findings)
}

// Code read on one side supports a citation there and nowhere else, and a
// citation on the head is written without its side.
func TestRecordFinding_ACitationIsCheckedOnTheSideItNames(t *testing.T) {
	s := newToolset()
	s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 1, EndLine: 5, At: review.SideMergeBase})
	s.reads.Mark(review.CodeRef{Path: "AGENTS.md", StartLine: 1, EndLine: 4, At: review.SideBase})
	record := s.RecordFinding(review.LensCorrectness, "p1")

	_, err := run(t, record, finding(`[{"path":"AGENTS.md","start_line":2,"end_line":2,"at":"merge_base"}]`))
	assert.ErrorContains(t, err, "you have not read AGENTS.md lines 2–2 at the merge base")
	_, err = run(t, record, finding(`[{"path":"b.go","start_line":2,"end_line":3,"at":"base"}]`))
	assert.ErrorContains(t, err, "you have not read b.go lines 2–3 at the base revision")

	_, err = run(t, record, finding(`[{"path":"b.go","start_line":2,"end_line":3}]`))
	assert.ErrorContains(t, err, "you have not read b.go lines 2–3. Read")

	_, err = run(t, record, finding(`[{"path":"a.go","start_line":2,"end_line":3,"at":"merge_base"}]`))
	assert.ErrorContains(t, err, "you have not read a.go lines 2–3 at the merge base")

	_, err = run(t, record, finding(`[{"path":"b.go","start_line":2,"end_line":3,"at":"merge_base"},{"path":"a.go","start_line":1,"end_line":2,"at":"head"},{"path":"AGENTS.md","start_line":2,"end_line":2,"at":"base"}]`))
	require.NoError(t, err)
	assert.Equal(t, []review.CodeRef{
		{Path: "b.go", StartLine: 2, EndLine: 3, At: review.SideMergeBase},
		{Path: "a.go", StartLine: 1, EndLine: 2},
		{Path: "AGENTS.md", StartLine: 2, EndLine: 2, At: review.SideBase},
	}, s.Declared(t.Context()).Findings[0].Citations)
}

func TestRecordFinding_RefusesAFindingItCannotUse(t *testing.T) {
	cases := map[string]string{
		"an unknown severity":      `{"severity":"urgent","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"an unknown anchor":        `{"severity":"advisory","anchor":{"kind":"repo"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"lines without a range":    `{"severity":"advisory","anchor":{"kind":"lines","path":"a.go"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"a file without a path":    `{"severity":"advisory","anchor":{"kind":"file"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"no remedy":                `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":" ","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
		"no evidence":              `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[]}`,
		"a quote from nowhere":     `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","quotes":[{"source":"commit","text":"x"}]}`,
		"an issue quoted unnamed":  `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","quotes":[{"source":"issue","text":"Big orders"}]}`,
		"a quote without words":    `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","quotes":[{"source":"description","text":" \n "}]}`,
		"a citation without lines": `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":0,"end_line":0}]}`,
		"a citation on no side":    `{"severity":"advisory","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1,"at":"target"}]}`,
		"input it cannot read":     `{"severity":1}`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			s := newToolset()

			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), input)

			assert.Error(t, err)
			assert.Equal(t, Declared{}, s.Declared(t.Context()), "a malformed finding is neither recorded nor kept as a claim")
		})
	}
}

func quoted(quotes string) string {
	return `{"severity":"blocking","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","quotes":` + quotes + `}`
}

func TestRecordFinding_RecordsAFindingThatRestsOnQuotesAlone(t *testing.T) {
	s := newToolset()

	_, err := run(t, s.RecordFinding(review.LensIntentAndScope, "p1"), quoted(
		`[{"source":"description","text":"ten or more items get 10 percent off"},{"source":"issue","reference":"#42","text":"should cost less"}]`))

	require.NoError(t, err)
	findings := s.Declared(t.Context()).Findings
	require.Len(t, findings, 1)
	assert.Empty(t, findings[0].Citations)
	assert.Equal(t, []review.Quote{
		{Source: review.QuoteDescription, Text: "ten or more items get 10 percent off"},
		{Source: review.QuoteIssue, Reference: "#42", Text: "should cost less"},
	}, findings[0].Quotes)
}

func TestRecordFinding_AQuoteMatchesDespiteSpacingCaseAndTypography(t *testing.T) {
	s := newToolset()

	_, err := run(t, s.RecordFinding(review.LensIntentAndScope, "p1"), quoted(
		`[{"source":"description","text":"TEN or more items   get 10 percent off."},{"source":"issue","reference":"#42","text":"Bulk discount Big orders"}]`))

	require.NoError(t, err)
	assert.Len(t, s.Declared(t.Context()).Findings, 1)
}

func TestRecordFinding_RefusesProseOverItsLimitNamingEveryFieldAndKeepsNothing(t *testing.T) {
	s := newToolset()
	input := func(problem, remedy string) string {
		encoded, err := json.Marshal(map[string]any{
			"severity": "advisory", "anchor": map[string]string{"kind": "change"},
			"problem": problem, "impact": "i", "remedy": remedy,
			"citations": []map[string]any{{"path": "a.go", "start_line": 1, "end_line": 2}},
		})
		require.NoError(t, err)
		return string(encoded)
	}

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), input(words(61), words(62)))

	require.ErrorContains(t, err, "not recorded: problem has 61 words, and the most is 60; remedy has 62 words, and the most is 60.")
	assert.Equal(t, Declared{}, s.Declared(t.Context()))

	_, err = run(t, s.RecordFinding(review.LensCorrectness, "p1"), input(words(60), words(60)))
	assert.NoError(t, err)
}

func TestRecordFinding_AQuoteNotInTheChangesRecordIsAnsweredNotKept(t *testing.T) {
	for name, quotes := range map[string]string{
		"words the description lacks": `[{"source":"description","text":"eleven or more"}]`,
		"an issue the change lacks":   `[{"source":"issue","reference":"#7","text":"Big orders"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			s, out := newLoggedToolset(t)

			_, err := run(t, s.RecordFinding(review.LensIntentAndScope, "p1"), quoted(quotes))

			assert.Error(t, err)
			assert.Equal(t, Declared{}, s.Declared(t.Context()))
			assert.Equal(t, "finding refused: a quote is not in the change's description or issues", logged(t, out)["msg"])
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
	assert.True(t, s.Declared(t.Context()).Finished)

	_, err = run(t, s.Finish(), `{}`)
	assert.ErrorIs(t, err, errFinished)
	_, err = run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	assert.ErrorIs(t, err, errFinished)
	assert.Empty(t, s.Declared(t.Context()).Findings)
}
