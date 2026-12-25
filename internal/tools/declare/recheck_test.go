package declare

import (
	"context"
	"errors"
	"slices"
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
	return NewRecheck(reader, tools.Trees{Standing: change.Standing}, reads, change, append([]Earlier{
		{Finding: review.Finding{ID: "e1", Severity: review.SeverityAdvisory}},
		{Finding: review.Finding{ID: "e2", Severity: review.SeverityBlocking}, Untouched: []Untouched{{Since: "0a1b2c3", Changed: map[string]bool{"b.go": true}}}},
	}, more...), logging.Nop())
}

var replied = []Earlier{
	{Finding: review.Finding{ID: "answered", Severity: review.SeverityBlocking}, Untouched: []Untouched{{Since: "0a1b2c3", Changed: map[string]bool{"b.go": true}}},
		Replies: []review.Reply{{By: "jo", Body: "It rounds in a.go."}}},
	{Finding: review.Finding{ID: "authors", Severity: review.SeverityBlocking}, Replies: []review.Reply{{By: "ann", ByAuthor: true, Body: "Won't fix."}}},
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
		"withdrawn when nobody replied":               {`{"id":"e1","result":"withdrawn","reason":"It rounds.",` + cited + `}`, "you were shown no reply on it"},
		"withdrawn with no reason":                    {`{"id":"answered","result":"withdrawn",` + cited + `}`, "say in reason what shows the finding was wrong"},
		"withdrawn with no citation":                  {`{"id":"answered","result":"withdrawn","reason":"It rounds."}`, "cite the lines that show it"},
		"withdrawn citing what it has not read":       {`{"id":"answered","result":"withdrawn","reason":"It rounds.","citations":[{"path":"b.go","start_line":1,"end_line":2}]}`, "you have not read b.go lines 1–2"},
		"accepted when only another person replied":   {`{"id":"answered","result":"accepted","reason":"Rare."}`, "only the change's author can accept it"},
		"accepted with no reason":                     {`{"id":"authors","result":"accepted"}`, "say in reason why the author leaves it"},
		"accepted without saying whether it concurs":  {`{"id":"authors","result":"accepted","reason":"Rare."}`, "say in concurs whether"},
		"concurring with nothing cited":               {`{"id":"authors","result":"accepted","reason":"Rare.","concurs":true}`, "cite the lines where the author's reason checks out"},
		"concurring with something else":              {`{"id":"authors","result":"holds","concurs":true}`, "concurs goes only with accepted"},
		"fixed over what did not change but answered": {`{"id":"answered","result":"fixed","reason":"It rounds.",` + cited + `}`, "or that it is withdrawn if a reply shows it was wrong"},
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
	} {
		_, err := run(t, s.RecheckFinding(review.LensTests), input)
		require.NoError(t, err)
	}

	answers := s.Declared(t.Context()).Rechecked
	assert.Equal(t, review.RecheckWithdrawn, answers["answered"].Result)
	assert.Equal(t, review.RecheckAccepted, answers["authors"].Result)
	assert.True(t, answers["authors"].Concurs)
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
	return NewRecheck(reader, tools.Trees{Standing: change.Standing}, tools.NewReads(), change, []Earlier{{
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
			s := NewRecheck(reader, tools.Trees{Standing: change.Standing}, tools.NewReads(), change, []Earlier{{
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
