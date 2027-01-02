package declare

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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

const recheckedAt review.Revision = "3f9a2c1e5b7d9f0a1c3e5b7d9f0a1c3e5b7d9f0a"

// Setup: a.go lines 1–10 are already read at the head and the merge base. For
// e2, only b.go changed since the finding was raised.
func newRecheck(t *testing.T, more ...Earlier) *Toolset {
	reads := tools.NewReads()
	reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10}, review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10, At: review.SideMergeBase})
	change := review.Change{Standing: review.Standing{Head: recheckedAt}}
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(mock.Anything, recheckedAt, "b.go").Return([]byte("one\ntwo\nthree\nfour\n"), nil).Maybe()
	return NewRecheck(reader, tools.Trees{Standing: change.Standing}, reads, change, "7c41e0a9d2b6", nil, append([]Earlier{
		{Finding: review.Finding{ID: "e1", Severity: review.SeverityAdvisory}},
		{Finding: review.Finding{ID: "e2", Severity: review.SeverityBlocking}, Untouched: []Untouched{{Since: "0a1b2c3", Changed: map[string]bool{"b.go": true}}}},
	}, more...), logging.Nop())
}

var replied = []Earlier{
	{Finding: review.Finding{ID: "answered", Severity: review.SeverityBlocking, Anchor: review.Anchor{Kind: review.AnchorChange}}, Untouched: []Untouched{{Since: "0a1b2c3", Changed: map[string]bool{"b.go": true}}},
		Replies: []review.Reply{{By: "jo", Body: "It rounds in a.go."}}},
	{Finding: review.Finding{ID: "authors", Severity: review.SeverityBlocking}, Replies: []review.Reply{{By: "ann", ByAuthor: true, Body: "Won't fix."}}},
	{Finding: review.Finding{ID: "resolved", Severity: review.SeverityBlocking}, ResolvedByAuthor: true},
	{Finding: review.Finding{ID: "unanswered", Severity: review.SeverityBlocking}, Unanswered: true},
}

