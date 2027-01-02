package convener

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/charter"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules"
	"github.com/one-harsh/panel/internal/tools/declare"
)

const (
	raisedHead    review.Revision = "1111111111111111111111111111111111111111"
	recheckedHead review.Revision = "2222222222222222222222222222222222222222"
)

// An earlier finding about app/orders.py, raised by the lenses given.
func raised(id string, lenses ...review.Lens) review.Finding {
	finding := review.Finding{
		ID: review.FindingID(id), Lens: lenses[0], Severity: review.SeverityBlocking, RaisedAt: raisedHead,
		Anchor:    review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 2, EndLine: 3},
		Substance: review.Substance{Problem: "p", Impact: "i", Remedy: "r"},
		Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 1, EndLine: 3}},
	}
	if len(lenses) > 1 {
		for _, lens := range lenses {
			member := origin(finding)
			member.Lens, member.RaisedAt = lens, raisedHead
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
	r.request.Previous = &review.Artifact{Change: review.Change{Standing: review.Standing{Head: recheckedHead}, Description: change.Description}}
	r.applied = rules.Merge(rules.Operator{}, rules.Repository{})
	r.carried = carried
	return r
}

func movedReader(t *testing.T, hunks ...review.Hunk) *repository.MockReader {
	reader := newReader(t, files(), changePatch())
	reader.EXPECT().Resolve(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, ref string) (review.Revision, error) {
		return review.Revision(ref), nil
	}).Maybe()
	for _, since := range []review.Revision{raisedHead, recheckedHead} {
		reader.EXPECT().Hunks(mock.Anything, since, head).Return(hunks, nil).Maybe()
	}
	return reader
}

// A runner whose re-checks give each lens's answers and finish, except those
// of a lens with none, and whose other lenses find nothing. One given an empty
// list finishes a second time, which leaves its findings unanswered.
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
			if given := answers[a.Lens]; given != nil && len(given) == 0 {
				_, _ = box.Run(ctx, "finish", nil)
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

func TestExamine_AnEarlierFindingClosesOnlyWhenEveryLensThatRaisedItFindsItFixed(t *testing.T) {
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
		closed     bool
		shortfalls []review.Shortfall
	}{
		"its one lens finds it fixed": {lenses: both[:1], answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}, closed: true},
		"its one lens finds it holds": {lenses: both[:1], answers: map[review.Lens][]string{review.LensCorrectness: {holdsAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckHolds)}},
		"both lenses find it fixed": {lenses: both, answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}, review.LensTests: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed), result(review.LensTests, review.RecheckFixed)}, closed: true},
		"one of two finds it holds": {lenses: both, answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}, review.LensTests: {holdsAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed), result(review.LensTests, review.RecheckHolds)}},
		"one of two falls short": {lenses: both, answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}, shortfalls: refused},
		"one of two said fixed only at an earlier review": {lenses: both, before: []review.Recheck{{Lens: review.LensTests, Result: review.RecheckFixed, At: recheckedHead}},
			answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{{Lens: review.LensTests, Result: review.RecheckFixed, At: recheckedHead},
				result(review.LensCorrectness, review.RecheckFixed)}, shortfalls: refused},
		"its one lens answered at an earlier review too": {lenses: both[:1], before: []review.Recheck{{Lens: review.LensCorrectness, Result: review.RecheckHolds, At: recheckedHead}},
			answers:  map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}, closed: true},
		"one of two is turned off": {lenses: both, off: both[1:], answers: map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}},
			rechecks: []review.Recheck{result(review.LensCorrectness, review.RecheckFixed)}},
		"its one lens is turned off": {lenses: both[1:], off: both[1:]},
	} {
		t.Run(name, func(t *testing.T) {
			runner, _ := answering(t, tc.answers)
			c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
			before := raised("e1", tc.lenses...)
			before.Rechecks = tc.before
			r := afterPlanCarrying(partitionPlan(), before, earlierFixed)
			r.applied = rules.Merge(rules.Operator{Lenses: rules.OperatorLenses{Off: tc.off}}, rules.Repository{})

			require.NoError(t, c.examine(t.Context(), r))

			want := before
			want.Rechecks = tc.rechecks
			if tc.closed {
				want.Closure = &review.Closure{Cause: review.ClosureFixed, By: "Panel", At: head}
			}
			assert.Equal(t, []review.Finding{want, earlierFixed}, r.carried, "nothing but its closure and its re-checks changes")
			assert.Equal(t, tc.shortfalls, r.shortfalls)
			assert.Equal(t, tc.before, before.Rechecks, "the previous artifact is left as it was")
		})
	}
}

