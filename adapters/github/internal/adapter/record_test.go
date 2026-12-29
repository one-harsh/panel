package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func recorded(record string) surfacev1.PublishParams {
	params := publishing("Fine.")
	params.Record = &record
	return params
}

func published(t *testing.T) (*Adapter, *MockHost) {
	t.Helper()
	a, host := initialized(t, github.Access{Record: true})
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Maybe()
	return a, host
}

func posting(host *MockHost) *mock.Call {
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
	return host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything, mock.Anything).Return(7, nil).Once()
}

func TestPublish_TheRecordIsKeptUnreadInACheckRunOnceTheReviewIsOut(t *testing.T) {
	a, host := published(t)
	review := posting(host)
	var run github.CheckRun
	host.EXPECT().CreateCheckRun(ctx, mock.Anything).RunAndReturn(func(_ context.Context, r github.CheckRun) error {
		run = r
		return nil
	}).Once().NotBefore(review)

	_, err := a.Publish(ctx, recorded("1.H4sI+/8="))

	require.NoError(t, err)
	assert.Regexp(t, `^pull/42/[0-9a-f]{64}$`, run.Reference)
	run.Reference = ""
	assert.Equal(t, github.CheckRun{Head: head, Name: "Panel", Conclusion: "neutral", Title: "Approvable",
		Summary: "Panel's review is [on the pull request](https://github.com/acme/shop/pull/42#pullrequestreview-7). This check keeps Panel's own record of it, and is no judgement on merging.\n\n<!-- panel:record:1/1:1.H4sI+/8= -->"}, run)
}

func TestPublish_TheCheckPassesOrFailsOnlyAsPanelIsAskedTo(t *testing.T) {
	for check, want := range map[surfacev1.ActionsCheck]struct{ conclusion, says string }{
		surfacev1.ActionsCheckFailure: {"failure", "and fails because the change is blocked."},
		surfacev1.ActionsCheckSuccess: {"success", "and passes because the change is approvable."},
		surfacev1.ActionsCheckNone:    {"neutral", "and is no judgement on merging."},
	} {
		t.Run(string(check), func(t *testing.T) {
			a, host := published(t)
			posting(host)
			host.EXPECT().CreateCheckRun(ctx, mock.MatchedBy(func(run github.CheckRun) bool {
				return run.Conclusion == want.conclusion && strings.Contains(run.Summary, want.says)
			})).Return(nil).Once()
			params := recorded("1.H4sI+/8=")
			params.Actions.Check = check

			_, err := a.Publish(ctx, params)

			require.NoError(t, err)
		})
	}
}

func TestRecordReference_TellsApartPullRequestsAndReviewsOnOneHead(t *testing.T) {
	assert.Equal(t, recordReference(42, "k1"), recordReference(42, "k1"))
	assert.NotEqual(t, recordReference(42, "k1"), recordReference(42, "k2"))
	assert.NotEqual(t, recordReference(42, "k1"), recordReference(43, "k1"))
}

func TestPublish_ARetryKeepsAMissingRecordAndNeverASecond(t *testing.T) {
	for name, runs := range map[string][]github.CheckRun{
		"missing":      {{Reference: recordReference(42, "another review")}, {Reference: recordReference(43, "k1")}},
		"kept already": {{Reference: recordReference(42, "k1")}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := published(t)
			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
			host.EXPECT().OwnCheckRuns(ctx, head).Return(runs, nil).Once()
			if name == "missing" {
				host.EXPECT().CreateCheckRun(ctx, mock.MatchedBy(func(run github.CheckRun) bool {
					return strings.Contains(run.Summary, "#pullrequestreview-7)") && strings.Contains(run.Summary, "<!-- panel:record:1/1:1.aa -->")
				})).Return(nil).Once()
			}

			_, err := a.Publish(ctx, recorded("1.aa"))

			assert.NoError(t, err)
		})
	}
}