func TestRecheckFinding_RefusesAnAnswerThatCannotStand(t *testing.T) {
	const cited = `"citations":[{"path":"a.go","start_line":3,"end_line":4}]`
	for name, tc := range map[string]struct{ input, want string }{
		"an id it was not given": {`{"id":"e9","result":"holds"}`, `not recorded: "e9" is not an earlier finding you were given to re-check`},
		"another result":         {`{"id":"e1","result":"wrong"}`, `not recorded: result must be holds, fixed, withdrawn or accepted, not "wrong"`},
		"fixed with no reason":   {`{"id":"e1","result":"fixed","reason":" ",` + cited + `}`, "not recorded: say in reason what fixes it"},
		"fixed with no citation": {`{"id":"e1","result":"fixed","reason":"It rounds."}`, "cite lines at the change's head that show it"},
		"fixed citing only the merge base": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"a.go","start_line":3,"end_line":4,"at":"merge_base"}]}`,
			"cite lines at the change's head that show it"},
		"fixed citing what it has not read": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"b.go","start_line":1,"end_line":2}]}`,
			"not recorded: you have not read b.go lines 1–2. Read them, then answer again"},
		"fixed citing lines that do not exist": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"b.go","start_line":4,"end_line":9}]}`,
			"not recorded: b.go has 4 lines at the change's head, so there is no line 9. Correct the citation, then answer again"},
		"fixed citing no lines": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"a.go","start_line":0,"end_line":2}]}`,
			"each citation needs a path and a start_line no later than its end_line"},
		"fixed over what did not change": {`{"id":"e2","result":"fixed","reason":"It rounds.",` + cited + `}`,
			"not recorded: nothing e2 rests on, and nothing you cite at the change's head, has changed since 0a1b2c3, where it was found"},
		"fixed citing what changed only at the merge base": {`{"id":"e2","result":"fixed","reason":"It rounds.","citations":[{"path":"a.go","start_line":3,"end_line":4},` +
			`{"path":"b.go","start_line":1,"end_line":2,"at":"merge_base"}]}`, "has changed since 0a1b2c3, where it was found"},
		"holds citing lines that do not exist": {`{"id":"e1","result":"holds","citations":[{"path":"b.go","start_line":4,"end_line":9}]}`,
			"so there is no line 9. Correct the citation, then answer again"},
		"withdrawn when nobody replied":               {`{"id":"e1","result":"withdrawn","reason":"It rounds.",` + cited + `}`, "you were shown no reply or comment that can withdraw it"},
		"withdrawn with no reason":                    {`{"id":"answered","result":"withdrawn",` + cited + `}`, "say in reason what shows the finding was wrong"},
		"withdrawn with no citation":                  {`{"id":"answered","result":"withdrawn","reason":"It rounds."}`, "cite the lines that show it"},
		"withdrawn citing what it has not read":       {`{"id":"answered","result":"withdrawn","reason":"It rounds.","citations":[{"path":"b.go","start_line":1,"end_line":2}]}`, "you have not read b.go lines 1–2"},
		"accepted when only another person replied":   {`{"id":"answered","result":"accepted","reason":"Rare."}`, "only the change's author can accept it"},
		"accepted with no reason":                     {`{"id":"authors","result":"accepted"}`, "say in reason why the author leaves it"},
		"accepted without saying whether it concurs":  {`{"id":"authors","result":"accepted","reason":"Rare."}`, "say in concurs whether"},
		"concurring with nothing cited":               {`{"id":"authors","result":"accepted","reason":"Rare.","concurs":true}`, "cite the lines where the author's reason checks out"},
		"concurring with something else":              {`{"id":"authors","result":"holds","concurs":true}`, "concurs goes only with accepted"},
		"fixed over what did not change but answered": {`{"id":"answered","result":"fixed","reason":"It rounds.",` + cited + `}`, "or that it is withdrawn if a reply or comment shows it was wrong, with any different, smaller issue you met in remains"},
		"holds with no reason, the author resolved":   {`{"id":"resolved","result":"holds"}`, "say in reason why it still holds"},
		"holds with no reason, a reply to answer":     {`{"id":"unanswered","result":"holds"}`, "Panel answers it with your reason"},
		"a reason too long":                           {`{"id":"e1","result":"holds","reason":"` + words(findingWords+1) + `"}`, "reason has 81 words, and the most is 80"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheck(t, replied...)

			_, err := run(t, s.RecheckFinding(review.LensTests), tc.input)

			assert.ErrorContains(t, err, tc.want)
			assert.Empty(t, s.Declared(t.Context()).Rechecked)
		})
	}
}

// Neither needs anything to have changed: a finding that was wrong was wrong
// from the start, and one the author leaves is unchanged.
func TestRecheckFinding_AReplyCanWithdrawAFindingAndTheAuthorCanAcceptOne(t *testing.T) {
	s := newRecheck(t, replied...)
	for _, input := range []string{
		`{"id":"answered","result":"withdrawn","reason":"It rounds.","citations":[{"path":"a.go","start_line":3,"end_line":4}]}`,
		`{"id":"authors","result":"accepted","reason":"The callers round.","concurs":true,"citations":[{"path":"a.go","start_line":3,"end_line":4}]}`,
		`{"id":"resolved","result":"holds","reason":"Nothing rounds it yet."}`,
	} {
		_, err := run(t, s.RecheckFinding(review.LensTests), input)
		require.NoError(t, err)
	}

	answers := s.Declared(t.Context()).Rechecked
	assert.Equal(t, review.RecheckWithdrawn, answers["answered"].Result)
	assert.Equal(t, review.RecheckAccepted, answers["authors"].Result)
	assert.True(t, answers["authors"].Concurs)
	assert.Equal(t, "Nothing rounds it yet.", answers["resolved"].Reason, "the reason that reopens its thread")
}

const (
	withdraws = `{"id":"answered","result":"withdrawn","reason":"It rounds.","citations":[{"path":"a.go","start_line":3,"end_line":4}]`
	drifts    = `"problem":"Its name says cents.","impact":"Readers misread it.","remedy":"Rename it."`
)

