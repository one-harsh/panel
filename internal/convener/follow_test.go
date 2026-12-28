package convener

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

func onLines(path string, start, end int) review.Anchor {
	return review.Anchor{Kind: review.AnchorLines, Path: path, StartLine: start, EndLine: end}
}

func tracedTo(path string, from, to int, lines ...int) []repository.BlamedLine {
	var traced []repository.BlamedLine
	for i, line := range lines {
		traced = append(traced, repository.BlamedLine{Number: line, OriginalPath: path, OriginalLine: from + i, Commit: repository.Commit{Revision: earlierHead}})
	}
	return traced[:to-from+1]
}

// Git alone places an open finding: the diff shifts its lines, and git's move
// detection follows them when they were removed from their place.
func TestFollow_GitPlacesAnOpenFindingAtTheHead(t *testing.T) {
	removed := review.Hunk{Path: "app/orders.py", OldStart: 3, OldLines: 2}
	earlierPlace := onLines("app/orders.py", 3, 4)
	for name, tc := range map[string]struct {
		moved     []review.Hunk
		traced    map[string][]repository.BlamedLine
		want      review.Anchor
		placed    review.Revision
		movedFrom *review.Anchor
	}{
		"lines added above": {
			moved: []review.Hunk{{Path: "app/orders.py", NewStart: 1, NewLines: 2}},
			want:  onLines("app/orders.py", 5, 6), placed: head,
		},
		"a renamed file": {
			moved: []review.Hunk{{Path: "app/billing.py", OldPath: "app/orders.py"}},
			want:  onLines("app/billing.py", 3, 4), placed: head, movedFrom: &earlierPlace,
		},
		"a block moved within its file": {
			moved:  []review.Hunk{removed, {Path: "app/orders.py", OldStart: 9, NewStart: 8, NewLines: 2}},
			traced: map[string][]repository.BlamedLine{"app/orders.py": tracedTo("app/orders.py", 3, 4, 8, 9)},
			want:   onLines("app/orders.py", 8, 9), placed: head,
		},
		"a block moved to another file": {
			moved: []review.Hunk{removed, {Path: "app/tax.py", OldStart: 1, NewStart: 2, NewLines: 2}},
			traced: map[string][]repository.BlamedLine{
				"app/orders.py": tracedTo("app/orders.py", 1, 1, 1),
				"app/tax.py":    tracedTo("app/orders.py", 3, 4, 2, 3),
			},
			want: onLines("app/tax.py", 2, 3), placed: head, movedFrom: &earlierPlace,
		},
		"its lines rewritten": {
			moved:  []review.Hunk{{Path: "app/orders.py", OldStart: 3, OldLines: 2, NewStart: 3, NewLines: 2}},
			traced: map[string][]repository.BlamedLine{"app/orders.py": tracedTo("app/orders.py", 1, 2, 1, 2)},
			want:   onLines("app/orders.py", 3, 4),
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
			reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return(tc.moved, nil).Once()
			reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(true, nil).Maybe()
			for _, hunk := range tc.moved {
				reader.EXPECT().Trace(mock.Anything, earlierHead, head, hunk.Path).Return(tc.traced[hunk.Path], nil).Maybe()
			}
			open := earlierOpen
			open.Anchor, open.RaisedAt = onLines("app/orders.py", 3, 4), earlierHead
			open.MergedFrom = []review.Origin{{ID: open.ID, Lens: open.Lens, Anchor: open.Anchor, RaisedAt: earlierHead}}
			carried := []review.Finding{open, earlierFixed}

			err := newConvener(t, NewMockRunner(t), reader, 0).follow(t.Context(), carried, earlierHead, head)

			require.NoError(t, err)
			assert.Equal(t, tc.want, carried[0].Anchor)
			assert.Equal(t, tc.placed, carried[0].PlacedAt, "one git cannot follow keeps the head it was placed at")
			assert.Equal(t, tc.movedFrom, carried[0].MovedFrom, "only a move to another file is told")
			assert.Equal(t, tc.want, carried[0].MergedFrom[0].Anchor, "each member is followed too")
			assert.Equal(t, tc.placed, carried[0].MergedFrom[0].PlacedAt)
			assert.Equal(t, earlierFixed, carried[1], "a closed finding stays where it closed")
			assert.Equal(t, onLines("app/orders.py", 3, 4), open.MergedFrom[0].Anchor, "the earlier review's own artifact is left as it was")
		})
	}
}

func TestFollow_AfterAForcePushAMovedBlockKeepsItsPlace(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return([]review.Hunk{{Path: "app/orders.py", OldStart: 3, OldLines: 2}}, nil).Once()
	reader.EXPECT().IsAncestor(mock.Anything, earlierHead, head).Return(false, nil).Once()
	open := earlierOpen
	open.Anchor, open.RaisedAt = onLines("app/orders.py", 3, 4), earlierHead
	carried := []review.Finding{open}

	err := newConvener(t, NewMockRunner(t), reader, 0).follow(t.Context(), carried, earlierHead, head)

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{open}, carried, "no blame runs across histories that split")
}

func TestFollow_AFindingWhoseHeadIsNotInTheCheckoutKeepsItsPlace(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, string(closedAt)).Return("", repository.ErrUnknownRef).Once()
	open := earlierOpen
	open.Anchor, open.PlacedAt = onLines("app/orders.py", 3, 4), closedAt
	carried := []review.Finding{open}

	err := newConvener(t, NewMockRunner(t), reader, 0).follow(t.Context(), carried, earlierHead, head)

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{open}, carried)
}

func TestFollow_AFindingOnAFileThatIsGoneKeepsItsPlace(t *testing.T) {
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, string(earlierHead)).Return(earlierHead, nil).Once()
	reader.EXPECT().Hunks(mock.Anything, earlierHead, head).Return([]review.Hunk{{Path: "app/orders.py", OldStart: 1, OldLines: 4}}, nil).Once()
	reader.EXPECT().File(mock.Anything, head, "app/orders.py").Return(nil, repository.ErrNotFound).Once()
	open := earlierOpen
	open.Anchor = review.Anchor{Kind: review.AnchorFile, Path: "app/orders.py"}
	carried := []review.Finding{open}

	err := newConvener(t, NewMockRunner(t), reader, 0).follow(t.Context(), carried, earlierHead, head)

	require.NoError(t, err)
	assert.Equal(t, []review.Finding{open}, carried)
}
