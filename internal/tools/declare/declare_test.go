package declare

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// A toolset whose persona has read a.go lines 1–10. Every file's lines are too
// wide for a refusal to show, so it names them.
func newToolset(t *testing.T) *Toolset {
	return newToolsetOver(t, func(reader *repository.MockReader) {
		reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).Return([]byte(strings.Repeat(strings.Repeat("x", maxShownBytes)+"\n", 200)), nil).Maybe()
	})
}

func newToolsetOver(t *testing.T, expect func(*repository.MockReader)) *Toolset {
	t.Helper()
	reader := repository.NewMockReader(t)
	expect(reader)
	reads := tools.NewReads()
	reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10})
	standing := review.Standing{Head: "3f9a2c1e5b7d9f0a1c3e5b7d9f0a1c3e5b7d9f0a", MergeBase: "41ab", Target: "main"}
	return New(reader, tools.Trees{Standing: standing, Base: "tip"}, reads, review.Change{
		Standing:    standing,
		Description: "Orders of ten or more items get\n10 percent off.",
		Issues:      []review.Issue{{Reference: "#42", Title: "Bulk discount", Body: "Big orders should cost less."}},
	}, nil, logging.Nop())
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
	s := newToolset(t)
	for _, tool := range []tools.Tool{s.RecordFinding(review.LensCorrectness, "p1"), s.RetractFinding(), s.Finish()} {
		assert.Equal(t, tools.KindDeclare, tool.Kind, tool.Definition.Name)
		var schema map[string]any
		require.NoError(t, json.Unmarshal(tool.Definition.InputSchema, &schema), tool.Definition.Name)
		assert.Equal(t, "object", schema["type"], tool.Definition.Name)
	}
}

func TestRecordFinding_GuidanceRaisesASeverityAndNeverLowersIt(t *testing.T) {
	for name, tc := range map[string]struct{ lens, guidance, recorded review.Severity }{
		"guidance silent":        {review.SeverityAdvisory, "", review.SeverityAdvisory},
		"guidance asks for less": {review.SeverityBlocking, review.SeverityAdvisory, review.SeverityBlocking},
		"guidance asks for more": {review.SeverityAdvisory, review.SeverityBlocking, review.SeverityBlocking},
		"both advisory":          {review.SeverityAdvisory, review.SeverityAdvisory, review.SeverityAdvisory},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset(t)
			input := strings.Replace(finding(`[{"path":"a.go","start_line":3,"end_line":4}]`), `"severity":"blocking"`, `"severity":"`+string(tc.lens)+`"`, 1)
			if tc.guidance != "" {
				input = strings.Replace(input, `{`, `{"guidance_severity":"`+string(tc.guidance)+`",`, 1)
			}

			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), input)

			require.NoError(t, err)
			assert.Equal(t, tc.recorded, s.Declared(t.Context()).Findings[0].Severity)
		})
	}
}