func TestRecheckFinding_WhatRemainsOfAWithdrawnBlockingFindingIsAnAdvisoryLinkedToIt(t *testing.T) {
	lines := review.Anchor{Kind: review.AnchorLines, Path: "a.go", StartLine: 7, EndLine: 8}
	for name, tc := range map[string]struct {
		citation review.CodeRef
		anchor   review.Anchor
	}{
		"on the lines it cites":                              {review.CodeRef{Path: "a.go", StartLine: 7, EndLine: 8}, lines},
		"where the finding was, when it cites no line there": {review.CodeRef{Path: "a.go", StartLine: 7, EndLine: 8, At: review.SideMergeBase}, review.Anchor{Kind: review.AnchorChange}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheck(t, replied...)
			cited, err := json.Marshal([]review.CodeRef{tc.citation})
			require.NoError(t, err)

			_, err = run(t, s.RecheckFinding(review.LensTests), withdraws+`,"remains":{`+drifts+`,"citations":`+string(cited)+`}}`)

			require.NoError(t, err)
			declared := s.Declared(t.Context())
			assert.Equal(t, review.RecheckWithdrawn, declared.Rechecked["answered"].Result)
			assert.Equal(t, map[review.FindingID]review.Finding{"answered": {
				ID: "7c41e0a-recheck-tests-3", Lens: review.LensTests, Severity: review.SeverityAdvisory, Anchor: tc.anchor,
				Substance: review.Substance{Problem: "Its name says cents.", Impact: "Readers misread it.", Remedy: "Rename it."},
				Citations: []review.CodeRef{tc.citation}, RemainsOf: "answered", RaisedAt: recheckedAt,
			}}, declared.Remains)
			assert.Empty(t, declared.Findings)

			_, err = run(t, s.RecheckFinding(review.LensTests), `{"id":"answered","result":"holds"}`)
			require.NoError(t, err)
			assert.Empty(t, s.Declared(t.Context()).Remains, "a later answer replaces the whole of the one before")
		})
	}
}

func TestRecheckFinding_WhatRemainsIsRefusedWithItsAnswer(t *testing.T) {
	const cited = `"citations":[{"path":"a.go","start_line":7,"end_line":8}]`
	remains := `,"remains":{` + drifts + `,` + cited + `}}`
	for name, tc := range map[string]struct{ input, want string }{
		"with a finding that holds": {`{"id":"answered","result":"holds"` + remains, "remains goes only with withdrawn, and only for a blocking finding"},
		"with a withdrawn advisory": {strings.Replace(withdraws, "answered", "minor", 1) + remains, "remains goes only with withdrawn, and only for a blocking finding"},
		"citing nothing":            {withdraws + `,"remains":{` + drifts + `,"citations":[]}}`, "cite the lines that what remains rests on"},
		"with no remedy":            {withdraws + `,"remains":{"problem":"p","impact":"i","remedy":" ",` + cited + `}}`, "a finding needs its problem, impact and remedy"},
		"too long":                  {withdraws + `,"remains":{"problem":"` + words(findingWords+1) + `","impact":"i","remedy":"r",` + cited + `}}`, "problem has 81 words, and the most is 80"},
		"citing lines that do not exist": {withdraws + `,"remains":{` + drifts + `,"citations":[{"path":"b.go","start_line":5,"end_line":9}]}}`,
			"b.go has 4 lines at the change's head"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheck(t, append(slices.Clone(replied), Earlier{Finding: review.Finding{ID: "minor", Severity: review.SeverityAdvisory, Anchor: review.Anchor{Kind: review.AnchorChange}}, Replies: replied[0].Replies})...)

			_, err := run(t, s.RecheckFinding(review.LensTests), tc.input)

			assert.ErrorContains(t, err, tc.want)
			declared := s.Declared(t.Context())
			assert.Empty(t, declared.Rechecked)
			assert.Empty(t, declared.Remains)
			assert.Empty(t, declared.Unsupported)
		})
	}
}