func TestClosureFrom_WhatRestsOnPanelsJudgementNeedsEveryLens(t *testing.T) {
	fixed, holds := review.Recheck{Result: review.RecheckFixed}, review.Recheck{Result: review.RecheckHolds}
	withdrawn, accepted := review.Recheck{Result: review.RecheckWithdrawn}, review.Recheck{Result: review.RecheckAccepted}
	concurs := review.Recheck{Result: review.RecheckAccepted, Concurs: true}
	replies := []review.Reply{{By: "ann", ByAuthor: true}, {By: "jo"}}
	byPanel := func(cause review.ClosureCause) *review.Closure { return &review.Closure{Cause: cause, By: "Panel"} }
	byAuthor := func(concurs bool) *review.Closure {
		return &review.Closure{Cause: review.ClosureAccepted, By: "ann", Concurs: concurs}
	}
	for name, tc := range map[string]struct {
		answers []review.Recheck
		lenses  int
		want    *review.Closure
	}{
		"both fixed":                        {[]review.Recheck{fixed, fixed}, 2, byPanel(review.ClosureFixed)},
		"both withdrawn":                    {[]review.Recheck{withdrawn, withdrawn}, 2, byPanel(review.ClosureWithdrawn)},
		"one withdrawn, one holds":          {[]review.Recheck{withdrawn, holds}, 2, nil},
		"one withdrawn, one fixed":          {[]review.Recheck{withdrawn, fixed}, 2, nil},
		"one withdrawn, one not answered":   {[]review.Recheck{withdrawn}, 2, nil},
		"both concur":                       {[]review.Recheck{concurs, concurs}, 2, byAuthor(true)},
		"one concurs, one does not":         {[]review.Recheck{concurs, accepted}, 2, byAuthor(false)},
		"one concurs, one says it holds":    {[]review.Recheck{concurs, holds}, 2, byAuthor(false)},
		"one concurs, one not answered":     {[]review.Recheck{concurs}, 2, byAuthor(false)},
		"accepted without Panel concurring": {[]review.Recheck{accepted}, 1, byAuthor(false)},
		"nothing answered":                  {nil, 1, nil},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, closureFrom(tc.answers, tc.lenses, replies))
		})
	}
}

func TestExamine_WhatRemainsIsRaisedOnlyWhenEveryLensWithdrawsTheFinding(t *testing.T) {
	const withdraws = `{"id":"e1","result":"withdrawn","reason":"The caller rounds.","citations":[{"path":"app/orders.py","start_line":2,"end_line":3}]`
	leaving := withdraws + `,"remains":{"problem":"p","impact":"i","remedy":"r","citations":[{"path":"app/orders.py","start_line":2,"end_line":2}]}}`
	for name, tc := range map[string]struct {
		tests []string
		left  []review.Lens
	}{
		"both withdraw it, one leaving an issue":      {[]string{withdraws + "}"}, []review.Lens{review.LensCorrectness}},
		"both withdraw it, each leaving an issue":     {[]string{leaving}, []review.Lens{review.LensCorrectness, review.LensTests}},
		"the other lens says it holds":                {[]string{holdsAnswer("e1")}, nil},
		"the other lens's re-check does not complete": {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: {leaving}, review.LensTests: tc.tests})
			c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
			r := afterPlanCarrying(partitionPlan(), raised("e1", review.LensCorrectness, review.LensTests))
			r.replies = map[review.FindingID][]review.Reply{"e1": {{By: "jo", Body: "The caller rounds."}}}

			require.NoError(t, c.examine(t.Context(), r))

			assert.Equal(t, tc.left != nil, r.carried[0].Closure != nil)
			var left []review.Lens
			for _, finding := range r.findings {
				assert.Equal(t, review.FindingID("e1"), finding.RemainsOf)
				assert.Equal(t, review.SeverityAdvisory, finding.Severity)
				left = append(left, finding.Lens)
			}
			assert.Equal(t, tc.left, left)
		})
	}
}

