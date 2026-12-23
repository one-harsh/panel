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

func published(t *testing.T) (*Adapter, *MockHost, *strings.Builder) {
	t.Helper()
	a, host := initialized(t, github.Access{Record: true})
	log := &strings.Builder{}
	a.log = log
	host.EXPECT().Threads(ctx, 42, int64(7)).Return(nil, nil).Maybe()
	return a, host, log
}

func posting(host *MockHost) *mock.Call {
	host.EXPECT().OwnReviews(ctx, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, 42).Return(nil, nil).Once()
	return host.EXPECT().Review(ctx, 42, head, mock.Anything, mock.Anything).Return(7, nil).Once()
}

func TestPublish_TheRecordIsKeptUnreadInACheckRunOnceTheReviewIsOut(t *testing.T) {
	a, host, _ := published(t)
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
	assert.Equal(t, github.CheckRun{Head: head, Name: "Panel", Title: "Approvable",
		Summary: "Panel's review is [on the pull request](https://github.com/acme/shop/pull/42#pullrequestreview-7). This check keeps Panel's own record of it, and is no judgement on merging.\n\n<!-- panel:record:1/1:1.H4sI+/8= -->"}, run)
}

func TestRecordReference_TellsApartPullRequestsAndReviewsOnOneHead(t *testing.T) {
	assert.Equal(t, recordReference(42, "k1"), recordReference(42, "k1"))
	assert.NotEqual(t, recordReference(42, "k1"), recordReference(42, "k2"))
	assert.NotEqual(t, recordReference(42, "k1"), recordReference(43, "k1"))
}

func TestPublish_ARetryKeepsAMissingRecordAndNeverASecond(t *testing.T) {
	for name, kept := range map[string]bool{"missing": false, "kept already": true} {
		t.Run(name, func(t *testing.T) {
			a, host, _ := published(t)
			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
			host.EXPECT().HasCheckRun(ctx, head, recordReference(42, "k1")).Return(kept, nil).Once()
			if !kept {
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
	a, host, log := published(t)
	posting(host)
	var run github.CheckRun
	host.EXPECT().CreateCheckRun(ctx, mock.Anything).RunAndReturn(func(_ context.Context, r github.CheckRun) error {
		run = r
		return nil
	}).Once()

	_, err := a.Publish(ctx, recorded(strings.Repeat("a", 140_000)))

	require.NoError(t, err)
	assert.Empty(t, run.Text)
	assert.NotContains(t, run.Summary, "panel:record")
	assert.Contains(t, run.Summary, "the next review covers the whole change")
	assert.Contains(t, log.String(), "140000 characters long, is more than a check run holds, so it is not kept")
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
			a, host, _ := published(t)
			posting(host)
			host.EXPECT().CreateCheckRun(ctx, mock.Anything).Return(tc.failure).Once()
			_, err := a.Publish(ctx, recorded("1.aa"))
			assert.Equal(t, want, err, "writing it")

			host.EXPECT().OwnReviews(ctx, 42).Return([]github.Review{{ID: 7, Body: markerOf("k1")}}, nil).Once()
			host.EXPECT().HasCheckRun(ctx, head, mock.Anything).Return(false, tc.failure).Once()
			_, err = a.Publish(ctx, recorded("1.aa"))
			assert.Equal(t, want, err, "looking for it")
		})
	}
}