// A persona takes back its own finding rather than recording another to
// correct it, and an id is never given twice.
func TestRetractFinding_TakesBackOnlyARecordedFinding(t *testing.T) {
	cited := `[{"path":"a.go","start_line":3,"end_line":4}]`
	for name, tc := range map[string]struct {
		id, reason string
		finished   bool
		refusal    string
		left       []review.FindingID
	}{
		"its own finding":       {id: "3f9a2c1-p1-correctness-1", reason: "the caller checks first", left: []review.FindingID{"3f9a2c1-p1-correctness-2", "3f9a2c1-p1-correctness-3"}},
		"no such finding":       {id: "3f9a2c1-p1-correctness-9", reason: "r", refusal: `none of your findings is recorded as "3f9a2c1-p1-correctness-9"`, left: []review.FindingID{"3f9a2c1-p1-correctness-1", "3f9a2c1-p1-correctness-2"}},
		"no reason":             {id: "3f9a2c1-p1-correctness-1", reason: " ", refusal: "say why the finding is wrong", left: []review.FindingID{"3f9a2c1-p1-correctness-1", "3f9a2c1-p1-correctness-2"}},
		"after it has finished": {id: "3f9a2c1-p1-correctness-1", reason: "r", finished: true, refusal: errFinished.Error(), left: []review.FindingID{"3f9a2c1-p1-correctness-1", "3f9a2c1-p1-correctness-2"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset(t)
			record := s.RecordFinding(review.LensCorrectness, "p1")
			for range 2 {
				_, err := run(t, record, finding(cited))
				require.NoError(t, err)
			}
			if tc.finished {
				_, err := run(t, s.Finish(), `{}`)
				require.NoError(t, err)
			}

			_, err := run(t, s.RetractFinding(), `{"id":"`+tc.id+`","reason":"`+tc.reason+`"}`)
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
	s := newToolset(t)

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"),
		finding(`[{"path":"a.go","start_line":3,"end_line":4},{"path":"b.go","start_line":1,"end_line":2}]`))

	assert.ErrorContains(t, err, "you have not read b.go lines 1–2")
	declared := s.Declared(t.Context())
	assert.Empty(t, declared.Findings)
	require.Len(t, declared.Unsupported, 1)
	assert.Equal(t, []review.CodeRef{{Path: "b.go", StartLine: 1, EndLine: 2}}, declared.Unsupported[0].Unread)
	assert.Equal(t, "p", declared.Unsupported[0].Substance.Problem)
}

// Shown, code is read as it is from a read tool, and the same tally says so.
func TestRecordFinding_ShowsTheFewLinesAClaimLeftUnread(t *testing.T) {
	s := newToolsetOver(t, func(reader *repository.MockReader) {
		reader.EXPECT().File(mock.Anything, review.Revision("41ab"), "b.go").Return([]byte("one\ntwo\nthree\nfour\n"), nil)
	})
	s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 2, EndLine: 2, At: review.SideMergeBase})
	cited := `[{"path":"a.go","start_line":3,"end_line":4},{"path":"b.go","start_line":1,"end_line":3,"at":"merge_base"},{"path":"b.go","start_line":3,"end_line":4,"at":"merge_base"}]`

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(cited))

	require.EqualError(t, err, "not recorded, and kept as the refused claim 3f9a2c1-p1-correctness-refused-1: you had not read the lines below, "+
		"which it cites. If the finding stands now that you have, record it again naming 3f9a2c1-p1-correctness-refused-1 in replaces\n\n"+
		"b.go at the merge base, lines 1–1 of 4\n     1\tone\n\n"+
		"b.go at the merge base, lines 3–3 of 4\n     3\tthree\n\n"+
		"b.go at the merge base, lines 4–4 of 4\n     4\tfour")
	assert.Empty(t, s.Declared(t.Context()).Unsupported)

	_, err = run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(cited))

	require.NoError(t, err)
}

func TestRecordFinding_NamesOnlyWhatAClaimLeftUnread(t *testing.T) {
	s := newToolset(t)
	s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 56, EndLine: 115})

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"b.go","start_line":1,"end_line":194}]`))

	assert.ErrorContains(t, err, "you have not read b.go lines 1–55, b.go lines 116–194. Read them, then record the finding again")
	assert.Len(t, s.Declared(t.Context()).Unsupported, 1)
}

func TestRecordFinding_ShowsNoMoreLinesThanARefusalHasRoomFor(t *testing.T) {
	for name, tc := range map[string]struct {
		unread int
		shown  bool
	}{
		"as many as fit": {maxShownLines, true},
		"one more":       {maxShownLines + 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolsetOver(t, func(reader *repository.MockReader) {
				reader.EXPECT().File(mock.Anything, mock.Anything, "b.go").Return([]byte(strings.Repeat("code\n", 100)), nil)
			})
			cited := review.CodeRef{Path: "b.go", StartLine: 1, EndLine: tc.unread}

			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(fmt.Sprintf(`[{"path":"b.go","start_line":1,"end_line":%d}]`, tc.unread)))

			require.Error(t, err)
			assert.Equal(t, tc.shown, strings.Contains(err.Error(), "\tcode"))
			assert.Equal(t, tc.shown, s.reads.Covers(cited))
		})
	}
}

// Reading can never settle a line that does not exist.
func TestRecordFinding_ACitationOfNothingIsAnsweredNotKept(t *testing.T) {
	for name, tc := range map[string]struct {
		cited, answer string
	}{
		"past the end":        {`{"path":"a.go","start_line":3,"end_line":141}`, "a.go has 10 lines at the change's head, so there is no line 141"},
		"wholly past the end": {`{"path":"b.go","start_line":11,"end_line":12}`, "b.go has 10 lines at the change's head, so there is no line 12"},
		"no such file":        {`{"path":"gone.go","start_line":1,"end_line":2}`, "gone.go does not exist at the change's head"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolsetOver(t, func(reader *repository.MockReader) {
				reader.EXPECT().File(mock.Anything, mock.Anything, "gone.go").Return(nil, repository.ErrNotFound).Maybe()
				reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).Return([]byte(strings.Repeat("code\n", 10)), nil).Maybe()
			})

			_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding("["+tc.cited+"]"))

			require.EqualError(t, err, "not recorded: "+tc.answer+". Correct the citation, then record the finding again")
			assert.Equal(t, Declared{}, s.Declared(t.Context()))
		})
	}
}

func TestRecordFinding_AClaimIsKeptForTheUnreadCodeThatExists(t *testing.T) {
	s := newToolsetOver(t, func(reader *repository.MockReader) {
		reader.EXPECT().File(mock.Anything, mock.Anything, "b.go").Return([]byte(strings.Repeat("code\n", 100)), nil)
	})

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"b.go","start_line":1,"end_line":120}]`))

	assert.ErrorContains(t, err, "you have not read b.go lines 1–100. Read them")
	assert.ErrorContains(t, err, "Correct a citation too: b.go has 100 lines at the change's head, so there is no line 120")
	declared := s.Declared(t.Context())
	require.Len(t, declared.Unsupported, 1)
	assert.Equal(t, []review.CodeRef{{Path: "b.go", StartLine: 1, EndLine: 100}}, declared.Unsupported[0].Unread)
}