func TestExamine_AReplyIsAnsweredWithTheReasonsOfTheLensesThatFindItHolds(t *testing.T) {
	const withdraws = `{"id":"e1","result":"withdrawn","reason":"The caller rounds.","citations":[{"path":"app/orders.py","start_line":2,"end_line":3}]}`
	const drifts, untested = `{"id":"e1","result":"holds","reason":"It drifts."}`, `{"id":"e1","result":"holds","reason":"No test pins it."}`
	for name, tc := range map[string]struct {
		correctness, tests []string
		answered           bool
		want               string
	}{
		"both find it holds":             {correctness: []string{drifts}, tests: []string{untested}, want: "It drifts. No test pins it."},
		"one is persuaded":               {correctness: []string{withdraws}, tests: []string{untested}, want: "No test pins it."},
		"one falls short":                {correctness: []string{drifts}, want: "It drifts."},
		"one persuaded, one falls short": {correctness: []string{withdraws}},
		"both are persuaded":             {correctness: []string{withdraws}, tests: []string{withdraws}},
		"the reply has its answer":       {correctness: []string{drifts}, tests: []string{untested}, answered: true},
	} {
		t.Run(name, func(t *testing.T) {
			runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: tc.correctness, review.LensTests: tc.tests})
			c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
			r := afterPlanCarrying(partitionPlan(), raised("e1", review.LensCorrectness, review.LensTests))
			r.replies = map[review.FindingID][]review.Reply{"e1": {{By: "jo", Body: "The caller rounds."}}}
			if !tc.answered {
				r.unanswered = map[review.FindingID]string{"e1": "r1"}
			}

			require.NoError(t, c.examine(t.Context(), r))

			var want *review.Answer
			if tc.want != "" {
				want = &review.Answer{To: "r1", Reason: tc.want}
			}
			assert.Equal(t, want, r.carried[0].Answer)
		})
	}
}

func TestToAnswer_OnlyTheLastReplyOfAFindingsFirstThreadThatHasNoAnswer(t *testing.T) {
	replies := []review.Reply{{By: "ann", Body: "It is kept."}, {By: "jo", Body: "It is kept."}}
	last := nameOfLast(replies)
	threads := []Thread{{Risk: "r1"}, {Finding: "e1", Answered: []string{nameOfLast(replies[:1])}}, {Finding: "e2", Answered: []string{last}}, {Finding: "e2"}}

	waiting := toAnswer(map[review.FindingID][]review.Reply{"e1": replies, "e2": replies, "silent": nil}, threads)

	assert.Equal(t, map[review.FindingID]string{"e1": last}, waiting)
}

func TestExamine_ACommentOnTheChangeClosesAFindingWithNoThread(t *testing.T) {
	const cited = `"citations":[{"path":"app/orders.py","start_line":2,"end_line":3}]`
	for name, tc := range map[string]struct {
		answer string
		said   review.Reply
		want   *review.Closure
	}{
		"withdrawn": {`{"id":"e1","result":"withdrawn","reason":"The caller rounds.",` + cited + `}`, review.Reply{By: "jo", Body: "The caller rounds."},
			&review.Closure{Cause: review.ClosureWithdrawn, By: "Panel", At: head}},
		"accepted": {`{"id":"e1","result":"accepted","reason":"It is rare.","concurs":false}`, review.Reply{By: "ann", ByAuthor: true, Body: "Leaving it."},
			&review.Closure{Cause: review.ClosureAccepted, By: "ann", At: head}},
	} {
		t.Run(name, func(t *testing.T) {
			runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: {tc.answer}})
			c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
			r := afterPlanCarrying(partitionPlan(), raised("e1", review.LensCorrectness))
			r.comments = []review.Reply{tc.said}

			err := c.examine(t.Context(), r)

			require.NoError(t, err)
			assert.Equal(t, tc.want, r.carried[0].Closure)
		})
	}
}

