package convener

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
)

const recheckedHead review.Revision = "2222222222222222222222222222222222222222"

// An earlier finding about app/orders.py, raised by the lenses given.
func raised(id string, lenses ...review.Lens) review.Finding {
	finding := review.Finding{
		ID: review.FindingID(id), Lens: lenses[0], Severity: review.SeverityBlocking,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3},
		Substance: review.Substance{Problem: "p", Impact: "i", Remedy: "r"},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 1, EndLine: 3}},
	}
	if len(lenses) > 1 {
		for _, lens := range lenses {
			member := origin(finding)
			member.Lens = lens
			if lens != finding.Lens {
				member.ID += "-" + review.FindingID(lens)
			}
			finding.MergedFrom = append(finding.MergedFrom, member)
		}
	}
	return finding
}

func afterPlanCarrying(plan review.Plan, carried ...review.Finding) *reviewing {
	r := afterPlan(plan, time.Time{})
	r.applied = rules.Merge(rules.Operator{}, rules.Repository{})
	r.carried = carried
	return r
}

// A runner whose re-checks give each lens's answers and finish, except those
// of a lens with none, and whose other lenses find nothing.
func answering(t *testing.T, answers map[review.Lens][]string) (*MockRunner, func() []persona.Assignment) {
	var mu sync.Mutex
	var given []persona.Assignment
	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
			mu.Lock()
			given = append(given, a)
			mu.Unlock()
			if a.Partition == "" {
				if answers[a.Lens] == nil {
					return persona.Result{Shortfall: "its model refused to continue"}, nil
				}
				for _, answer := range answers[a.Lens] {
					if _, err := box.Run(ctx, "read_file", []byte(`{"path":"app/orders.py"}`)); err != nil {
						return persona.Result{}, err
					}
					if _, err := box.Run(ctx, "recheck_finding", []byte(answer)); err != nil {
						return persona.Result{}, err
					}
				}
			}
			if _, _ = box.Run(ctx, "finish", nil); !box.Finished() {
				return persona.Result{Shortfall: "it never finished"}, nil
			}
			return persona.Result{Finished: true}, nil
		}).Maybe()
	return runner, func() []persona.Assignment {
		mu.Lock()
		defer mu.Unlock()
		return append([]persona.Assignment(nil), given...)
	}
}

func fixedAnswer(id string) string {
	return `{"id":"` + id + `","result":"fixed","reason":"It rounds now.","citations":[{"path":"app/orders.py","start_line":2,"end_line":3}]}`
}

func holdsAnswer(id string) string { return `{"id":"` + id + `","result":"holds"}` }

// Every lens that raised a finding still open answers for it, and it keeps each
// one's last answer, whole and open whatever they say.
func TestExamine_AnEarlierFindingKeepsWhatEachLensThatRaisedItAnswers(t *testing.T) {
	result := func(lens review.Lens, said review.RecheckResult) review.Recheck {
		recheck := review.Recheck{Lens: lens, Result: said, At: head}
		if said == review.RecheckFixed {
			recheck.Reason, recheck.Citations = "It rounds now.", []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 3}}
		}
		return recheck
	}
	both := []review.Lens{review.LensCorrectness, review.LensTests}
	refused := []review.Shortfall{{Lens: review.LensTests, Reason: "earlier findings were not re-checked, so they stay open: its model refused to continue"}}
	for name, tc := range map[string]struct {
		lenses     []review.Lens
		before     []review.Recheck
		off        []review.Lens
		answers    map[review.Lens][]string
		rechecks   []review.Recheck
		shortfalls []review.Shortfall
	}{
		"its one lens finds it fixed": {lenses: both[:1], answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}},
		"its one lens finds it holds": {lenses: both[:1], answers: map[review.Lens][]string{review.LensCorrectness: {holdsAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckHolds)}},
		"both lenses find it fixed": {lenses: both, answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}, review.LensTests: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed), result(review.LensTests, review.RecheckFixed)}},
		"one of two finds it holds": {lenses: both, answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}, review.LensTests: {holdsAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed), result(review.LensTests, review.RecheckHolds)}},
		"one of two falls short": {lenses: both, answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}, shortfalls: refused},
		"one of two said fixed only at an earlier review": {lenses: both, before: []review.Recheck{{Lens: review.LensTests, Result: review.RecheckFixed, At: recheckedHead}},
			answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{{Lens: review.LensTests, Result: review.RecheckFixed, At: recheckedHead},
				result(review.LensCorrectness, review.RecheckFixed)}, shortfalls: refused},
		"one of two is turned off": {lenses: both, off: both[1:], answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}},
		"its one lens is turned off": {lenses: both[1:], off: both[1:]},
	} {
		t.Run(name, func(t *testing.T) {
			runner, _ := answering(t, tc.answers)
			c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000)
			before := raised("e1", tc.lenses...)
			before.Rechecks = tc.before
			r := afterPlanCarrying(partitionPlan(), before, earlierFixed)
			r.applied = rules.Merge(rules.Operator{Lenses: rules.OperatorLenses{Off: tc.off}}, rules.Repository{})

			require.NoError(t, c.examine(t.Context(), r))

			want := before
			want.Rechecks = tc.rechecks
			assert.Equal(t, []review.Finding{want, earlierFixed}, r.carried, "nothing but its re-checks changes")
			assert.Equal(t, tc.shortfalls, r.shortfalls)
			assert.Equal(t, tc.before, before.Rechecks, "the previous artifact is left as it was")
		})
	}
}