func TestSpread_FillsTheSummaryThenTheTextAndNeverCutsARecord(t *testing.T) {
	const visible = "Panel's review."
	marks := len("<!-- panel:record:1/2: -->")
	first := 65_535 - len(visible+"\n\n") - marks
	both := first + 65_535 - marks
	record := strings.Repeat("abcdefg", both/7+1)

	summary, text, fits := spread(visible, record[:first])
	assert.True(t, fits)
	assert.Equal(t, visible+"\n\n<!-- panel:record:1/1:"+record[:first]+" -->", summary)
	assert.Empty(t, text, "left out when the summary holds it all")

	for _, length := range []int{first + 1, both} {
		summary, text, fits = spread(visible, record[:length])
		assert.True(t, fits)
		assert.Len(t, summary, 65_535)
		assert.LessOrEqual(t, len(text), 65_535)
		assert.Equal(t, visible+"\n\n<!-- panel:record:1/2:"+record[:first]+" -->", summary)
		assert.Equal(t, "<!-- panel:record:2/2:"+record[first:length]+" -->", text)
	}

	_, _, fits = spread(visible, record[:both+1])
	assert.False(t, fits)
}

func TestPublish_ARecordTooLongForACheckRunIsNotKeptAndTheReviewStands(t *testing.T) {
	a, host := published(t)
	posting(host)
	var run github.CheckRun
	host.EXPECT().CreateCheckRun(ctx, mock.Anything).RunAndReturn(func(_ context.Context, r github.CheckRun) error {
		run = r
		return nil
	}).Once()

	params := recorded(strings.Repeat("a", 140_000))
	params.Actions.Check = surfacev1.ActionsCheckFailure

	_, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, "failure", run.Conclusion, "the check still follows the verdict")
	assert.Empty(t, run.Text)
	assert.NotContains(t, run.Summary, "panel:record")
	assert.Contains(t, run.Summary, "the next review covers the whole change")
}

// Even a refusal, which by itself would say that nothing was published.
func TestPublish_ARecordThatCannotBeKeptSaysTheReviewIsOut(t *testing.T) {
	for name, tc := range map[string]struct {
		failure   error
		retryable bool
	}{
		"GitHub down":   {&surfacev1.CouldNotRead{Message: "why", Retryable: true}, true},
		"not permitted": {&surfacev1.NotPermitted{Message: "why"}, false},
		"anything else": {errors.New("why"), false},
	} {
		t.Run(name, func(t *testing.T) {
			want := &surfacev1.CouldNotPublish{Message: "keeping Panel's record of the review: why", Published: true, Retryable: tc.retryable}
			a, host := published(t)
			posting(host)
			host.EXPECT().CreateCheckRun(ctx, mock.Anything).Return(tc.failure).Once()
			_, err := a.Publish(ctx, recorded("1.aa"))
			assert.Equal(t, want, err, "writing it")

			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
			host.EXPECT().OwnCheckRuns(ctx, head).Return(nil, tc.failure).Once()
			_, err = a.Publish(ctx, recorded("1.aa"))
			assert.Equal(t, want, err, "looking for it")
		})
	}
}

const lastHead = surfacev1.Revision("77aa0000000000000000000000000000000000aa")

// Returns the check run that keepRecord writes for the given review.
func checkRunOf(t *testing.T, review int64, key, record string) github.CheckRun {
	t.Helper()
	a, host := published(t)
	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: review, Body: markerOf(key)}}, nil).Once()
	host.EXPECT().OwnCheckRuns(ctx, head).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return(nil, nil).Maybe()
	var written github.CheckRun
	host.EXPECT().CreateCheckRun(ctx, mock.Anything).RunAndReturn(func(_ context.Context, run github.CheckRun) error {
		written = run
		return nil
	}).Once()
	params := recorded(record)
	params.Key = key
	_, err := a.Publish(ctx, params)
	require.NoError(t, err)
	return written
}

func TestReadRecord_IsTheLastReviewsWhicheverHeadItWasOf(t *testing.T) {
	long := strings.Repeat("abcdefg", 10_000)
	for name, record := range map[string]string{"in one part": "1.H4sI+/8=", "in two": long} {
		t.Run(name, func(t *testing.T) {
			a, host := published(t)
			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 6, Head: head, Body: markerOf("k0")}, {ID: 7, Head: lastHead, Body: markerOf("k1")}, {ID: 8, Head: head}}, nil).Once()
			host.EXPECT().OwnCheckRuns(ctx, lastHead).Return([]github.CheckRun{checkRunOf(t, 6, "k0", "1.older"), checkRunOf(t, 7, "k1", record)}, nil).Once()

			kept, err := a.ReadRecord(ctx)

			require.NoError(t, err)
			require.NotNil(t, kept.Record)
			assert.Equal(t, record, *kept.Record)
		})
	}
}