func TestExamine_ARecheckThatDoesNotFinishLeavesAllItsFindingsOpen(t *testing.T) {
	runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: {fixedAnswer("e1")}})
	c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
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
	c := newConvener(t, runner, movedReader(t, editOrders), 70_000)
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
	c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
	r := afterPlanCarrying(review.Plan{Scope: review.ScopeWhole}, raised("e1", review.LensCorrectness, review.LensTests))

	require.NoError(t, c.examine(t.Context(), r))

	assert.Len(t, given(), 2)
	assert.NotNil(t, r.carried[0].Closure)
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
			c := newConvener(t, NewMockRunner(t), movedReader(t, editOrders), tc.tokenCap)
			open := raised("e1", review.LensCorrectness)
			r := afterPlanCarrying(review.Plan{}, open)
			r.until.examining = tc.examining

			require.NoError(t, c.examine(t.Context(), r))

			assert.Equal(t, []review.Finding{open}, r.carried)
			assert.Equal(t, []review.Shortfall{{Lens: review.LensCorrectness, Reason: "earlier findings were not re-checked, so they stay open: " + tc.reason}}, r.shortfalls)
		})
	}
}

func TestUntouched_NamesTheHeadsSinceWhichNothingAFindingRestsOnChanged(t *testing.T) {
	elsewhere := review.Hunk{Path: "docs/notes.md", NewStart: 1, NewLines: 1}
	with := func(edit func(*review.Finding)) review.Finding {
		finding := raised("e1", review.LensCorrectness)
		edit(&finding)
		return finding
	}
	quoting := func(source review.QuoteSource, reference string) review.Finding {
		return with(func(f *review.Finding) {
			f.Quotes = []review.Quote{{Source: source, Reference: reference, Text: "Name the amount"}}
		})
	}
	since := func(at review.Revision, changed ...string) []declare.Untouched {
		paths := map[string]bool{}
		for _, path := range changed {
			paths[path] = true
		}
		return []declare.Untouched{{Since: at, Changed: paths}}
	}
	for name, tc := range map[string]struct {
		finding                     review.Finding
		sinceRaised, sinceRechecked []review.Hunk
		description                 string
		want                        []declare.Untouched
	}{
		"its file changed":          {finding: with(func(*review.Finding) {}), sinceRaised: []review.Hunk{editOrders}},
		"only another file changed": {finding: with(func(*review.Finding) {}), sinceRaised: []review.Hunk{elsewhere}, want: since(raisedHead, "docs/notes.md")},
		"its file was renamed":      {finding: with(func(*review.Finding) {}), sinceRaised: []review.Hunk{{Path: "app/totals.py", OldPath: "app/orders.py"}}},
		"a file it only cites changed": {finding: with(func(f *review.Finding) {
			f.Citations = append(f.Citations, review.CodeRef{Path: "docs/notes.md", StartLine: 1, EndLine: 1})
		}), sinceRaised: []review.Hunk{elsewhere}},
		"it is about the whole change, which moved": {finding: with(func(f *review.Finding) { f.Anchor, f.Citations = review.Anchor{Kind: review.AnchorChange}, nil }),
			sinceRaised: []review.Hunk{elsewhere}},
		"it is about the whole change, which did not": {finding: with(func(f *review.Finding) { f.Anchor, f.Citations = review.Anchor{Kind: review.AnchorChange}, nil }),
			want: since(raisedHead)},
		"the description it quotes changed":      {finding: quoting(review.QuoteDescription, ""), description: "Another."},
		"the issue it quotes is no longer given": {finding: quoting(review.QuoteIssue, "#1")},
		"the description it does not quote changed": {finding: with(func(*review.Finding) {}), description: "Another.",
			want: since(raisedHead)},
		"changed since raised but not since a re-check found it holds": {finding: with(func(f *review.Finding) {
			f.Rechecks = []review.Recheck{{Lens: review.LensCorrectness, Result: review.RecheckHolds, At: recheckedHead}}
		}), sinceRaised: []review.Hunk{editOrders}, want: since(recheckedHead)},
		// A previous "fixed" answer does not count as confirming the finding.
		"changed since raised and found fixed by a re-check": {finding: with(func(f *review.Finding) {
			f.Rechecks = []review.Recheck{{Lens: review.LensCorrectness, Result: review.RecheckFixed, At: recheckedHead}, {Lens: review.LensTests, Result: review.RecheckHolds, At: recheckedHead}}
		}), sinceRaised: []review.Hunk{editOrders}},
		"raised where no artifact said": {finding: with(func(f *review.Finding) { f.RaisedAt = "" }), sinceRaised: []review.Hunk{editOrders},
			want: since(recheckedHead)},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().Resolve(mock.Anything, mock.Anything).Return(head, nil).Maybe()
			reader.EXPECT().Hunks(mock.Anything, raisedHead, head).Return(tc.sinceRaised, nil).Maybe()
			reader.EXPECT().Hunks(mock.Anything, recheckedHead, head).Return(tc.sinceRechecked, nil).Maybe()
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
			r := afterPlanCarrying(review.Plan{}, tc.finding)
			if tc.description != "" {
				r.request.Previous.Change.Description = tc.description
			}
			r.request.Previous.Change.Issues = []review.Issue{{Reference: "#1", Title: "Name the amount"}}

			untouched, err := c.untouched(t.Context(), r, tc.finding, foundAt(tc.finding, review.LensCorrectness, r.request.Previous.Change), map[review.Revision]map[string]bool{})

			require.NoError(t, err)
			assert.Equal(t, tc.want, untouched)
		})
	}
}

