package convener

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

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

	standing, err := c.joinClosed(t.Context(), r, []review.Finding{open, again, advisory})

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{open, advisory}, standing, "an earlier finding still open stays as it was")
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

	standing, err := c.joinClosed(t.Context(), r, []review.Finding{merged})

	require.NoError(t, err)
	assert.Empty(t, standing, "no member of the merge stands")
	require.Len(t, r.carried, 1)
	assert.Equal(t, slices.Concat(closed.Citations, merged.Citations), r.carried[0].Citations)
	assert.Equal(t, slices.Concat(originsOf(closed), originsOf(again), originsOf(member)), r.carried[0].MergedFrom)
	assert.Equal(t, head, r.carried[0].Closure.FoundAgain)
}