func TestRecordFinding_AClaimIsKeptWhenItsCodeCannotBeChecked(t *testing.T) {
	s := newToolsetOver(t, func(reader *repository.MockReader) {
		reader.EXPECT().File(mock.Anything, mock.Anything, "b.go").Return(nil, errors.New("git failed"))
	})

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"b.go","start_line":1,"end_line":2}]`))

	assert.ErrorContains(t, err, "you have not read b.go lines 1–2. Read them")
	assert.Len(t, s.Declared(t.Context()).Unsupported, 1)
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
			s := newToolset(t)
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

// Nothing is silently lost: a declaration leaves only when its persona names
// it, never because another sits where it pointed.
func TestRecordFinding_OnlyWhatAFindingNamesInReplacesLeaves(t *testing.T) {
	read := finding(`[{"path":"a.go","start_line":3,"end_line":4}]`)
	unread := finding(`[{"path":"c.go","start_line":1,"end_line":2}]`)
	naming := func(body, id string) string { return strings.TrimSuffix(body, "}") + `,"replaces":"` + id + `"}` }
	for name, tc := range map[string]struct {
		first, again string
		replaces     string
		refusal      string
		findings     []review.FindingID
		unsupported  []string
	}{
		"a refused claim recorded again, named": {first: unread, again: read, replaces: "3f9a2c1-p1-correctness-refused-1",
			findings: []review.FindingID{"3f9a2c1-p1-correctness-1"}},
		"a refused claim, a finding beside it unnamed": {first: unread, again: read,
			findings: []review.FindingID{"3f9a2c1-p1-correctness-1"}, unsupported: []string{"3f9a2c1-p1-correctness-refused-1"}},
		"a refused claim, refused again": {first: unread, again: unread, replaces: "3f9a2c1-p1-correctness-refused-1",
			refusal: "kept as the refused claim 3f9a2c1-p1-correctness-refused-2", unsupported: []string{"3f9a2c1-p1-correctness-refused-2"}},
		"a finding corrected": {first: read, again: read, replaces: "3f9a2c1-p1-correctness-1",
			findings: []review.FindingID{"3f9a2c1-p1-correctness-2"}},
		"a finding corrected on code not read": {first: read, again: unread, replaces: "3f9a2c1-p1-correctness-1",
			refusal: "you have not read c.go", findings: []review.FindingID{"3f9a2c1-p1-correctness-1"}, unsupported: []string{"3f9a2c1-p1-correctness-refused-1"}},
		"nothing of that id": {first: read, again: read, replaces: "3f9a2c1-p1-correctness-9",
			refusal: `none of your findings or refused claims is "3f9a2c1-p1-correctness-9"`, findings: []review.FindingID{"3f9a2c1-p1-correctness-1"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset(t)
			record := s.RecordFinding(review.LensCorrectness, "p1")
			_, _ = run(t, record, tc.first)
			again := tc.again
			if tc.replaces != "" {
				again = naming(again, tc.replaces)
			}

			_, err := run(t, record, again)

			if tc.refusal != "" {
				assert.ErrorContains(t, err, tc.refusal)
			} else {
				require.NoError(t, err)
			}
			declared := s.Declared(t.Context())
			var findings []review.FindingID
			for _, f := range declared.Findings {
				findings = append(findings, f.ID)
			}
			var unsupported []string
			for _, c := range declared.Unsupported {
				unsupported = append(unsupported, c.ID)
			}
			assert.Equal(t, tc.findings, findings)
			assert.Equal(t, tc.unsupported, unsupported)
		})
	}
}

// A refused claim dropped unread would be a concern nobody checked (DL-005).
func TestRetractFinding_NeverTakesBackARefusedClaim(t *testing.T) {
	s := newToolset(t)
	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"c.go","start_line":1,"end_line":2}]`))
	require.ErrorContains(t, err, "record the finding again naming 3f9a2c1-p1-correctness-refused-1 in replaces")

	_, err = run(t, s.RetractFinding(), `{"id":"3f9a2c1-p1-correctness-refused-1","reason":"the caller checks first"}`)

	assert.EqualError(t, err, "3f9a2c1-p1-correctness-refused-1 is a refused claim, which is never retracted: read the code it cited, "+
		"or record the finding again naming it in replaces")
	assert.Len(t, s.Declared(t.Context()).Unsupported, 1)
}

