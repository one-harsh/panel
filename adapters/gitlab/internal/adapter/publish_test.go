package adapter

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	"github.com/one-harsh/panel/adapters/internal/lines"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const (
	blocking = surfacev1.FindingSeverityBlocking
	advisory = surfacev1.FindingSeverityAdvisory
)

func onLines(path string, start, end int) surfacev1.Anchor {
	return surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end}
}

func finding(id string, severity surfacev1.FindingSeverity, anchor surfacev1.Anchor) surfacev1.Finding {
	return surfacev1.Finding{ID: id, Severity: severity, Anchor: anchor,
		Substance: surfacev1.Substance{Problem: id + " drifts", Impact: id + " costs money", Remedy: "Round once"}}
}

func publishing(summary string, findings ...surfacev1.Finding) surfacev1.PublishParams {
	return surfacev1.PublishParams{Key: "k1", Change: change, Review: surfacev1.Publication{
		Verdict: surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked}, Summary: summary, Findings: findings}}
}

var (
	diff  = gitlab.Diff{Head: head, Files: map[string]gitlab.File{"orders.py": {Path: "orders.py", Blocks: []lines.Range{{Start: 3, End: 9}}}}}
	total = finding("total", blocking, onLines("orders.py", 4, 6))
	stays = finding("stays", advisory, wholeChange)
	down  = &surfacev1.CouldNotRead{Message: "down", Retryable: true}
)

// What GitLab lists of Panel's own, in the order given.
func listed(bodies ...string) []gitlab.Discussion {
	var discussions []gitlab.Discussion
	for i, body := range bodies {
		discussions = append(discussions, gitlab.Discussion{ID: fmt.Sprintf("d%d", i+1), Note: int64(301 + i), Body: body})
	}
	return discussions
}

func threadBy(key, finding string) string {
	return "Drifts.\n\n" + markerOf(key) + "\n" + layout.ThreadMarker(finding)
}

func showing(host *MockHost, bodies ...string) {
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(listed(bodies...), nil).Once()
}

type sent struct {
	threads   []string
	on        []lines.Range
	summary   string
	corrected string
}

// Expects one review with this many new threads, and keeps what is sent of it.
func expecting(host *MockHost, threads int) *sent {
	kept := &sent{}
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string, on gitlab.Spot) error {
		kept.threads, kept.on = append(kept.threads, body), append(kept.on, on.Lines)
		return nil
	}).Times(threads)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, summary string) error {
		kept.summary = summary
		return nil
	}).Once()
	return kept
}

func TestPublish_EachFindingGetsAThreadInTheDiffAndTheSummaryGoesOutWithThem(t *testing.T) {
	a, host := initialized(t)
	showing(host, "An earlier review.\n"+markerOf("k0"))
	kept := expecting(host, 3)
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(append(kept.threads, kept.summary)...), nil
	}).Once()
	hostile := total
	hostile.Substance.Problem = "/close"

	got, err := a.Publish(ctx, publishing("/close", hostile, finding("file", advisory, onFile("orders.py")), finding("whole", blocking, wholeChange), stays))

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "total", Thread: "d1"}, {Finding: "file", Thread: "d2"}, {Finding: "whole", Thread: "d3"}}, got.Threads,
		"one with no thread has no place")
	assert.Equal(t, []lines.Range{{Start: 4, End: 6}, {}, {Start: 3, End: 3}}, kept.on)
	assert.True(t, strings.HasPrefix(kept.threads[0], "**Blocking**\n\n**Problem.** \\/close"), kept.threads[0])
	assert.True(t, strings.HasPrefix(kept.threads[1], "**Advisory**\n\n**Problem.** file drifts"), kept.threads[1])
	assert.True(t, strings.HasPrefix(kept.threads[2], "**About the change as a whole.**\n\n**Blocking**"), kept.threads[2])
	assert.True(t, strings.HasSuffix(kept.threads[0], "\n\n"+markerOf("k1")+"\n"+layout.ThreadMarker("total")), kept.threads[0])
	assert.True(t, strings.HasPrefix(kept.summary, "# Blocked\n"), kept.summary)
	assert.True(t, strings.HasSuffix(kept.summary, "\n\n"+markerOf("k1")), kept.summary)
	assert.Contains(t, kept.summary, "("+mr.Web+"/-/commit/"+string(head)+")")
	assert.Contains(t, kept.summary, "stays costs money", "an advisory with no changed file is laid out")
	assert.NotContains(t, kept.summary, "total costs money", "its thread says the rest")
	assert.NotContains(t, kept.summary, "still open")
	for _, body := range append(kept.threads, kept.summary) {
		assert.NotRegexp(t, `(?m)^\s*/`, body, "GitLab runs a line that starts with a slash")
	}
}