// A missing revision is skipped. Any other read error fails the review.
func TestUntouched_AHeadThatIsGoneHoldsNoFindingOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		resolve, hunks error
		err            string
	}{
		"not in this checkout": {resolve: repository.ErrUnknownRef},
		"the head unreadable":  {resolve: errors.New("git failed"), err: "convener: the head an earlier finding was found at: git failed"},
		"the diff unreadable":  {hunks: errors.New("git failed"), err: "convener: what changed since an earlier finding was found: git failed"},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().Resolve(mock.Anything, string(raisedHead)).Return(raisedHead, tc.resolve)
			reader.EXPECT().Hunks(mock.Anything, raisedHead, head).Return(nil, tc.hunks).Maybe()
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
			open := raised("e1", review.LensCorrectness)
			r := afterPlanCarrying(review.Plan{}, open)

			untouched, err := c.untouched(t.Context(), r, open, foundAt(open, review.LensCorrectness, r.request.Previous.Change), map[review.Revision]map[string]bool{})

			assert.Empty(t, untouched)
			if tc.err == "" {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tc.err)
			assert.EqualError(t, c.examine(t.Context(), r), tc.err)
		})
	}
}

const reportedP = "While answering a question, Panel reported a new problem: p. This review checked it, and "

func TestExamine_AReportedProblemIsAFindingOnlyOnceConfirmed(t *testing.T) {
	const cited = `"citations":[{"path":"app/orders.py","start_line":3,"end_line":3}]`
	problem := raised("a1", review.LensCorrectness)
	confirmed := problem
	confirmed.Anchor.StartLine, confirmed.RaisedAt = 3, head
	confirmed.Citations = []review.CodeRef{{Path: "app/orders.py", StartLine: 3, EndLine: 3}}
	for name, tc := range map[string]struct {
		answers   []string
		findings  []review.Finding
		retracted []review.Retracted
		told      string
		moved     bool
		change    func(*reviewing)
		short     bool
	}{
		"confirmed": {answers: []string{`{"id":"a1","result":"holds",` + cited + `}`}, findings: []review.Finding{confirmed}, told: reportedP + "it holds. It is now a finding."},
		"rejected": {answers: []string{`{"id":"a1","result":"withdrawn","reason":"The caller rounds.",` + cited + `}`},
			retracted: []review.Retracted{{Finding: problem, Reason: "The caller rounds."}},
			told:      reportedP + "it does not hold: The caller rounds. Nothing else changed, so the last review stands."},
		"rejected on a change that moved": {moved: true, answers: []string{`{"id":"a1","result":"withdrawn","reason":"The caller rounds.",` + cited + `}`},
			retracted: []review.Retracted{{Finding: problem, Reason: "The caller rounds."}},
			told:      reportedP + "it does not hold: The caller rounds."},
		"rejected where the description was edited": {change: func(r *reviewing) { r.request.Change.Description = "edited" },
			answers:   []string{`{"id":"a1","result":"withdrawn","reason":"The caller rounds.",` + cited + `}`},
			retracted: []review.Retracted{{Finding: problem, Reason: "The caller rounds."}},
			told:      reportedP + "it does not hold: The caller rounds."},
		"rejected where a risk was settled": {change: func(r *reviewing) { r.closedRisks = append(r.closedRisks, review.ClosedRisk{}) },
			answers:   []string{`{"id":"a1","result":"withdrawn","reason":"The caller rounds.",` + cited + `}`},
			retracted: []review.Retracted{{Finding: problem, Reason: "The caller rounds."}},
			told:      reportedP + "it does not hold: The caller rounds."},
		"finished without an answer": {answers: []string{}, short: true, told: reportedP + "the check did not finish. The next review tries again."},
		"never answered":             {short: true, told: reportedP + "the check did not finish. The next review tries again."},
	} {
		t.Run(name, func(t *testing.T) {
			runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: tc.answers})
			c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
			r := afterPlanCarrying(partitionPlan())
			r.reported = []review.Finding{problem}
			if !tc.moved {
				r.scoping.since = head
			}
			if tc.change != nil {
				tc.change(r)
			}

			err := c.examine(t.Context(), r)

			require.NoError(t, err)
			assert.Equal(t, tc.findings, r.findings)
			assert.Equal(t, tc.retracted, r.retracted)
			assert.True(t, strings.HasSuffix(r.told, tc.told), r.told)
			assert.Equal(t, tc.short, len(r.shortfalls) == 1, "%v", r.shortfalls)
		})
	}
}