// A correction refused for unread code, then recorded again in its place,
// still replaces the finding it corrected: the two never stand side by side.
func TestRecordFinding_ACorrectionRecordedAfterItsRefusalReplacesWhatItCorrected(t *testing.T) {
	read := finding(`[{"path":"a.go","start_line":3,"end_line":4}]`)
	naming := func(body, id string) string { return strings.TrimSuffix(body, "}") + `,"replaces":"` + id + `"}` }
	s := newToolset(t)
	record := s.RecordFinding(review.LensCorrectness, "p1")
	_, err := run(t, record, read)
	require.NoError(t, err)
	_, err = run(t, record, naming(finding(`[{"path":"c.go","start_line":1,"end_line":2}]`), "3f9a2c1-p1-correctness-1"))
	require.ErrorContains(t, err, "3f9a2c1-p1-correctness-refused-1")

	answer, err := run(t, record, naming(read, "3f9a2c1-p1-correctness-refused-1"))

	require.NoError(t, err)
	assert.Equal(t, "Recorded as 3f9a2c1-p1-correctness-2, in place of 3f9a2c1-p1-correctness-refused-1.", answer)
	declared := s.Declared(t.Context())
	require.Len(t, declared.Findings, 1)
	assert.Equal(t, review.FindingID("3f9a2c1-p1-correctness-2"), declared.Findings[0].ID)
	assert.Empty(t, declared.Unsupported)
}

// Retracting the finding a refused claim was recorded again as never drops a
// concern resting on unread code, however many corrections carried it (DL-005).
func TestRetractFinding_ARefusedClaimCountsAgainOnceItsCarrierIsRetracted(t *testing.T) {
	read := finding(`[{"path":"a.go","start_line":3,"end_line":4}]`)
	naming := func(body, id string) string { return strings.TrimSuffix(body, "}") + `,"replaces":"` + id + `"}` }
	for name, corrections := range map[string]int{"recorded again": 0, "then corrected twice": 2} {
		t.Run(name, func(t *testing.T) {
			s, out := newLoggedToolset(t)
			record := s.RecordFinding(review.LensCorrectness, "p1")
			_, err := run(t, record, finding(`[{"path":"c.go","start_line":1,"end_line":2}]`))
			require.Error(t, err)
			answer, err := run(t, record, naming(read, "3f9a2c1-p1-correctness-refused-1"))
			require.NoError(t, err)
			require.Equal(t, "Recorded as 3f9a2c1-p1-correctness-1, in place of 3f9a2c1-p1-correctness-refused-1.", answer)
			carrier := "3f9a2c1-p1-correctness-1"
			for range corrections {
				answer, err = run(t, record, naming(read, carrier))
				require.NoError(t, err)
				carrier = strings.TrimSuffix(strings.TrimPrefix(answer, "Recorded as "), ", in place of "+carrier+".")
			}
			require.Empty(t, s.Declared(t.Context()).Unsupported, "carried, the claim does not count")
			out.Reset()

			_, err = run(t, s.RetractFinding(), `{"id":"`+carrier+`","reason":"the caller checks first"}`)

			require.NoError(t, err)
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			require.Len(t, lines, 2)
			var entry map[string]any
			require.NoError(t, json.Unmarshal([]byte(lines[1]), &entry))
			assert.Equal(t, "refused claims count again: the finding carrying them was retracted", entry["msg"])
			declared := s.Declared(t.Context())
			assert.Empty(t, declared.Findings)
			require.Len(t, declared.Unsupported, 1)
			assert.Equal(t, "3f9a2c1-p1-correctness-refused-1", declared.Unsupported[0].ID)
			answer, err = run(t, record, naming(read, "3f9a2c1-p1-correctness-refused-1"))
			require.NoError(t, err, "a claim counting again can be recorded again")
			assert.Equal(t, fmt.Sprintf("Recorded as 3f9a2c1-p1-correctness-%d, in place of 3f9a2c1-p1-correctness-refused-1.", corrections+2), answer,
				"an id is never given twice, after replacements as after retractions")
		})
	}
}