func TestPublish_AFindingWithAThreadGetsNoSecondAndTheSummaryLinksToTheFirst(t *testing.T) {
	a, host := initialized(t)
	earlier := []string{threadBy("k0", "total"), threadBy("k0", "total")}
	showing(host, earlier...)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().Comment(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, posted string) error {
		summary = posted
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(append(earlier, summary)...), nil
	}).Once()

	got, err := a.Publish(ctx, publishing("Fine.", total))

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "total", Thread: "d1"}}, got.Threads)
	assert.Contains(t, summary, "still open · [`orders.py:4–6`]("+mr.Web+"/-/merge_requests/42#note_301)")
}

func TestPublish_ARetryFindsTheReviewAndPostsNothing(t *testing.T) {
	a, host := initialized(t)
	params, thread := publishing("Fine.", total, stays), threadBy("k1", "total")
	summary, err := a.summaryOf(params, visible{threads: map[string]gitlab.Discussion{"total": {Body: thread}}}, markerOf("k1"))
	require.NoError(t, err)
	showing(host, thread, summary)

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "total", Thread: "d1"}}, got.Threads)
}

func TestPublish_ARetryOfOneThatFailedPartWayPublishesOnlyWhatIsMissing(t *testing.T) {
	a, host := initialized(t)
	out := threadBy("k1", "total")
	showing(host, out)
	kept := expecting(host, 1)
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(append([]string{out, kept.summary}, kept.threads...)...), nil
	}).Once()

	got, err := a.Publish(ctx, publishing("Fine.", total, finding("file", advisory, onFile("orders.py"))))

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "total", Thread: "d1"}, {Finding: "file", Thread: "d3"}}, got.Threads)
	assert.NotContains(t, kept.summary, "still open", "this review opened its thread")
}

func TestPublish_AFindingWhoseThreadGitLabDropsIsLaidOutInTheSummary(t *testing.T) {
	a, host := initialized(t)
	showing(host)
	kept := expecting(host, 2)
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(kept.summary, kept.threads[1]), nil
	}).Once()
	host.EXPECT().EditComment(ctx, "7", 42, int64(301), mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, _ int64, summary string) error {
		kept.corrected = summary
		return nil
	}).Once()

	got, err := a.Publish(ctx, publishing("Fine.", total, finding("file", blocking, onFile("orders.py"))))

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "file", Thread: "d2"}}, got.Threads)
	assert.NotContains(t, kept.summary, "total costs money")
	assert.Contains(t, kept.corrected, "total costs money")
	assert.NotContains(t, kept.corrected, "file costs money")
	assert.NotContains(t, kept.corrected, "still open")
	assert.True(t, strings.HasSuffix(kept.corrected, markerOf("k1")), kept.corrected)
}

func TestPublish_AFindingWhoseThreadGitLabRefusesIsLaidOutInTheSummary(t *testing.T) {
	a, host := initialized(t)
	showing(host)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).Return(&surfacev1.CouldNotRead{Message: "400"}).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().Comment(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, posted string) error {
		summary = posted
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(summary), nil
	}).Once()

	got, err := a.Publish(ctx, publishing("Fine.", total))

	require.NoError(t, err)
	assert.Empty(t, got.Threads)
	assert.Contains(t, summary, "total costs money")
}

func TestPublish_ARiskTheScoutRaisedGetsOneThread(t *testing.T) {
	a, host := initialized(t)
	earlier, fresh, left := "r1", "r2", "r3"
	on, removed := onLines("orders.py", 4, 6), onFile("ledger.py")
	params := publishing("Fine.")
	params.Review.Risks = []surfacev1.Risk{
		{ID: &earlier, Anchor: &on, Source: surfacev1.RiskSourceScout, Reason: "Lets staff refund"},
		{ID: &fresh, Anchor: &removed, Source: surfacev1.RiskSourceScout, Reason: "Drops totals"},
		{ID: &left, Anchor: &on, Source: surfacev1.RiskSourceScout, Reason: "Skips the audit"},
		{Source: surfacev1.RiskSourceRules, Reason: "a person approves the change"},
	}
	threads := []gitlab.Discussion{riskThread("d1", "k0", earlier, false)}
	discussing(host, threads...)
	draft := "Risk.\n\n" + markerOf("k1") + "\n" + layout.RiskMarker(left)
	host.EXPECT().Drafts(ctx, "7", 42).Return([]gitlab.Draft{{ID: 5, Body: draft}}, nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	body := "**About** `ledger.py`.\n\n**Risk for a person to weigh**\n\nDrops totals\n\n" + markerOf("k1") + "\n" + layout.RiskMarker(fresh)
	host.EXPECT().AddDraft(ctx, "7", 42, body, gitlab.Spot{File: diff.Files["orders.py"], Lines: lines.Range{Start: 3, End: 3}}).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, posted string) error {
		summary = posted
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return append(threads, gitlab.Discussion{ID: "d2", Note: 303, Body: draft}, gitlab.Discussion{ID: "d3", Note: 304, Body: body},
			gitlab.Discussion{ID: "summary", Note: 400, Body: summary}), nil
	}).Once()

	got, err := a.Publish(ctx, params)

	require.NoError(t, err)
	assert.Empty(t, got.Threads, "a risk's thread is no finding's place")
	assert.Contains(t, summary, "- Lets staff refund ([its thread]("+mr.Web+"/-/merge_requests/42#note_302))")
	assert.Contains(t, summary, "- Drops totals *")
	assert.Contains(t, summary, "- a person approves the change *")
}

