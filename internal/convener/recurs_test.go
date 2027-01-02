package convener

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

func onOrders(line int) review.Hunk {
	return review.Hunk{Path: "app/orders.py", OldStart: line, OldLines: 1, NewStart: line, NewLines: 1}
}

// A finding raised on lines 1 to 3, which ten lines added above moved to 11 to
// 13 before it was withdrawn, and a new one raised there.
func withdrawnThenRaisedAgain() (closed, again review.Finding, r *reviewing) {
	closed = raised("0a1b2c3-p1-correctness-1", review.LensCorrectness)
	closed.Closure = &review.Closure{Cause: review.ClosureWithdrawn, By: closedByPanel, At: recheckedHead}
	closed.Rechecks = []review.Recheck{{Lens: closed.Lens, Result: review.RecheckWithdrawn, Reason: "Callers round.", At: recheckedHead,
		Citations: []review.CodeRef{{Path: "app/report.py", StartLine: 4, EndLine: 6}}}}
	again = blocking
	again.Anchor = review.Anchor{Kind: review.AnchorLines, Path: "app/orders.py", StartLine: 12, EndLine: 13}
	again.Citations = []review.CodeRef{{Path: "app/orders.py", StartLine: 11, EndLine: 13}}
	again.RecursOf, again.RaisedAt = closed.ID, head
	r = afterPlanCarrying(partitionPlan(), closed)
	r.request.Previous.Change.Standing.MergeBase = base
	r.request.Previous.Findings = []review.Finding{closed}
	return closed, again, r
}

func movedSince(t *testing.T, gone review.Revision, moved ...review.Hunk) *repository.MockReader {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, ref string) (review.Revision, error) {
		if ref == string(gone) {
			return "", repository.ErrUnknownRef
		}
		return review.Revision(ref), nil
	}).Maybe()
	reader.EXPECT().Hunks(mock.Anything, raisedHead, recheckedHead).Return([]review.Hunk{{Path: "app/orders.py", NewStart: 1, NewLines: 10}}, nil).Maybe()
	reader.EXPECT().Hunks(mock.Anything, recheckedHead, head).Return(moved, nil).Maybe()
	return reader
}

func TestWhyStands_OnlyWhereSomethingEitherRestsOnMayHaveChangedSinceTheClosure(t *testing.T) {
	atMergeBase := []review.CodeRef{{Path: "app/orders.py", StartLine: 1, EndLine: 2, At: review.SideMergeBase}}
	resolvedSince := func(closed *review.Finding, r *reviewing) {
		r.request.Previous.Findings[0].Closure = nil
		closed.Closure = &review.Closure{Cause: review.ClosureResolvedByPerson, At: head}
	}
	for name, tc := range map[string]struct {
		moved []review.Hunk
		gone  review.Revision
		given func(closed, again *review.Finding, r *reviewing)
		want  string
	}{
		"other lines changed":          {moved: []review.Hunk{onOrders(2), onOrders(40)}},
		"code was added right below":   {moved: []review.Hunk{{Path: "app/orders.py", OldStart: 13, NewStart: 14, NewLines: 6}}},
		"code was added right above":   {moved: []review.Hunk{{Path: "app/report.py", OldStart: 3, NewStart: 4, NewLines: 6}}},
		"code was added inside":        {moved: []review.Hunk{{Path: "app/report.py", OldStart: 4, NewStart: 5, NewLines: 6}}, want: "the code the withdrawal rests on changed since"},
		"the new one's lines changed":  {moved: []review.Hunk{onOrders(12)}, want: "the code it rests on changed since"},
		"the withdrawal's code moved":  {moved: []review.Hunk{{Path: "app/report.py", OldStart: 5, OldLines: 1, NewStart: 5}}, want: "the code the withdrawal rests on changed since"},
		"the closure's head is gone":   {gone: recheckedHead, want: "the head the earlier finding closed at is not known in this checkout"},
		"the head it was raised at is": {moved: []review.Hunk{onOrders(40)}, gone: raisedHead, want: "the head the earlier finding was raised at is not known in this checkout"},
		"the earlier one's lines changed": {moved: []review.Hunk{onOrders(12)}, want: "the code the earlier finding rests on changed since",
			given: func(_, again *review.Finding, _ *reviewing) {
				again.Anchor.Path, again.Citations = "app/invoice.py", nil
			}},
		"it blocks and the earlier one did not": {want: "it is blocking, and the earlier finding was advisory",
			given: func(closed, _ *review.Finding, _ *reviewing) { closed.Severity = review.SeverityAdvisory }},
		"no head is recorded": {want: "the head the earlier finding closed at is not known in this checkout",
			given: func(closed, _ *review.Finding, _ *reviewing) { closed.Closure.At = "" }},
		"it was fixed": {want: "the earlier finding was fixed",
			given: func(closed, _ *review.Finding, _ *reviewing) { closed.Closure.Cause = review.ClosureFixed }},
		"one rests on a quote alone": {want: "one of the two rests on no lines to compare",
			given: func(_, again *review.Finding, _ *reviewing) {
				again.Anchor, again.Citations = review.Anchor{Kind: review.AnchorChange}, nil
			}},
		"a merge base that stayed is cited": {given: func(_, again *review.Finding, _ *reviewing) { again.Citations = atMergeBase }},
		"a merge base that moved is cited": {want: "the code it rests on changed since", given: func(_, again *review.Finding, r *reviewing) {
			again.Citations, r.request.Previous.Change.Standing.MergeBase = atMergeBase, "older"
		}},
		"a push may be newer than a person's resolution": {moved: []review.Hunk{onOrders(12)}, want: "the code it rests on changed since",
			given: func(closed, _ *review.Finding, r *reviewing) { resolvedSince(closed, r) }},
		"this review withdrew it": {moved: []review.Hunk{onOrders(12)}, given: func(closed, _ *review.Finding, r *reviewing) {
			resolvedSince(closed, r)
			closed.Closure.Cause = review.ClosureWithdrawn
		}},
	} {
		t.Run(name, func(t *testing.T) {
			closed, again, r := withdrawnThenRaisedAgain()
			if tc.given != nil {
				tc.given(&closed, &again, r)
			}
			c := newConvener(t, NewMockRunner(t), movedSince(t, tc.gone, tc.moved...), 1_000_000)

			why, err := c.whyStands(t.Context(), r, closed, again)

			require.NoError(t, err)
			assert.Equal(t, tc.want, why)
		})
	}
}