// A claim resting on unread code is listed until its code is read, the
// finding is answered otherwise, or another issue takes its place.
func TestRecheckFinding_WhatRemainsRestingOnUnreadCodeIsListedWhileItStaysUnread(t *testing.T) {
	const unread = withdraws + `,"remains":{` + drifts + `,"citations":[{"path":"b.go","start_line":1,"end_line":2}]}}`
	for name, tc := range map[string]struct {
		then   func(s *Toolset) string
		listed bool
	}{
		"withdrawn without it": {func(*Toolset) string { return withdraws + "}" }, true},
		"withdrawn without it once its code is read": {func(s *Toolset) string {
			s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 1, EndLine: 2})
			return withdraws + "}"
		}, false},
		"given again on other lines": {func(*Toolset) string {
			return withdraws + `,"remains":{` + drifts + `,"citations":[{"path":"a.go","start_line":7,"end_line":8}]}}`
		}, false},
		"held after all": {func(*Toolset) string { return `{"id":"answered","result":"holds"}` }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheck(t, replied...)
			_, err := run(t, s.RecheckFinding(review.LensTests), unread)
			require.ErrorContains(t, err, "you have not read b.go lines 1–2. Read them, then answer again")
			assert.Empty(t, s.Declared(t.Context()).Rechecked)

			_, err = run(t, s.RecheckFinding(review.LensTests), tc.then(s))

			require.NoError(t, err)
			unsupported := s.Declared(t.Context()).Unsupported
			if !tc.listed {
				assert.Empty(t, unsupported)
				return
			}
			require.Len(t, unsupported, 1)
			assert.Equal(t, "Its name says cents.", unsupported[0].Substance.Problem)
		})
	}
}

func TestRecheckFinding_AFixMustHaveChangedSinceEveryHeadTheFindingWasConfirmedAt(t *testing.T) {
	s := newRecheck(t)
	s.earlier[1].Untouched = []Untouched{{Since: "0a1b2c3", Changed: map[string]bool{"a.go": true}}, {Since: "4d5e6f7", Changed: map[string]bool{"b.go": true}}}

	_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e2","result":"fixed","reason":"It rounds.","citations":[{"path":"a.go","start_line":3,"end_line":4}]}`)

	assert.ErrorContains(t, err, "has changed since 4d5e6f7, where it was found")
	assert.Empty(t, s.Declared(t.Context()).Rechecked)
}

// A finding is found at "raised" and held again at "held". Files: old.go is
// removed after "held", moved.go is renamed, early.go is removed before
// "held", and a.go stays.
func newRecheckOfRemoved(t *testing.T) *Toolset {
	change := review.Change{Standing: review.Standing{Head: recheckedAt}}
	reader := repository.NewMockReader(t)
	reader.EXPECT().File(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, at review.Revision, path string) ([]byte, error) {
		there := map[review.Revision][]string{"raised": {"a.go", "old.go", "moved.go", "early.go"}, "held": {"a.go", "old.go", "moved.go"}, recheckedAt: {"a.go", "new.go"}}
		if slices.Contains(there[at], path) {
			return []byte("one\n"), nil
		}
		return nil, repository.ErrNotFound
	}).Maybe()
	reader.EXPECT().Hunks(mock.Anything, mock.Anything, recheckedAt).Return([]review.Hunk{{Path: "old.go", OldStart: 1, OldLines: 1}, {Path: "new.go", OldPath: "moved.go"}}, nil).Maybe()
	return NewRecheck(reader, tools.Trees{Standing: change.Standing}, tools.NewReads(), change, "7c41e0a9d2b6", nil, []Earlier{{
		Finding: review.Finding{ID: "e1", Anchor: review.Anchor{Kind: review.AnchorFile, Path: "old.go"},
			Citations: []review.CodeRef{{Path: "moved.go"}, {Path: "early.go"}, {Path: "a.go"}}},
		FoundAt: []review.Revision{"raised", "held"},
	}}, logging.Nop())
}

func TestRecheckFinding_ARemovedFileShowsAFixWithNoCitation(t *testing.T) {
	s := newRecheckOfRemoved(t)

	_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e1","result":"fixed","reason":"The parser is gone.","gone":"./old.go"}`)

	require.NoError(t, err)
	assert.Equal(t, review.Recheck{Lens: review.LensTests, Result: review.RecheckFixed, Reason: "The parser is gone.", Gone: "old.go", At: recheckedAt},
		s.Declared(t.Context()).Rechecked["e1"])
}