func TestPublish_ARetryKeepsTheDraftsAnEarlierAttemptLeft(t *testing.T) {
	a, host := initialized(t)
	showing(host)
	draft := threadBy("k1", "total")
	host.EXPECT().Drafts(ctx, "7", 42).Return([]gitlab.Draft{{ID: 5, Body: draft}, {ID: 6, Body: draft}}, nil).Once()
	host.EXPECT().DeleteDraft(ctx, "7", 42, int64(6)).Return(nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	var added, summary string
	host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string, _ gitlab.Spot) error {
		added = body
		return nil
	}).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, body string) error {
		summary = body
		return nil
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(draft, added, summary), nil
	}).Once()

	got, err := a.Publish(ctx, publishing("Fine.", total, finding("file", advisory, onFile("orders.py"))))

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "total", Thread: "d1"}, {Finding: "file", Thread: "d2"}}, got.Threads)
	assert.Contains(t, added, layout.ThreadMarker("file"))
}

// GitLab deletes the drafts only once it has published them all.
func TestPublish_ARetryDoesNotPublishADraftThatIsAlreadyOut(t *testing.T) {
	a, host := initialized(t)
	out, left := threadBy("k1", "total"), threadBy("k1", "file")
	showing(host, out)
	host.EXPECT().Drafts(ctx, "7", 42).Return([]gitlab.Draft{{ID: 5, Body: out}, {ID: 6, Body: left}}, nil).Once()
	deleted := host.EXPECT().DeleteDraft(ctx, "7", 42, int64(5)).Return(nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(down).Once().NotBefore(deleted)
	showing(host, out, left)

	_, err := a.Publish(ctx, publishing("Fine.", total, finding("file", advisory, onFile("orders.py"))))

	assert.Equal(t, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}, err)
}

func TestPublish_DraftsOfAnotherReviewAreDeletedAndAPersonsAreNeitherPublishedNorDeleted(t *testing.T) {
	a, host := initialized(t)
	showing(host)
	host.EXPECT().Drafts(ctx, "7", 42).Return([]gitlab.Draft{{ID: 5, Body: threadBy("k0", "total")}}, nil).Once()
	host.EXPECT().DeleteDraft(ctx, "7", 42, int64(5)).Return(down).Once()
	_, err := a.Publish(ctx, publishing("Fine.", total))
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}, err, "one that stays would be published with this review")

	showing(host)
	host.EXPECT().Drafts(ctx, "7", 42).Return([]gitlab.Draft{{ID: 5, Body: threadBy("k0", "total")}, {ID: 6, Body: "Not sure yet."}}, nil).Once()
	_, err = a.Publish(ctx, publishing("Fine.", total))
	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.Contains(t, failed.Message, "a draft comment on the merge request that Panel did not write")
	assert.False(t, failed.Published)
	assert.False(t, failed.Retryable)
}

func TestPublish_AReviewOfAnotherHeadOrProjectIsNotPublished(t *testing.T) {
	stale, pushed, elsewhere := diff, mr, publishing("Fine.", total)
	stale.Head, pushed.Head, elsewhere.Change.Repository = moved, moved, "acme/ledger"
	for name, tc := range map[string]struct {
		params    surfacev1.PublishParams
		reaching  func(*MockHost)
		retryable bool
	}{
		"another project": {params: elsewhere, reaching: func(*MockHost) {}},
		"a push while it was staged": {params: publishing("Fine.", total), reaching: func(host *MockHost) {
			showing(host)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
			host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).Return(nil).Once()
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(pushed, nil).Once()
		}},
		"a diff GitLab has not caught up on": {params: publishing("Fine.", total), retryable: true, reaching: func(host *MockHost) {
			showing(host)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().Diff(ctx, "7", 42).Return(stale, nil).Once()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			tc.reaching(host)

			_, err := a.Publish(ctx, tc.params)

			var failed *surfacev1.CouldNotPublish
			require.ErrorAs(t, err, &failed)
			assert.False(t, failed.Published)
			assert.Equal(t, tc.retryable, failed.Retryable)
		})
	}
}