func TestJoinClosed_ANewFindingJoinsTheClosedOneWhichStaysClosed(t *testing.T) {
	closed, again, r := withdrawnThenRaisedAgain()
	open := earlierOpen
	open.RecursOf = closed.ID
	r.carried = append(r.carried, open)
	c := newConvener(t, NewMockRunner(t), movedSince(t, "", onOrders(40)), 1_000_000)

	standing, ids, err := c.joinClosed(t.Context(), r, []review.Finding{open, again, advisory})

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{open, advisory}, standing, "an earlier finding still open stays as it was")
	assert.Equal(t, []review.FindingID{again.ID}, ids)
	joined := closed
	joined.Citations = slices.Concat(closed.Citations, again.Citations)
	joined.MergedFrom = slices.Concat(originsOf(closed), originsOf(again))
	joined.Closure = &review.Closure{Cause: review.ClosureWithdrawn, By: closedByPanel, At: recheckedHead, FoundAgain: head}
	assert.Equal(t, []review.Finding{joined, open}, r.carried)
	assert.Empty(t, closed.Closure.FoundAgain, "the previous review is left as it was")
}

func TestJoinClosed_AMergeRaisedAgainJoinsWithEveryMember(t *testing.T) {
	closed, again, r := withdrawnThenRaisedAgain()
	member := advisory
	member.ID, member.RaisedAt = "p1-security-2", head
	member.Citations = []review.CodeRef{{Path: "app/orders.py", StartLine: 20, EndLine: 21}}
	merged := again
	merged.Citations = slices.Concat(again.Citations, member.Citations)
	merged.MergedFrom = slices.Concat(originsOf(again), originsOf(member))
	c := newConvener(t, NewMockRunner(t), movedSince(t, "", onOrders(40)), 1_000_000)

	standing, ids, err := c.joinClosed(t.Context(), r, []review.Finding{merged})

	require.NoError(t, err)
	assert.Empty(t, standing, "no member of the merge stands")
	assert.Equal(t, []review.FindingID{again.ID, member.ID}, ids, "every member is left out of the summary")
	require.Len(t, r.carried, 1)
	assert.Equal(t, slices.Concat(closed.Citations, merged.Citations), r.carried[0].Citations)
	assert.Equal(t, slices.Concat(originsOf(closed), originsOf(again), originsOf(member)), r.carried[0].MergedFrom)
	assert.Equal(t, head, r.carried[0].Closure.FoundAgain)
}