func TestToCheck_AReportedProblemIsCheckedOnce(t *testing.T) {
	problem := raised("a1", review.LensCorrectness)
	rejected := review.Retracted{Finding: problem, Reason: "The caller rounds."}
	on := []review.Lens{review.LensCorrectness}
	for name, tc := range map[string]struct {
		lenses    []review.Lens
		taken     []review.FindingID
		retracted []review.Retracted
		left      []review.Finding
		kept      []review.Retracted
	}{
		"not checked yet":     {lenses: on, left: []review.Finding{problem}},
		"confirmed before":    {lenses: on, taken: []review.FindingID{"a1"}},
		"rejected before":     {lenses: on, retracted: []review.Retracted{rejected}, kept: []review.Retracted{rejected}},
		"its lens turned off": {lenses: []review.Lens{review.LensTests}},
	} {
		t.Run(name, func(t *testing.T) {
			left, kept := toCheck([]review.Finding{problem}, tc.lenses, tc.taken, tc.retracted)

			assert.Equal(t, tc.left, left)
			assert.Equal(t, tc.kept, kept)
		})
	}
}

func TestExamine_TheLastReviewIsNotSaidToStandOnceAnotherFindingCloses(t *testing.T) {
	const wrong = `","result":"withdrawn","reason":"The caller rounds.","citations":[{"path":"app/orders.py","start_line":3,"end_line":3}]}`
	runner, _ := answering(t, map[review.Lens][]string{review.LensCorrectness: {`{"id":"a1` + wrong, `{"id":"e1` + wrong}})
	c := newConvener(t, runner, movedReader(t, editOrders), 1_000_000)
	earlier := raised("e1", review.LensCorrectness)
	r := afterPlanCarrying(partitionPlan(), earlier)
	r.request.Previous.Findings = []review.Finding{earlier}
	r.scoping.since, r.reported = head, []review.Finding{raised("a1", review.LensCorrectness)}
	r.comments = []review.Reply{{By: "jo", Body: "The caller rounds."}}

	require.NoError(t, c.examine(t.Context(), r))

	require.NotNil(t, r.carried[0].Closure)
	assert.True(t, strings.HasSuffix(r.told, reportedP+"it does not hold: The caller rounds."), r.told)
}