func TestPublish_AFailureSaysWhetherAnythingIsVisibleAndWhetherToTryAgain(t *testing.T) {
	staged := func(host *MockHost, answer error) {
		showing(host)
		host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
		host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
		host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).Return(nil).Once()
		host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
		host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).Return(answer).Once()
	}
	refused := &surfacev1.CouldNotRead{Message: "422"}
	for name, tc := range map[string]struct {
		failing func(*MockHost)
		want    error
	}{
		"reading what is there": {func(host *MockHost) {
			host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(nil, down).Once()
		}, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}},
		"staging, over GitLab's rate limit": {func(host *MockHost) {
			showing(host)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
			host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).Return(down).Once()
		}, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}},
		"staging, not permitted": {func(host *MockHost) {
			showing(host)
			host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
			host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
			host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).Return(&surfacev1.NotPermitted{Message: "403"}).Once()
		}, &surfacev1.NotPermitted{Message: "403"}},
		"publishing any of it": {func(host *MockHost) {
			staged(host, refused)
			showing(host)
		}, &surfacev1.CouldNotPublish{Message: "422"}},
		"publishing, and then reading": {func(host *MockHost) {
			staged(host, down)
			host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(nil, refused).Once()
		}, &surfacev1.CouldNotPublish{Message: "down", Retryable: true}},
		"publishing the summary alone": {func(host *MockHost) {
			staged(host, down)
			showing(host, threadBy("k1", "total"))
		}, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}},
		"publishing the rest, after a reply": {func(host *MockHost) {
			discussing(host, gitlab.Discussion{Body: threadBy("k0", "total"), Replies: []string{replyBy("k1", "total")}})
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(gitlab.MergeRequest{}, down).Once()
		}, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}},
		"showing the summary": {func(host *MockHost) {
			staged(host, nil)
			showing(host, threadBy("k1", "total"))
		}, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "GitLab does not show the summary it was sent"}},
		"reading it back": {func(host *MockHost) {
			staged(host, nil)
			host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(nil, down).Once()
		}, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}},
		"correcting the summary": {func(host *MockHost) {
			staged(host, nil)
			showing(host, markerOf("k1"))
			host.EXPECT().EditComment(ctx, "7", 42, int64(301), mock.Anything).Return(down).Once()
		}, &surfacev1.CouldNotPublish{Published: true, Retryable: true, Message: "down"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			tc.failing(host)

			_, err := a.Publish(ctx, publishing("Fine.", total))

			assert.Equal(t, tc.want, err)
		})
	}
}

func TestPublish_AReviewGitLabShowsWholeIsPublishedThoughGitLabAnsweredWithAnError(t *testing.T) {
	a, host := initialized(t)
	showing(host)
	host.EXPECT().Drafts(ctx, "7", 42).Return(nil, nil).Once()
	host.EXPECT().Diff(ctx, "7", 42).Return(diff, nil).Once()
	host.EXPECT().AddDraft(ctx, "7", 42, mock.Anything, mock.Anything).Return(nil).Once()
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	var summary string
	host.EXPECT().PublishDrafts(ctx, "7", 42, mock.Anything).RunAndReturn(func(_ context.Context, _ string, _ int, posted string) error {
		summary = posted
		return down
	}).Once()
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).RunAndReturn(func(context.Context, string, int, int64) ([]gitlab.Discussion, error) {
		return listed(threadBy("k1", "total"), summary), nil
	}).Once()

	got, err := a.Publish(ctx, publishing("Fine.", total))

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Placement{{Finding: "total", Thread: "d1"}}, got.Threads)
}

func TestSummaryOf_AReviewOverGitLabsLimitIsRefusedNeverCut(t *testing.T) {
	a, _ := initialized(t)
	empty, err := a.summaryOf(publishing("é"), visible{}, "<!-- m -->")
	require.NoError(t, err)
	room := maxBody - utf8.RuneCountInString(empty)

	_, err = a.summaryOf(publishing(strings.Repeat("é", room+1)), visible{}, "<!-- m -->")
	assert.NoError(t, err)

	_, err = a.summaryOf(publishing(strings.Repeat("é", room+2)), visible{}, "<!-- m -->")
	assert.Equal(t, &surfacev1.CouldNotPublish{Message: "the review is 1000001 characters long, and GitLab takes at most 1000000 in one comment"}, err)
}

func TestLinkTo_APathStaysInsideItsLink(t *testing.T) {
	assert.Equal(t, "w/-/blob/h/a%20%28b%29%3F/%5Bc%5D.py#L5", linkTo("w", "h", onLines("a (b)?/[c].py", 5, 5)))
	assert.Equal(t, "w/-/blob/h/README.md?plain=1#L5-7", linkTo("w", "h", onLines("README.md", 5, 7)))
	assert.Empty(t, linkTo("w", "h", surfacev1.Anchor{Kind: surfacev1.AnchorKindChange}))
}