func TestCompose_TheSummaryIsWrittenAgainOnlyWhereANewFindingStaysClosed(t *testing.T) {
	const noSummary = "This review has no written summary: the one written described issues that stay closed."
	finished := persona.Result{Finished: true, Usage: inference.Usage{InputTokens: 1_000, CachedTokens: 9_000}}
	for name, tc := range map[string]struct {
		moved        []review.Hunk
		first, again persona.Result
		runs         int
		want         string
	}{
		"it stays closed":                      {first: finished, again: finished, runs: 2, want: "The second summary."},
		"it stands":                            {moved: []review.Hunk{onOrders(12)}, first: finished, runs: 1, want: "The first summary."},
		"the second is not finished":           {first: finished, again: persona.Result{Shortfall: "its model refused to continue"}, runs: 2, want: noSummary},
		"the first left no tokens":             {first: persona.Result{Finished: true, Usage: inference.Usage{OutputTokens: 44_000}}, runs: 1, want: noSummary},
		"the first finished once time was out": {first: persona.Result{Finished: true, RanOut: true}, runs: 1, want: noSummary},
	} {
		t.Run(name, func(t *testing.T) {
			closed, again, r := withdrawnThenRaisedAgain()
			again.RecursOf = ""
			r.findings = []review.Finding{again}
			var given []persona.Assignment
			runner := NewMockRunner(t)
			runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
				func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
					given = append(given, a)
					result, submitted := tc.first, `{"raised_again":[{"finding":"`+string(again.ID)+`","closed":"`+string(closed.ID)+`"}],"summary":"The first summary."}`
					if len(given) == 2 {
						result, submitted = tc.again, `{"summary":"The second summary."}`
					}
					if !result.Finished {
						return result, nil
					}
					_, err := box.Run(ctx, "submit_review", []byte(submitted))
					return result, err
				}).Times(tc.runs)
			c := newConvener(t, runner, movedSince(t, "", tc.moved...), 1_000_000)

			require.NoError(t, c.compose(t.Context(), r))

			assert.Equal(t, tc.want, r.summary)
			assert.Empty(t, r.shortfalls)
			if tc.moved != nil {
				assert.Len(t, r.findings, 2)
				return
			}
			require.Len(t, r.findings, 1)
			assert.Equal(t, originsOf(again), r.findings[0].MergedFrom[1:])
			assert.Equal(t, head, r.findings[0].Closure.FoundAgain)
			if tc.runs == 2 {
				assert.Equal(t, given[0].Opening, given[1].Opening)
				assert.Contains(t, given[1].Task, string(again.ID))
				assert.Equal(t, 43_000, given[1].Budget.Tokens, "what the first left of its 44,000")
			}
		})
	}
}

func TestPlacesOf_TriesWhereAFindingWasPlacedBesideWhereItWasRaised(t *testing.T) {
	const raisedAt, placedAt, memberPlacedAt = review.Revision("1111111111111111111111111111111111111111"),
		review.Revision("2222222222222222222222222222222222222222"), review.Revision("3333333333333333333333333333333333333333")
	alone := review.Finding{ID: "e1", RaisedAt: raisedAt, PlacedAt: placedAt}
	merged := review.Finding{ID: "e1", PlacedAt: placedAt, MergedFrom: []review.Origin{
		{ID: "e1", RaisedAt: raisedAt}, {ID: "e2", RaisedAt: raisedAt, PlacedAt: memberPlacedAt},
	}}

	assert.Equal(t, []review.Revision{raisedAt, placedAt}, placesOf(alone))
	assert.Equal(t, []review.Revision{raisedAt}, placesOf(review.Finding{ID: "e1", RaisedAt: raisedAt, PlacedAt: raisedAt}), "a head is tried once")
	assert.Subset(t, placesOf(merged), []review.Revision{raisedAt, memberPlacedAt, placedAt}, "a merge is tried where each member was placed")
}

func TestAtHead_CodeAddedRightBelowALineRangeIsNoPartOfIt(t *testing.T) {
	cited := []review.CodeRef{{Path: "app/orders.py", StartLine: 1, EndLine: 2}}
	below := []review.Hunk{{Path: "app/orders.py", OldStart: 2, NewStart: 3, NewLines: 6}}

	assert.Equal(t, cited, atHead(cited, below))
	assert.Equal(t, cited, following(cited, "", below))
}
