package convener

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
)

const olderBase review.Revision = "5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e5e"

// Two of the files its record covers have changed since, and only one of them is
// still in the change.
func laterReview(mergeBase review.Revision) *reviewing {
	before := movedOn()
	before.MergeBase = mergeBase
	previous := previousOf(before)
	previous.Fingerprints = &review.Fingerprints{Reviewed: []review.Revision{earlierHead},
		Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o"}, "proto/x.proto": {Value: "x"}, "app/dropped.py": {Value: "d"}}}
	return &reviewing{request: Request{Change: change, Previous: previous}, hunks: []review.Hunk{editOrders, editOrders, addY},
		fingerprints: map[string]string{"app/orders.py": "changed", "proto/x.proto": "x", "app/dropped.py": "changed"}}
}

func TestSinceEarlier_ListsWhatChangedInTheChangeAndFromTheTarget(t *testing.T) {
	fromTarget := []review.Hunk{{Path: "app/tax.py", NewStart: 1, NewLines: 1}, {Path: "app/tax.py", NewStart: 9, NewLines: 1}}
	for name, tc := range map[string]struct {
		mergeBase review.Revision
		gone      bool
		want      opening.Since
	}{
		"a push":                          {mergeBase: base, want: opening.Since{InChange: []string{"app/orders.py"}}},
		"a rebase":                        {mergeBase: olderBase, want: opening.Since{InChange: []string{"app/orders.py"}, FromTarget: []string{"app/tax.py"}}},
		"a rebase, the earlier base gone": {mergeBase: olderBase, gone: true, want: opening.Since{InChange: []string{"app/orders.py"}, TargetUnknown: true}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			switch {
			case tc.gone:
				reader.EXPECT().Resolve(mock.Anything, string(olderBase)).Return("", repository.ErrUnknownRef).Once()
			case tc.mergeBase == olderBase:
				reader.EXPECT().Resolve(mock.Anything, string(olderBase)).Return(olderBase, nil).Once()
				reader.EXPECT().Hunks(mock.Anything, olderBase, base).Return(fromTarget, nil).Once()
			}

			since, err := newConvener(t, NewMockRunner(t), reader, 1_000_000).sinceEarlier(t.Context(), laterReview(tc.mergeBase))

			require.NoError(t, err)
			assert.Equal(t, &tc.want, since)
		})
	}
}

func TestSinceEarlier_IsLeftOutWithNoCompleteReviewToCompareWith(t *testing.T) {
	for name, forget := range map[string]func(*reviewing){
		"a first review": func(r *reviewing) { r.request.Previous = nil },
		"an incomplete earlier review": func(r *reviewing) {
			r.request.Previous.Verdict = review.Verdict{Outcome: review.OutcomeIncomplete, Holds: []review.Outcome{review.OutcomeIncomplete}}
		},
		"no fingerprints recorded": func(r *reviewing) { r.request.Previous.Fingerprints = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := laterReview(olderBase)
			forget(r)

			since, err := newConvener(t, NewMockRunner(t), repository.NewMockReader(t), 1_000_000).sinceEarlier(t.Context(), r)

			require.NoError(t, err)
			assert.Nil(t, since)
		})
	}
}

// What Panel cannot read is never taken as absent.
func TestSinceEarlier_AMergeBaseThatCannotBeReadFailsTheReview(t *testing.T) {
	gone := errors.New("git is gone")
	reader := repository.NewMockReader(t)
	reader.EXPECT().Resolve(mock.Anything, string(olderBase)).Return("", gone).Once()

	_, err := newConvener(t, NewMockRunner(t), reader, 1_000_000).sinceEarlier(t.Context(), laterReview(olderBase))

	assert.ErrorIs(t, err, gone)
}
