package convener

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools/declare"
)

// Raised at the first of two reviews. Its lens did not confirm it at the
// second, and neither head is in the checkout.
func TestUntouched_AHeadThatIsGoneIsComparedByTheRecordedFingerprints(t *testing.T) {
	files := func(orders, notes review.Fingerprint) *review.Fingerprints {
		return &review.Fingerprints{Reviewed: []review.Revision{raisedHead, recheckedHead},
			Files: map[string]review.Fingerprint{"app/orders.py": orders, "docs/notes.md": notes}}
	}
	same := files(review.Fingerprint{Value: "o"}, review.Fingerprint{Value: "n"})
	untouched := func(changed ...string) []declare.Untouched {
		paths := map[string]bool{}
		for _, path := range changed {
			paths[path] = true
		}
		return []declare.Untouched{{Since: raisedHead, Changed: paths}}
	}
	for name, tc := range map[string]struct {
		recorded    *review.Fingerprints
		now         map[string]string
		hunks       []review.Hunk
		wholeChange bool
		want        []declare.Untouched
	}{
		"nothing changed":               {recorded: same, now: map[string]string{"app/orders.py": "o", "docs/notes.md": "n"}, want: untouched()},
		"its file changed now":          {recorded: same, now: map[string]string{"app/orders.py": "p", "docs/notes.md": "n"}},
		"its file is gone":              {recorded: same, now: map[string]string{"docs/notes.md": "n"}},
		"only another file changed now": {recorded: same, now: map[string]string{"app/orders.py": "o", "docs/notes.md": "m"}, want: untouched("docs/notes.md")},
		"its file changed at the second review": {recorded: files(review.Fingerprint{Value: "o", Since: 1}, review.Fingerprint{Value: "n"}),
			now: map[string]string{"app/orders.py": "o", "docs/notes.md": "n"}},
		"only another file changed at the second review": {recorded: files(review.Fingerprint{Value: "o"}, review.Fingerprint{Value: "n", Since: 1}),
			now: map[string]string{"app/orders.py": "o", "docs/notes.md": "n"}, want: untouched("docs/notes.md")},
		"the change reaches a file it did not before": {recorded: same, now: map[string]string{"app/orders.py": "o", "docs/notes.md": "n", "tests/test_orders.py": "t"},
			hunks: []review.Hunk{editOrders, newTest}, want: untouched("tests/test_orders.py")},
		"it is about the whole change, which moved": {recorded: same, now: map[string]string{"app/orders.py": "o", "docs/notes.md": "m"}, wholeChange: true},
		"its head is not recorded": {recorded: &review.Fingerprints{Reviewed: []review.Revision{recheckedHead}, Files: same.Files},
			now: map[string]string{"app/orders.py": "o", "docs/notes.md": "n"}},
		"no fingerprints recorded": {now: map[string]string{"app/orders.py": "o"}},
	} {
		t.Run(name, func(t *testing.T) {
			reader := repository.NewMockReader(t)
			reader.EXPECT().Resolve(mock.Anything, string(raisedHead)).Return("", repository.ErrUnknownRef)
			c := newConvener(t, NewMockRunner(t), reader, 1_000_000)
			open := raised("e1", review.LensCorrectness)
			if tc.wholeChange {
				open.Anchor, open.Citations = review.Anchor{Kind: review.AnchorChange}, nil
			}
			r := afterPlanCarrying(review.Plan{}, open)
			r.request.Previous.Fingerprints = tc.recorded
			r.fingerprints, r.hunks = tc.now, tc.hunks

			got, err := c.untouched(t.Context(), r, open, foundAt(open, review.LensCorrectness, r.request.Previous.Change), map[review.Revision]map[string]bool{})

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRecordedFingerprints_AFirstReviewCoversTheChangedFilesAndThoseAnOpenFindingRestsOn(t *testing.T) {
	open := raised("e1", review.LensCorrectness, review.LensTests)
	open.MergedFrom[1].Anchor.Path = "app/prices.py"
	open.Citations = append(open.Citations, review.CodeRef{Path: "docs/notes.md", StartLine: 1, EndLine: 1})
	closed := raised("e2", review.LensCorrectness)
	closed.Citations = []review.CodeRef{{Path: "app/settled.py", StartLine: 1, EndLine: 1}}
	closed.Closure = &review.Closure{Cause: review.ClosureFixed}
	r := &reviewing{
		request:  Request{Change: change},
		hunks:    []review.Hunk{{Path: "app/totals.py", OldPath: "app/sums.py"}, addY},
		findings: []review.Finding{open, closed},
		fingerprints: map[string]string{"app/totals.py": "t", "proto/x.proto": "x", "app/orders.py": "o", "app/prices.py": "p", "docs/notes.md": "n",
			"app/settled.py": "s", "README.md": "r"},
	}

	assert.Equal(t, &review.Fingerprints{Reviewed: []review.Revision{head}, Files: map[string]review.Fingerprint{
		"app/totals.py": {Value: "t"}, "app/sums.py": {}, "proto/x.proto": {Value: "x"},
		"app/orders.py": {Value: "o"}, "app/prices.py": {Value: "p"}, "docs/notes.md": {Value: "n"},
	}}, r.recordedFingerprints())
}

func TestRecordedFingerprints_ALaterReviewKeepsTheHeadsOpenFindingsWereFoundAt(t *testing.T) {
	const between review.Revision = "3333333333333333333333333333333333333333"
	earlier := &review.Fingerprints{
		Reviewed: []review.Revision{raisedHead, between, recheckedHead},
		Files: map[string]review.Fingerprint{
			"app/orders.py":   {Value: "o"},
			"proto/x.proto":   {Value: "x", Since: 1},
			"docs/notes.md":   {Value: "n", Since: 2},
			"app/reverted.py": {Value: "v"},
		},
	}
	now := map[string]string{"app/orders.py": "o", "proto/x.proto": "x", "docs/notes.md": "m", "app/reverted.py": "v", "tests/test_orders.py": "t", "app/prices.py": "p"}
	at := func(id string, at review.Revision) review.Finding {
		finding := raised(id, review.LensCorrectness)
		finding.RaisedAt = at
		return finding
	}
	newlyCiting := at("n1", head)
	newlyCiting.Citations = []review.CodeRef{{Path: "app/prices.py", StartLine: 1, EndLine: 1}}
	for name, tc := range map[string]struct {
		now      review.Revision
		findings []review.Finding
		want     *review.Fingerprints
	}{
		"found at the first review": {head, []review.Finding{at("e1", raisedHead)}, &review.Fingerprints{
			Reviewed: []review.Revision{raisedHead, head},
			Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o"}, "proto/x.proto": {Value: "x", Since: 1}, "docs/notes.md": {Value: "m", Since: 1},
				"app/reverted.py": {Value: "v"}, "tests/test_orders.py": {Value: "t", Since: 1}},
		}},
		"found at the first and the last": {head, []review.Finding{at("e1", raisedHead), at("e2", recheckedHead)}, &review.Fingerprints{
			Reviewed: []review.Revision{raisedHead, recheckedHead, head},
			Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o"}, "proto/x.proto": {Value: "x", Since: 1}, "docs/notes.md": {Value: "m", Since: 2},
				"app/reverted.py": {Value: "v"}, "tests/test_orders.py": {Value: "t", Since: 2}},
		}},
		"a new one rests on a file outside the change": {head, []review.Finding{at("e1", raisedHead), newlyCiting}, &review.Fingerprints{
			Reviewed: []review.Revision{raisedHead, head},
			Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o"}, "proto/x.proto": {Value: "x", Since: 1}, "docs/notes.md": {Value: "m", Since: 1},
				"app/reverted.py": {Value: "v"}, "tests/test_orders.py": {Value: "t", Since: 1}, "app/prices.py": {Value: "p"}},
		}},
		"none still open": {head, nil, &review.Fingerprints{
			Reviewed: []review.Revision{head},
			Files:    map[string]review.Fingerprint{"app/orders.py": {Value: "o"}, "proto/x.proto": {Value: "x"}, "tests/test_orders.py": {Value: "t"}},
		}},
		"the change is back at a head reviewed before": {raisedHead, []review.Finding{at("e1", raisedHead), at("e2", recheckedHead)}, &review.Fingerprints{
			Reviewed: []review.Revision{recheckedHead, raisedHead},
			Files: map[string]review.Fingerprint{"app/orders.py": {Value: "o"}, "proto/x.proto": {Value: "x"}, "docs/notes.md": {Value: "m", Since: 1},
				"app/reverted.py": {Value: "v"}, "tests/test_orders.py": {Value: "t", Since: 1}},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := &reviewing{
				request: Request{Change: review.Change{Standing: review.Standing{Head: tc.now}}, Previous: &review.Artifact{Fingerprints: earlier}},
				hunks:   []review.Hunk{editOrders, addY, newTest}, findings: tc.findings, fingerprints: now,
			}

			assert.Equal(t, tc.want, r.recordedFingerprints())
		})
	}
}