func TestRecheckFinding_AFileThatWasNotRemovedSinceTheFindingShowsNoFix(t *testing.T) {
	for name, tc := range map[string]struct{ input, want string }{
		"still there":                      {`"reason":"Gone.","gone":"a.go"`, "a.go is still there at the change's head"},
		"renamed":                          {`"reason":"Gone.","gone":"moved.go"`, "moved.go is now new.go, not gone: read it there"},
		"gone when the finding was held":   {`"reason":"Gone.","gone":"early.go"`, "early.go was already gone at held, where e1 was found"},
		"a file the finding does not cite": {`"reason":"Gone.","gone":"other.go"`, "e1 does not rest on other.go"},
		"no reason":                        {`"gone":"old.go"`, "say in reason what fixes it"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheckOfRemoved(t)

			_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e1","result":"fixed",`+tc.input+`}`)

			assert.ErrorContains(t, err, tc.want)
			assert.Empty(t, s.Declared(t.Context()).Rechecked)
		})
	}
}

func TestRecheckFinding_ARemovedFileNeverComesWithAFindingThatHolds(t *testing.T) {
	s := newRecheckOfRemoved(t)

	_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e1","result":"holds","gone":"old.go"}`)

	assert.ErrorContains(t, err, "answer fixed, or leave gone out")
	assert.Empty(t, s.Declared(t.Context()).Rechecked)
}

// What Panel cannot read is never taken as absent.
func TestRecheckFinding_ARemovalThatCannotBeCheckedShowsNoFix(t *testing.T) {
	for name, tc := range map[string]struct {
		unread review.Revision
		want   string
	}{
		"at the head":              {recheckedAt, "whether old.go is gone could not be checked"},
		"where the finding was at": {"raised", "whether old.go was there at raised could not be checked, so cite lines"},
	} {
		t.Run(name, func(t *testing.T) {
			change := review.Change{Standing: review.Standing{Head: recheckedAt}}
			reader := repository.NewMockReader(t)
			reader.EXPECT().File(mock.Anything, tc.unread, "old.go").Return(nil, errors.New("bad object")).Once()
			reader.EXPECT().File(mock.Anything, recheckedAt, "old.go").Return(nil, repository.ErrNotFound).Maybe()
			s := NewRecheck(reader, tools.Trees{Standing: change.Standing}, tools.NewReads(), change, "7c41e0a9d2b6", nil, []Earlier{{
				Finding: review.Finding{ID: "e1", Anchor: review.Anchor{Kind: review.AnchorFile, Path: "old.go"}}, FoundAt: []review.Revision{"raised"},
			}}, logging.Nop())

			_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e1","result":"fixed","reason":"Gone.","gone":"old.go"}`)

			assert.ErrorContains(t, err, tc.want)
			assert.Empty(t, s.Declared(t.Context()).Rechecked)
		})
	}
}

func TestRecheckFinding_AFixMayBeInAnotherFileThatChanged(t *testing.T) {
	s := newRecheck(t)
	s.reads.Mark(review.CodeRef{Path: "b.go", StartLine: 1, EndLine: 4})

	_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e2","result":"fixed","reason":"A test pins it.","citations":[{"path":"b.go","start_line":1,"end_line":4}]}`)

	require.NoError(t, err)
	assert.Equal(t, review.RecheckFixed, s.Declared(t.Context()).Rechecked["e2"].Result)
}

// Nothing is silently lost: a re-check is reminded of what it left unanswered
// before it may finish, and the last answer given for a finding stands.
func TestRecheckFinding_FinishRemindsOfFindingsLeftWithoutAnAnswer(t *testing.T) {
	s := newRecheck(t)
	recheck := s.RecheckFinding(review.LensTests)
	_, err := run(t, recheck, `{"id":"e1","result":"holds"}`)
	require.NoError(t, err)

	_, err = run(t, s.Finish(), `{}`)
	assert.EqualError(t, err, "not finished: no answer for e2 (blocking). A finding without one stays open, and a blocking one keeps the change blocked. "+
		"If any is fixed, answer for it now with recheck_finding; if none is, call finish again")
	assert.False(t, s.Finished())

	said, err := run(t, recheck, `{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"./a.go","start_line":3,"end_line":4,"at":"head"}]}`)
	require.NoError(t, err)
	assert.Equal(t, "Recorded: e1, fixed.", said)
	_, err = run(t, recheck, `{"id":"e2","result":"holds"}`)
	require.NoError(t, err)
	_, err = run(t, s.Finish(), `{}`)
	require.NoError(t, err)

	declared := s.Declared(t.Context())
	assert.True(t, declared.Finished)
	assert.Equal(t, map[review.FindingID]review.Recheck{
		"e1": {Lens: review.LensTests, Result: review.RecheckFixed, Reason: "It rounds.", Citations: []review.CodeRef{{Path: "a.go", StartLine: 3, EndLine: 4}}, At: recheckedAt},
		"e2": {Lens: review.LensTests, Result: review.RecheckHolds, At: recheckedAt},
	}, declared.Rechecked)
	_, err = run(t, recheck, `{"id":"e1","result":"holds"}`)
	assert.ErrorIs(t, err, errFinished)
}