// Nothing a Specialist declared is deleted: a finding that no longer stands
// is kept whole with what became of it, so a blocker replaced by an advisory
// still shows at the severity it was raised (DL-005).
func TestDeclared_AFindingThatNoLongerStandsIsKeptWithWhatBecameOfIt(t *testing.T) {
	read := finding(`[{"path":"a.go","start_line":3,"end_line":4}]`)
	naming := func(body, id string) string { return strings.TrimSuffix(body, "}") + `,"replaces":"` + id + `"}` }
	s, out := newLoggedToolset(t)
	record := s.RecordFinding(review.LensCorrectness, "p1")
	_, err := run(t, record, read)
	require.NoError(t, err)
	out.Reset()
	_, err = run(t, record, naming(strings.Replace(read, `"blocking"`, `"advisory"`, 1), "3f9a2c1-p1-correctness-1"))
	require.NoError(t, err)
	entry := logged(t, out)
	_, err = run(t, record, read)
	require.NoError(t, err)
	_, err = run(t, s.RetractFinding(), `{"id":"3f9a2c1-p1-correctness-3","reason":"the caller checks first"}`)
	require.NoError(t, err)

	declared := s.Declared(t.Context())

	require.Len(t, declared.Findings, 1)
	assert.Equal(t, review.FindingID("3f9a2c1-p1-correctness-2"), declared.Findings[0].ID)
	assert.Equal(t, review.SeverityAdvisory, declared.Findings[0].Severity)
	require.Len(t, declared.Retracted, 2)
	assert.Equal(t, review.FindingID("3f9a2c1-p1-correctness-1"), declared.Retracted[0].ID)
	assert.Equal(t, review.SeverityBlocking, declared.Retracted[0].Severity)
	assert.Equal(t, review.FindingID("3f9a2c1-p1-correctness-2"), declared.Retracted[0].ReplacedBy)
	assert.Equal(t, review.FindingID("3f9a2c1-p1-correctness-3"), declared.Retracted[1].ID)
	assert.Equal(t, "the caller checks first", declared.Retracted[1].Reason)
	assert.Equal(t, "finding replaced by its persona", entry["msg"])
	assert.Equal(t, "blocking", entry[logging.KeySeverity])
}