// What a re-check answered before falling short counts for nothing.
func TestExamine_ARecheckThatDoesNotFinishAnswersForNoneOfItsFindings(t *testing.T) {
	runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}})
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000)
	first, second := raised("e1", review.LensCorrectness), raised("e2", review.LensCorrectness)
	r := afterPlanCarrying(partitionPlan(), first, second)

	require.NoError(t, c.examine(t.Context(), r))

	assert.Equal(t, []review.Finding{first, second}, r.carried)
	assert.Equal(t, []review.Shortfall{{Lens: review.LensCorrectness, Reason: "earlier findings were not re-checked, so they stay open: it never finished"}}, r.shortfalls)
}

// A re-check takes its share from what the lenses divide, and starts with the
// bytes they start with, instructions and tools included, once those are
// stored.
func TestExamine_ARecheckRunsBesideThePartitionsLensesOnAShareOfTheirs(t *testing.T) {
	runner, given := answering(t, map[review.Lens][]string{review.LensCorrectness: {holdsAnswer("e1")}, review.LensTests: {holdsAnswer("e1"), holdsAnswer("e2")}})
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 70_000)
	r := afterPlanCarrying(partitionPlan(), raised("e1", review.LensCorrectness, review.LensTests), raised("e2", review.LensTests))

	require.NoError(t, c.examine(t.Context(), r))

	require.Len(t, given(), 5, "one for each of three assignments, and one for each lens holding an open finding")
	assert.NotEmpty(t, given()[0].Partition, "a partition's first lens stores what is shared")
	rechecked := map[review.Lens]string{}
	for _, a := range given() {
		assert.Equal(t, 5_300, a.Budget.Tokens, "26,500 over five, not three")
		assert.NotNil(t, a.Pool)
		assert.Equal(t, given()[0].Opening[0], a.Opening[0])
		assert.Equal(t, charter.Rechecking(), a.Charter)
		if a.Partition == "" {
			rechecked[a.Lens] = a.Opening[1].Text
		}
	}
	require.Len(t, rechecked, 2)
	assert.NotContains(t, rechecked[review.LensCorrectness], "\ne2 (")
	assert.Contains(t, rechecked[review.LensTests], "\ne1 (")
	assert.Contains(t, rechecked[review.LensTests], "\ne2 (")
	require.Len(t, r.used, 5)
	assert.Equal(t, "specialist", r.used[4].persona)
	assert.Empty(t, r.used[4].partition)
}

// Every open finding is re-checked, whether or not anything is examined anew.
func TestExamine_WithNoPartitionEarlierFindingsAreStillRechecked(t *testing.T) {
	runner, given := answering(t, map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}, review.LensTests: {fixedAnswer("e1")}})
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 1_000_000)
	r := afterPlanCarrying(review.Plan{Scope: review.ScopeWhole}, raised("e1", review.LensCorrectness, review.LensTests))

	require.NoError(t, c.examine(t.Context(), r))

	assert.Len(t, given(), 2)
	assert.Len(t, r.carried[0].Rechecks, 2)
}

func TestExamine_ARecheckTheBudgetOrTheTimeLeavesNothingForIsAShortfall(t *testing.T) {
	for name, tc := range map[string]struct {
		tokenCap  int
		examining time.Time
		reason    string
	}{
		"budget": {synthesizerTokens + 2, time.Time{}, "the budget left nothing for it"},
		"time":   {1_000_000, fixed, "the review ran out of time"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newConvener(t, NewMockRunner(t), newReader(t, files(), changePatch()), tc.tokenCap)
			open := raised("e1", review.LensCorrectness)
			r := afterPlanCarrying(review.Plan{}, open)
			r.until.examining = tc.examining

			require.NoError(t, c.examine(t.Context(), r))

			assert.Equal(t, []review.Finding{open}, r.carried)
			assert.Equal(t, []review.Shortfall{{Lens: review.LensCorrectness, Reason: "earlier findings were not re-checked, so they stay open: " + tc.reason}}, r.shortfalls)
		})
	}
}
