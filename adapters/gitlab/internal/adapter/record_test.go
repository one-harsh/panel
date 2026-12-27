package adapter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func recorded(record string) surfacev1.PublishParams {
	params := publishing("Fine.")
	params.Record = &record
	return params
}

func summaryWith(t *testing.T, a *Adapter, key, record string) string {
	t.Helper()
	summary, err := a.summaryOf(recorded(record), visible{}, markerOf(key))
	require.NoError(t, err)
	return summary
}

func TestSummaryOf_ARecordThatDoesNotFitIsLeftOutWholeAndTheReviewStands(t *testing.T) {
	a, _ := initialized(t)
	plain, err := a.summaryOf(publishing("Fine."), visible{}, markerOf("k1"))
	require.NoError(t, err)
	most := maxBody - len(plain) - len("<!-- panel:record: -->\n")

	full := summaryWith(t, a, "k1", strings.Repeat("a", most))
	assert.Len(t, full, maxBody)
	assert.True(t, strings.HasSuffix(full, "aa -->\n"+markerOf("k1")))
	assert.Equal(t, plain, summaryWith(t, a, "k1", strings.Repeat("a", most+1)))
}

func TestPublish_ACorrectedSummaryKeepsNothingSomeoneElseWroteInIt(t *testing.T) {
	a, host := initialized(t)
	written := summaryWith(t, a, "k1", "1.aa")
	showing(host, strings.Replace(written, "1.aa", "1.forged", 1))
	host.EXPECT().EditComment(ctx, "7", 42, int64(301), written).Return(nil).Once()

	_, err := a.Publish(ctx, recorded("1.aa"))

	assert.NoError(t, err)
}

func TestPublish_ClearsEarlierReviewsRecordsAndNeverALaterOnes(t *testing.T) {
	a, host := initialized(t)
	first, second := summaryWith(t, a, "k-2", "1.first"), summaryWith(t, a, "k-1", "1.second")
	without := func(key string) string {
		body, err := a.summaryOf(publishing("Fine."), visible{}, markerOf(key))
		require.NoError(t, err)
		return body
	}
	forged := strings.Replace(summaryWith(t, a, "k0", "1.aa"), "<!-- panel:record", "<!-- panel:record:1.forged -->\n<!-- panel:record", 1)
	showing(host, first, second, without("k-3"), forged, summaryWith(t, a, "k1", "1.aa"), summaryWith(t, a, "k2", "1.later"))
	// The review is out, so one that cannot be cleared does not fail it.
	host.EXPECT().EditComment(ctx, "7", 42, int64(301), without("k-2")).Return(down).Once()
	host.EXPECT().EditComment(ctx, "7", 42, int64(302), without("k-1")).Return(nil).Once()

	_, err := a.Publish(ctx, recorded("1.aa"))

	assert.NoError(t, err)
}

func TestReadRecord_IsTheLastSummarysWhateverOrderGitLabListsThemIn(t *testing.T) {
	a, host := initialized(t)
	older, last := summaryWith(t, a, "k0", "1.older"), summaryWith(t, a, "k1", "1.H4sI+/8=")
	discussing(host, gitlab.Discussion{Note: 303, Body: last}, gitlab.Discussion{Note: 302, Body: threadBy("k1", "total")}, gitlab.Discussion{Note: 301, Body: older})
	host.EXPECT().UneditedByOthers(ctx, int64(303), panel).Return(last, true, nil).Once()

	kept, err := a.ReadRecord(ctx)

	require.NoError(t, err)
	require.NotNil(t, kept.Record)
	assert.Equal(t, "1.H4sI+/8=", *kept.Record)
}

func TestReadRecord_IsNoneWhereItCannotBeTrusted(t *testing.T) {
	a, _ := initialized(t)
	older, summary, thread := summaryWith(t, a, "k0", "1.older"), summaryWith(t, a, "k1", "1.aa"), threadBy("k1", "total")
	bare, err := a.summaryOf(publishing("<!-- panel:record:1.aa -->"), visible{}, markerOf("k1"))
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		shown    []gitlab.Discussion
		body     string
		unedited bool
	}{
		"never reviewed":                {nil, "", false},
		"edited, or deleted since":      {listed(older, summary), "", false},
		"a last review with no summary": {listed(older, thread), thread, true},
		"a last review with no record":  {listed(older, bare), bare, true},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			discussing(host, tc.shown...)
			host.EXPECT().UneditedByOthers(ctx, mock.Anything, panel).Return(tc.body, tc.unedited, nil).Maybe()

			kept, err := a.ReadRecord(ctx)

			require.NoError(t, err)
			assert.Nil(t, kept.Record)
		})
	}
}

func TestReadRecord_AFailedReadIsNeverNone(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(nil, down).Once()
	_, err := a.ReadRecord(ctx)
	assert.Same(t, down, err)

	showing(host, markerOf("k1"))
	host.EXPECT().UneditedByOthers(ctx, int64(301), panel).Return("", false, &surfacev1.NotThisAdapters{Message: "404"}).Once()
	_, err = a.ReadRecord(ctx)
	assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, err)
}
