package declare

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const recheckedAt review.Revision = "3f9a2c1e5b7d9f0a1c3e5b7d9f0a1c3e5b7d9f0a"

// A re-check of two findings, whose lens has read a.go lines 1–10 at the head
// and at the merge base.
func newRecheck(t *testing.T) *Toolset {
	reads := tools.NewReads()
	reads.Mark(review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10}, review.CodeRef{Path: "a.go", StartLine: 1, EndLine: 10, At: review.SideMergeBase})
	change := review.Change{Standing: review.Standing{Head: recheckedAt}}
	return NewRecheck(repository.NewMockReader(t), tools.Trees{Standing: change.Standing}, reads, change, []review.Finding{{ID: "e1", Severity: review.SeverityAdvisory}, {ID: "e2", Severity: review.SeverityBlocking}}, logging.Nop())
}

// Every closure has a cause: "fixed" stands only on code the lens read at the
// head.
func TestRecheckFinding_RefusesAnAnswerThatCannotStand(t *testing.T) {
	for name, tc := range map[string]struct{ input, want string }{
		"an id it was not given": {`{"id":"e9","result":"holds"}`, `not recorded: "e9" is not an earlier finding you were given to re-check`},
		"another result":         {`{"id":"e1","result":"wrong"}`, `not recorded: result must be holds or fixed, not "wrong"`},
		"fixed with no reason":   {`{"id":"e1","result":"fixed","reason":" ","citations":[{"path":"a.go","start_line":3,"end_line":4}]}`, "not recorded: say in reason what fixes it"},
		"fixed with no citation": {`{"id":"e1","result":"fixed","reason":"It rounds."}`, "cite lines at the change's head that show it"},
		"fixed citing only the merge base": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"a.go","start_line":3,"end_line":4,"at":"merge_base"}]}`,
			"cite lines at the change's head that show it"},
		"fixed citing what it has not read": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"b.go","start_line":1,"end_line":2}]}`,
			"not recorded: you have not read b.go lines 1–2. Read them, then answer again"},
		"fixed citing no lines": {`{"id":"e1","result":"fixed","reason":"It rounds.","citations":[{"path":"a.go","start_line":0,"end_line":2}]}`,
			"each citation needs a path and a start_line no later than its end_line"},
		"a reason too long": {`{"id":"e1","result":"holds","reason":"` + words(findingWords+1) + `"}`, "reason has 81 words, and the most is 80"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRecheck(t)

			_, err := run(t, s.RecheckFinding(review.LensTests), tc.input)

			assert.ErrorContains(t, err, tc.want)
			assert.Empty(t, s.Declared(t.Context()).Rechecked)
		})
	}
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