// "holds" would say the lens found the issue at this head, which it never did.
func TestRecheckFinding_AFindingLeftUnansweredAfterTheReminderIsGivenNoAnswer(t *testing.T) {
	s := newRecheck(t)
	_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"e1","result":"holds"}`)
	require.NoError(t, err)
	_, err = run(t, s.Finish(), `{}`)
	require.Error(t, err)

	_, err = run(t, s.Finish(), `{}`)

	require.NoError(t, err)
	declared := s.Declared(t.Context())
	assert.True(t, declared.Finished)
	assert.Equal(t, map[review.FindingID]review.Recheck{"e1": {Lens: review.LensTests, Result: review.RecheckHolds, At: recheckedAt}}, declared.Rechecked)
}

// Every Specialist of a review is offered the same tools, so each refuses what
// is not its work.
func TestRecheckFinding_ARecheckRaisesNothingAndALensOnAPartitionRechecksNothing(t *testing.T) {
	s := newRecheck(t)
	_, err := run(t, s.RecordFinding(review.LensTests, ""), finding(`[{"path":"a.go","start_line":3,"end_line":4}]`))
	assert.ErrorIs(t, err, errRaisesNothing)
	assert.Empty(t, s.Declared(t.Context()).Findings)

	_, err = run(t, newToolset(t).RecheckFinding(review.LensTests), `{"id":"e1","result":"holds"}`)
	assert.ErrorContains(t, err, `"e1" is not an earlier finding you were given to re-check`)
}

// Nobody has checked a reported problem, so confirming one takes evidence too,
// and rejecting one takes no reply.
func TestRecheckFinding_AReportedProblemIsConfirmedOrRejectedOnEvidence(t *testing.T) {
	const cited = `,"citations":[{"path":"a.go","start_line":3,"end_line":4}]`
	for name, tc := range map[string]struct{ answer, refused string }{
		"confirmed":                      {answer: `"result":"holds"` + cited},
		"rejected":                       {answer: `"result":"withdrawn","reason":"It rounds."` + cited},
		"fixed":                          {answer: `"result":"fixed","reason":"It rounds now."` + cited},
		"confirmed with nothing cited":   {`"result":"holds"`, "cite the lines that show it"},
		"rejected with no reason":        {`"result":"withdrawn"` + cited, "say in reason what shows that it is not a problem"},
		"rejected with nothing cited":    {`"result":"withdrawn","reason":"It rounds."`, "cite the lines that show that it is not a problem"},
		"accepted":                       {`"result":"accepted","reason":"Rare.","concurs":false`, "result must be holds, fixed or withdrawn"},
		"rejected with something for it": {`"result":"withdrawn","reason":"It rounds."` + cited + `,"remains":{` + drifts + cited + `}`, "only for a blocking finding a review raised"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheck(t, Earlier{Finding: review.Finding{ID: "a1", Severity: review.SeverityBlocking}, Reported: true})

			_, err := run(t, s.RecheckFinding(review.LensTests), `{"id":"a1",`+tc.answer+`}`)

			_, answered := s.Declared(t.Context()).Rechecked["a1"]
			assert.Equal(t, tc.refused == "", answered)
			if tc.refused != "" {
				assert.ErrorContains(t, err, tc.refused)
				return
			}
			require.NoError(t, err)
		})
	}
}