// A persona naming what it can no longer name is told what became of it, so
// it is never left naming something it cannot reach.
func TestRecordFinding_NamingWhatNoLongerStandsSaysWhatBecameOfIt(t *testing.T) {
	read := finding(`[{"path":"a.go","start_line":3,"end_line":4}]`)
	unread := finding(`[{"path":"c.go","start_line":1,"end_line":2}]`)
	naming := func(body, id string) string { return strings.TrimSuffix(body, "}") + `,"replaces":"` + id + `"}` }
	for name, tc := range map[string]struct {
		before  []string
		retract string
		named   string
		answer  string
	}{
		"a finding replaced": {before: []string{read, naming(read, "3f9a2c1-p1-correctness-1")}, named: "3f9a2c1-p1-correctness-1",
			answer: "3f9a2c1-p1-correctness-1 was replaced by 3f9a2c1-p1-correctness-2; name that instead"},
		"a finding retracted": {before: []string{read}, retract: "3f9a2c1-p1-correctness-1", named: "3f9a2c1-p1-correctness-1",
			answer: "3f9a2c1-p1-correctness-1 is already retracted"},
		"a claim refused again": {before: []string{unread, naming(unread, "3f9a2c1-p1-correctness-refused-1")}, named: "3f9a2c1-p1-correctness-refused-1",
			answer: "3f9a2c1-p1-correctness-refused-1 was refused again as 3f9a2c1-p1-correctness-refused-2; name that instead"},
		"a claim carried through a correction": {
			before: []string{unread, naming(read, "3f9a2c1-p1-correctness-refused-1"), naming(read, "3f9a2c1-p1-correctness-1")}, named: "3f9a2c1-p1-correctness-refused-1",
			answer: "3f9a2c1-p1-correctness-refused-1 is carried by your finding 3f9a2c1-p1-correctness-2; name that finding to correct it"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newToolset(t)
			record := s.RecordFinding(review.LensCorrectness, "p1")
			for _, body := range tc.before {
				_, _ = run(t, record, body)
			}
			if tc.retract != "" {
				_, err := run(t, s.RetractFinding(), `{"id":"`+tc.retract+`","reason":"wrong"}`)
				require.NoError(t, err)
			}

			_, err := run(t, record, naming(read, tc.named))

			assert.EqualError(t, err, "not recorded: "+tc.answer)
			_, err = run(t, s.RetractFinding(), `{"id":"`+tc.named+`","reason":"wrong"}`)
			assert.EqualError(t, err, tc.answer, "retracting it is answered the same way")
		})
	}
}