// lastHead is where a rebase that left the diff the same moved the approval.
func TestReadRecord_IsFoundWhereTheReviewWasMadeOnceGitHubMovesTheApproval(t *testing.T) {
	a, host := published(t)
	var body string
	posting(host).Run(func(sent mock.Arguments) { body = sent.String(4) })
	var kept github.CheckRun
	host.EXPECT().CreateCheckRun(ctx, mock.Anything).RunAndReturn(func(_ context.Context, run github.CheckRun) error {
		kept = run
		return nil
	}).Once()
	_, err := a.Publish(ctx, recorded("1.H4sI"))
	require.NoError(t, err)

	for name, stored := range map[string]string{"as sent": body, "with other line ends": strings.ReplaceAll(body, "\n", "\r\n")} {
		t.Run(name, func(t *testing.T) {
			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Head: lastHead, Body: stored, Approves: true}}, nil).Once()
			host.EXPECT().OwnCheckRuns(ctx, head).Return([]github.CheckRun{kept}, nil).Once()

			read, err := a.ReadRecord(ctx)

			require.NoError(t, err)
			require.NotNil(t, read.Record)
			assert.Equal(t, "1.H4sI", *read.Record)
		})
	}
}

func TestReviewedHead_IsReadOnlyFromTheEndOfTheReview(t *testing.T) {
	quoted := "It quotes " + reviewedMarker(head) + "\n" + markerOf("k0") + ".\n" + markerOf("k1")

	assert.Equal(t, lastHead, reviewedHead(github.Review{Head: lastHead, Body: quoted}))
}

func TestReadRecord_ReturnsNoneRatherThanAnyButTheLastReviewsWholeOne(t *testing.T) {
	last := []github.Review{{ID: 6, Head: head, Body: markerOf("k0")}, {ID: 7, Head: lastHead, Body: markerOf("k1")}}
	whole := checkRunOf(t, 7, "k1", "1.H4sI")
	split := checkRunOf(t, 7, "k1", strings.Repeat("abcdefg", 10_000))
	with := func(run github.CheckRun, change func(*github.CheckRun)) []github.CheckRun {
		change(&run)
		return []github.CheckRun{run}
	}
	for name, tc := range map[string]struct {
		reviews []github.Review
		runs    []github.CheckRun
		failure error
	}{
		"never reviewed":                   {nil, nil, nil},
		"no check run":                     {last, nil, nil},
		"only an earlier review's":         {last, []github.CheckRun{checkRunOf(t, 6, "k0", "1.older")}, nil},
		"of another pull request":          {last, with(whole, func(r *github.CheckRun) { r.Reference = recordReference(43, "k1") }), nil},
		"of one whose number starts alike": {last, with(whole, func(r *github.CheckRun) { r.Reference = recordReference(421, "k1") }), nil},
		"one too long to keep":             {last, []github.CheckRun{checkRunOf(t, 7, "k1", strings.Repeat("a", 140_000))}, nil},
		"its second part missing":          {last, with(split, func(r *github.CheckRun) { r.Text = "" }), nil},
		"its first part missing":           {last, with(split, func(r *github.CheckRun) { r.Summary = whole.Summary[:strings.Index(whole.Summary, "<!--")] }), nil},
		"its parts changed over": {last, with(split, func(r *github.CheckRun) {
			visible, first, _ := strings.Cut(r.Summary, "<!--")
			r.Summary, r.Text = visible+r.Text, "<!--"+first
		}), nil},
		"a second part beside a whole one": {last, with(whole, func(r *github.CheckRun) { r.Text = split.Text }), nil},
		"on a commit GitHub let go":        {last, nil, &github.Refused{Failure: &surfacev1.CouldNotRead{Message: "No commit found"}}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := published(t)
			host.EXPECT().OwnReviews(ctx, 42).Return(tc.reviews, nil).Once()
			if tc.reviews != nil {
				host.EXPECT().OwnCheckRuns(ctx, lastHead).Return(tc.runs, tc.failure).Once()
			}

			kept, err := a.ReadRecord(ctx)

			require.NoError(t, err)
			assert.Nil(t, kept.Record)
		})
	}
}

func TestReadRecord_AFailedReadIsNeverNone(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "502", Retryable: true}
	a, host := published(t)
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, down).Once()
	_, err := a.ReadRecord(ctx)
	assert.Equal(t, down, err)

	host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Head: lastHead, Body: markerOf("k1")}}, nil).Once()
	host.EXPECT().OwnCheckRuns(ctx, lastHead).Return(nil, &surfacev1.NotThisAdapters{Message: "404"}).Once()
	_, err = a.ReadRecord(ctx)
	assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, err)
}