// A claim whose code was read since it was refused loses nothing when the
// finding carrying it is retracted, so it is neither listed nor logged as
// counting again.
func TestRetractFinding_AClaimWhoseCodeWasReadSinceDoesNotCountAgain(t *testing.T) {
	naming := func(body, id string) string { return strings.TrimSuffix(body, "}") + `,"replaces":"` + id + `"}` }
	s, out := newLoggedToolset(t)
	record := s.RecordFinding(review.LensCorrectness, "p1")
	_, err := run(t, record, finding(`[{"path":"c.go","start_line":1,"end_line":2}]`))
	require.Error(t, err)
	s.reads.Mark(review.CodeRef{Path: "c.go", StartLine: 1, EndLine: 2})
	_, err = run(t, record, naming(finding(`[{"path":"c.go","start_line":1,"end_line":2}]`), "3f9a2c1-p1-correctness-refused-1"))
	require.NoError(t, err)
	out.Reset()

	_, err = run(t, s.RetractFinding(), `{"id":"3f9a2c1-p1-correctness-1","reason":"the caller checks first"}`)

	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "finding retracted by its persona")
	assert.Empty(t, s.Declared(t.Context()).Unsupported)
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
	s := newToolset(t)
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
	s := newToolset(t)
	s.reads.Mark(review.CodeRef{Path: "a.go", StartLine: 11, EndLine: 20})

	recorded, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"./a.go","start_line":8,"end_line":14}]`))

	require.NoError(t, err)
	assert.Equal(t, "Recorded as 3f9a2c1-p1-correctness-1.", recorded)
	assert.Equal(t, []review.Finding{{
		ID:        "3f9a2c1-p1-correctness-1",
		Lens:      review.LensCorrectness,
		Severity:  review.SeverityBlocking,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "a.go", StartLine: 3, EndLine: 4},
		Substance: review.Substance{Problem: "p", Impact: "i", Remedy: "r"},
		Citations: []review.CodeRef{{Path: "a.go", StartLine: 8, EndLine: 14}},
		RaisedAt:  "3f9a2c1e5b7d9f0a1c3e5b7d9f0a1c3e5b7d9f0a",
	}}, s.Declared(t.Context()).Findings)
}

// A finding carried into a later review of the change keeps its id, so the
// same partition and lens at another head never mint one already taken.
func TestRecordFinding_AnIDIsUniqueAcrossTheReviewsOfAChange(t *testing.T) {
	first := newToolset(t)
	later := newToolset(t)
	later.change.Standing.Head = "9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d"

	_, err := run(t, first.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	require.NoError(t, err)
	recorded, err := run(t, later.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	require.NoError(t, err)

	assert.Equal(t, "Recorded as 9c0d1e2-p1-correctness-1.", recorded)
	assert.NotEqual(t, first.Declared(t.Context()).Findings[0].ID, later.Declared(t.Context()).Findings[0].ID)
}

// Code read on one side supports a citation there and nowhere else, and a
// citation on the head is written without its side.
func TestRecordFinding_ACitationIsCheckedOnTheSideItNames(t *testing.T) {
	s := newToolset(t)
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
		"an unknown guidance":      `{"severity":"advisory","guidance_severity":"nit","anchor":{"kind":"change"},"problem":"p","impact":"i","remedy":"r","citations":[{"path":"a.go","start_line":1,"end_line":1}]}`,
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
			s := newToolset(t)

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
	s := newToolset(t)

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
	s := newToolset(t)

	_, err := run(t, s.RecordFinding(review.LensIntentAndScope, "p1"), quoted(
		`[{"source":"description","text":"TEN or more items   get 10 percent off."},{"source":"issue","reference":"#42","text":"Bulk discount Big orders"}]`))

	require.NoError(t, err)
	assert.Len(t, s.Declared(t.Context()).Findings, 1)
}

func TestRecordFinding_RefusesProseOverItsLimitNamingEveryFieldAndKeepsNothing(t *testing.T) {
	s := newToolset(t)
	input := func(problem, remedy string) string {
		encoded, err := json.Marshal(map[string]any{
			"severity": "advisory", "anchor": map[string]string{"kind": "change"},
			"problem": problem, "impact": "i", "remedy": remedy,
			"citations": []map[string]any{{"path": "a.go", "start_line": 1, "end_line": 2}},
		})
		require.NoError(t, err)
		return string(encoded)
	}

	_, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), input(words(81), words(82)))

	require.ErrorContains(t, err, "not recorded: problem has 81 words, and the most is 80; remedy has 82 words, and the most is 80.")
	assert.Equal(t, Declared{}, s.Declared(t.Context()))

	_, err = run(t, s.RecordFinding(review.LensCorrectness, "p1"), input(words(80), words(80)))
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
	s := newToolset(t)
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

// Ids stay unique across a change's reviews: a head sharing its first seven
// characters with an earlier one takes more of itself where an id would meet
// a carried one, for findings and refused claims alike.
func TestRecordFinding_AnIDMeetingACarriedOneTakesMoreOfTheHead(t *testing.T) {
	reads := tools.NewReads()
	reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10})
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(mock.Anything, mock.Anything, "b.go").Return([]byte("one\ntwo\n"), nil)
	s := New(reader, tools.Trees{}, reads, review.Change{Standing: review.Standing{Head: "3f9a2c1bb0", MergeBase: "41ab", Target: "main"}},
		[]review.FindingID{"3f9a2c1-p1-correctness-1", "3f9a2c1b-p1-correctness-1", "3f9a2c1-p1-correctness-refused-1"}, logging.Nop())
	record := s.RecordFinding(review.LensCorrectness, "p1")

	first, err := run(t, record, finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	require.NoError(t, err)
	second, err := run(t, record, finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	require.NoError(t, err)
	_, refused := run(t, record, finding(`[{"path":"b.go","start_line":1,"end_line":2}]`))

	assert.Equal(t, "Recorded as 3f9a2c1bb-p1-correctness-1.", first, "the seventh and eighth characters both meet a carried id")
	assert.Equal(t, "Recorded as 3f9a2c1-p1-correctness-2.", second, "an id no carried one meets stays short")
	assert.ErrorContains(t, refused, "kept as the refused claim 3f9a2c1b-p1-correctness-refused-1")
}

func TestRecordFinding_AHeadReviewedMoreTimesThanItHasCharactersStillMintsANewID(t *testing.T) {
	reads := tools.NewReads()
	reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10})
	s := New(repository.NewMockReader(t), tools.Trees{}, reads, review.Change{Standing: review.Standing{Head: "3f9", MergeBase: "41ab", Target: "main"}},
		[]review.FindingID{"3f9-p1-correctness-1", "3f9-p1-correctness-1-2"}, logging.Nop())

	recorded, err := run(t, s.RecordFinding(review.LensCorrectness, "p1"), finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))

	require.NoError(t, err)
	assert.Equal(t, "Recorded as 3f9-p1-correctness-1-3.", recorded)
}
