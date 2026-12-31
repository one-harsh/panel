package contract_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/adapter"
	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
	"github.com/one-harsh/panel/protocol/surface/v1/client"
)

const (
	head      = surfacev1.Revision("9f2c0000000000000000000000000000000000aa")
	mergeBase = surfacev1.Revision("41ab000000000000000000000000000000000000")
)

var (
	path       = "orders.py"
	start, end = 3, 4
	record     = "1.H4sI+/8="
	anchor     = surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
	change     = surfacev1.Change{Repository: "acme/shop", Head: head, Target: "main", MergeBase: mergeBase}
	pr         = github.PullRequest{Open: true, Head: head, Target: "main", Description: "Round every amount."}
	asked      = surfacev1.InitializeParams{Versions: []surfacev1.Version{surfacev1.Version1}, Repository: "acme/shop", Change: "42"}
)

func served(t *testing.T, host adapter.Host) *client.Client {
	t.Helper()
	return serving(t, adapter.New(host, io.Discard))
}

func TestSession_AReviewReadsThePullRequestAndIsPublishedOnce(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{Issues: true, Checks: true, Record: true}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Times(3)
	host.EXPECT().MergeBase(mock.Anything, "main", head).Return(mergeBase, nil).Twice()
	host.EXPECT().PeoplesComments(mock.Anything, pr, mock.Anything).Return(nil, nil).Once()
	host.EXPECT().ConversationMessages(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().ClosingIssues(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().Checks(mock.Anything, head).Return([]surfacev1.Check{{Name: "build", State: surfacev1.CheckStateSuccess, Summary: "Built"}}, nil).Once()
	calling := served(t, host)

	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	assert.Equal(t, surfacev1.Version1, initialized.Version)
	assert.True(t, *initialized.Capabilities.Record)
	assert.True(t, *initialized.Capabilities.Threads.Lines)
	assert.Nil(t, initialized.Capabilities.Threads.Files, "what is about a whole file is told in the review")
	assert.False(t, *initialized.Capabilities.Actions.RequestChanges, "nothing holds up merging here")
	assert.True(t, *initialized.Capabilities.Actions.Check)

	read, err := calling.ReadChange(ctx)
	require.NoError(t, err)
	assert.Equal(t, change, read.Change)
	assert.Equal(t, "Round every amount.", read.Description)
	assert.NotNil(t, read.Issues, "a declared read with nothing in it arrives empty, never left out")
	assert.Empty(t, read.Issues)
	assert.NotNil(t, read.Discussion)
	assert.Len(t, read.Checks, 1)

	stands, err := calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	require.NoError(t, err)
	assert.Equal(t, surfacev1.StillStandsResult{Stands: true, Now: &change}, stands)

	var posted string
	var threads []github.LineComment
	host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().OwnThreads(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(mock.Anything, 42).Return(map[string][]github.Lines{path: {{Start: 1, End: 9}}}, nil).Once()
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, body string, comments []github.LineComment) (int64, error) {
		posted, threads = body, comments
		return 0, &surfacev1.CouldNotRead{Message: "connection reset", Retryable: true}
	}).Once()
	publish := surfacev1.PublishParams{Key: "k", Change: change, Review: review, Record: &record,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckFailure}}
	_, err = calling.Publish(ctx, publish)
	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, err, &failed)
	assert.False(t, failed.Published)
	assert.True(t, surfacev1.Retryable(err), "the answer was lost, so Panel asks again")
	require.Len(t, threads, 2)
	assert.Contains(t, threads[0].Body, "**About the whole file.**\n\n**Blocking**\n\n**Problem.** Totals drift since \\#\u200b12\\.")
	assert.Equal(t, github.Lines{Start: 1, End: 1}, threads[0].Lines)
	assert.Contains(t, threads[1].Body, "**Problem.** Nothing covers rounding")
	assert.Equal(t, github.Lines{Start: 3, End: 4}, threads[1].Lines)
	assert.Contains(t, posted, "<summary>1 earlier finding closed</summary>")

	host.EXPECT().OwnReviews(mock.Anything, 42).Return([]github.Review{{ID: 7, Body: posted}}, nil).Once()
	host.EXPECT().OwnCheckRuns(mock.Anything, head).Return(nil, nil).Once()
	var kept github.CheckRun
	host.EXPECT().CreateCheckRun(mock.Anything, mock.MatchedBy(func(run github.CheckRun) bool {
		return run.Head == head && run.Title == "Blocked" && run.Conclusion == "failure" && strings.Contains(run.Summary, record)
	})).RunAndReturn(func(_ context.Context, run github.CheckRun) error {
		kept = run
		return nil
	}).Once()
	host.EXPECT().OwnThreads(mock.Anything, 42).Return([]github.Thread{{ID: "PRRC_1", Body: threads[0].Body}, {ID: "PRRC_2", Body: threads[1].Body}}, nil).Once()
	published, err := calling.Publish(ctx, publish)
	require.NoError(t, err, "the review is found, never posted twice, and its record written")
	assert.Equal(t, []surfacev1.Placement{{Finding: "f1", Thread: "PRRC_1"}, {Finding: "f2", Thread: "PRRC_2"}}, published.Threads)

	host.EXPECT().OwnReviews(mock.Anything, 42).Return([]github.Review{{ID: 7, Head: head, Body: posted}}, nil).Once()
	host.EXPECT().OwnCheckRuns(mock.Anything, head).Return([]github.CheckRun{kept}, nil).Once()
	readBack, err := calling.ReadRecord(ctx)
	require.NoError(t, err)
	require.NotNil(t, readBack.Record)
	assert.Equal(t, record, *readBack.Record, "the next review reads back what this one kept")
}

// A record its installation may not keep never reaches the adapter, and one
// GitHub refuses is told apart from a review that is not out.
func TestSession_ARecordIsKeptOnlyWhereDeclaredAndItsFailureSaysTheReviewIsOut(t *testing.T) {
	for name, access := range map[string]github.Access{"declared": {Record: true}, "not declared": {}} {
		t.Run(name, func(t *testing.T) {
			host := adapter.NewMockHost(t)
			host.EXPECT().Open(mock.Anything, "acme", "shop").Return(access, nil).Once()
			host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Once()
			host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Once()
			host.EXPECT().Diff(mock.Anything, 42).Return(nil, nil).Once()
			host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, mock.Anything).Return(7, nil).Once()
			reads := 2
			if access.Record {
				host.EXPECT().CreateCheckRun(mock.Anything, mock.Anything).Return(&surfacev1.NotPermitted{Message: "403"}).Once()
				reads = 1
			}
			host.EXPECT().OwnThreads(mock.Anything, 42).Return(nil, nil).Times(reads)
			calling := served(t, host)
			_, err := calling.Initialize(context.Background(), asked)
			require.NoError(t, err)

			_, err = calling.Publish(context.Background(), surfacev1.PublishParams{Key: "k", Change: change, Review: review, Record: &record,
				Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})

			if !access.Record {
				require.NoError(t, err)
				return
			}
			var failed *surfacev1.CouldNotPublish
			require.ErrorAs(t, err, &failed)
			assert.True(t, failed.Published)
		})
	}
}

func TestSession_AReviewGitHubRefusesIsPostedAgainWithEveryFindingInIt(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Once()
	host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().Diff(mock.Anything, 42).Return(map[string][]github.Lines{path: {{Start: 1, End: 9}}}, nil).Once()
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, mock.MatchedBy(func(on []github.LineComment) bool { return len(on) == 2 })).
		Return(0, &github.Refused{Failure: &surfacev1.CouldNotRead{Message: "line could not be resolved"}}).Once()
	var posted string
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, []github.LineComment(nil)).RunAndReturn(func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, body string, _ []github.LineComment) (int64, error) {
		posted = body
		return 7, nil
	}).Once()
	host.EXPECT().OwnThreads(mock.Anything, 42).Return(nil, nil).Twice()
	calling := serving(t, adapter.New(host, io.Discard))
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	_, err = calling.Publish(ctx, surfacev1.PublishParams{Key: "k", Change: change, Review: review,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})

	require.NoError(t, err)
	assert.Contains(t, posted, "**Problem.** Totals drift")
	assert.Contains(t, posted, "**Problem.** Nothing covers rounding")
}

func TestSession_AFindingWithAThreadGetsNoSecondOne(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Once()
	host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Twice()
	host.EXPECT().Diff(mock.Anything, 42).Return(map[string][]github.Lines{path: {{Start: 1, End: 9}}}, nil).Twice()
	calling := served(t, host)
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	publish := surfacev1.PublishParams{Key: "first", Change: change, Review: review,
		Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}}

	var opened []github.Thread
	host.EXPECT().OwnThreads(mock.Anything, 42).Return(nil, nil).Once()
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, _ string, comments []github.LineComment) (int64, error) {
		for i, comment := range comments {
			opened = append(opened, github.Thread{ID: fmt.Sprintf("PRRC_%d", i+1), URL: fmt.Sprintf("https://github.com/acme/shop/pull/42#discussion_r%d", i+1), Body: comment.Body})
		}
		return 7, nil
	}).Once()
	host.EXPECT().OwnThreads(mock.Anything, 42).RunAndReturn(func(context.Context, int) ([]github.Thread, error) {
		return opened, nil
	}).Times(3)
	first, err := calling.Publish(ctx, publish)
	require.NoError(t, err)

	var posted string
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, []github.LineComment(nil)).RunAndReturn(func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, body string, _ []github.LineComment) (int64, error) {
		posted = body
		return 8, nil
	}).Once()
	publish.Key = "second"
	second, err := calling.Publish(ctx, publish)

	require.NoError(t, err)
	assert.Contains(t, posted, " · still open · [`orders.py`](https://github.com/acme/shop/pull/42#discussion_r1): Totals drift")
	assert.Contains(t, posted, "\n\n1 advisory from an earlier review, in its own thread.\n\n")
	assert.Equal(t, []surfacev1.Placement{{Finding: "f1", Thread: "PRRC_1"}, {Finding: "f2", Thread: "PRRC_2"}}, first.Threads)
	assert.Equal(t, first.Threads, second.Threads)
}

func TestSession_AClosedFindingsThreadIsToldOnceAndPanelsReplyIsNeverReadBack(t *testing.T) {
	reason, by, disagrees := "A test now covers rounding.", "ann", false
	for name, tc := range map[string]struct {
		cause    surfacev1.ClosedFindingCause
		concurs  *bool
		told     string
		collapse bool
	}{
		"fixed": {surfacev1.ClosedFindingCauseFixed, nil, "**Fixed** at `9f2c000`. A test now covers rounding\\.", true},
		"accepted": {surfacev1.ClosedFindingCauseAccepted, &disagrees,
			"**Accepted** at `9f2c000` by ann. Panel does not agree it is harmless. A test now covers rounding\\.", false},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			host := adapter.NewMockHost(t)
			host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{Record: true}, nil).Once()
			host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Twice()
			calling := served(t, host)
			initialized, err := calling.Initialize(ctx, asked)
			require.NoError(t, err)
			assert.True(t, *initialized.Capabilities.Threads.Replies)
			assert.Nil(t, initialized.Capabilities.Threads.Resolving, "the App may not write contents here")

			// The thread f0 got when it was raised.
			raised, closed := review, review
			raised.Findings = []surfacev1.Finding{review.Findings[1]}
			raised.Findings[0].ID, raised.Closed = "f0", []surfacev1.ClosedFinding{}
			closed.Findings = []surfacev1.Finding{}
			closed.Closed = []surfacev1.ClosedFinding{{ID: "f0", Anchor: anchor, Problem: "Nothing tests rounding.", Cause: tc.cause, At: &change.Head, By: &by, Reason: &reason, Concurs: tc.concurs}}

			var thread github.Thread
			var posted string
			host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Times(3)
			host.EXPECT().Diff(mock.Anything, 42).Return(map[string][]github.Lines{path: {{Start: 1, End: 9}}}, nil).Times(3)
			host.EXPECT().OwnThreads(mock.Anything, 42).RunAndReturn(func(context.Context, int) ([]github.Thread, error) {
				if thread.ID == "" {
					return nil, nil
				}
				return []github.Thread{thread}, nil
			}).Times(7)
			host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ int, _ surfacev1.Revision, _ github.ReviewEvent, body string, comments []github.LineComment) (int64, error) {
				posted = body
				if len(comments) > 0 {
					thread = github.Thread{ID: "PRRC_1", Comment: 1, URL: "https://github.com/acme/shop/pull/42#discussion_r1", Body: comments[0].Body}
				}
				return 7, nil
			}).Times(3)
			if tc.collapse {
				host.EXPECT().Collapse(mock.Anything, mock.Anything).Return(nil).Once()
			}
			host.EXPECT().Reply(mock.Anything, 42, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ int, on github.Thread, body string) error {
				assert.Equal(t, "PRRC_1", on.ID)
				assert.Contains(t, body, tc.told)
				thread.Replies = append(thread.Replies, body)
				return nil
			}).Once()

			for key, publication := range []surfacev1.Publication{raised, closed, closed} {
				_, err := calling.Publish(ctx, surfacev1.PublishParams{Key: string(rune('a' + key)), Change: change, Review: publication,
					Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})
				require.NoError(t, err)
			}
			assert.Contains(t, posted, "Closed at `9f2c000`: 1 "+name+" ([`orders.py`](https://github.com/acme/shop/pull/42#discussion_r1)). More on its thread.")

			host.EXPECT().Resolutions(mock.Anything, pr).Return(nil, nil).Once()
			previous, err := calling.ReadPrevious(ctx)
			require.NoError(t, err)
			assert.Equal(t, []surfacev1.Thread{{Thread: "PRRC_1", Finding: &raised.Findings[0].ID}}, previous.Threads)
		})
	}
}

func TestSession_AThreadItsAuthorResolvesAgainIsReopenedByTheNextReviewOfTheSameHead(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{Resolve: true}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Times(3)
	calling := served(t, host)
	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	assert.True(t, *initialized.Capabilities.Threads.Resolving)

	yes, reason := true, "Totals still drift."
	reopened := review
	reopened.Findings = []surfacev1.Finding{review.Findings[1]}
	reopened.Findings[0].Reopen, reopened.Findings[0].Reason = &yes, &reason
	thread := github.Thread{ID: "PRRC_1", Comment: 1, URL: "https://github.com/acme/shop/pull/42#discussion_r1",
		Body: "Nothing covers rounding.\n\n<!-- panel:finding:f2 -->"}
	host.EXPECT().OwnReviews(mock.Anything, 42).Return(nil, nil).Twice()
	host.EXPECT().Diff(mock.Anything, 42).Return(map[string][]github.Lines{path: {{Start: 1, End: 9}}}, nil).Twice()
	host.EXPECT().OwnThreads(mock.Anything, 42).RunAndReturn(func(context.Context, int) ([]github.Thread, error) {
		return []github.Thread{thread}, nil
	}).Times(4)
	host.EXPECT().Review(mock.Anything, 42, head, mock.Anything, mock.Anything, []github.LineComment(nil)).Return(7, nil).Twice()

	for _, key := range []string{"a", "b"} {
		unresolved := host.EXPECT().Unresolve(mock.Anything, pr, thread).Return(true, nil).Once()
		host.EXPECT().Reply(mock.Anything, 42, thread, mock.Anything).RunAndReturn(func(_ context.Context, _ int, _ github.Thread, body string) error {
			assert.True(t, strings.HasPrefix(body, "**Reopened** at `9f2c000`: this still holds. Totals still drift\\."), body)
			thread.Replies = append(thread.Replies, body)
			return nil
		}).Once().NotBefore(unresolved)
		_, err := calling.Publish(ctx, surfacev1.PublishParams{Key: key, Change: change, Review: reopened,
			Actions: surfacev1.Actions{RequestChanges: surfacev1.ActionsRequestChangesLeave, Check: surfacev1.ActionsCheckNone}})
		require.NoError(t, err)
	}
}

func TestSession_AReadNotDeclaredNeverCrosses(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Twice()
	host.EXPECT().MergeBase(mock.Anything, "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().PeoplesComments(mock.Anything, pr, mock.Anything).Return(nil, nil).Once()
	host.EXPECT().ConversationMessages(mock.Anything, 42).Return(nil, nil).Once()
	calling := served(t, host)

	initialized, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	read, err := calling.ReadChange(ctx)
	require.NoError(t, err)

	assert.Nil(t, initialized.Capabilities.Reads.Issues)
	assert.Nil(t, initialized.Capabilities.Reads.Checks)
	assert.Nil(t, read.Issues, "not offered is left out")
	assert.Nil(t, read.Checks, "not offered is left out")
}

func TestSession_EachFailureCrossesAsTheProtocolsAnswer(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(github.PullRequest{}, &surfacev1.CouldNotRead{Message: "502", Retryable: true}).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(github.PullRequest{}, &surfacev1.NotPermitted{Message: "403"}).Once()
	calling := served(t, host)
	_, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)

	_, err = calling.ReadChange(ctx)
	assert.True(t, surfacev1.Retryable(err))

	_, err = calling.StillStands(ctx, surfacev1.StillStandsParams{Change: change})
	var refused *surfacev1.NotPermitted
	assert.ErrorAs(t, err, &refused)
}

func TestSession_ARepositoryWithoutTheAppDoesNotStart(t *testing.T) {
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, &surfacev1.NotThisAdapters{Message: "not installed"}).Once()
	calling := served(t, host)

	_, err := calling.Initialize(context.Background(), asked)

	var unknown *surfacev1.NotThisAdapters
	assert.ErrorAs(t, err, &unknown)
}

var review = surfacev1.Publication{
	Verdict:    surfacev1.Verdict{Outcome: surfacev1.OutcomeBlocked, Holds: []surfacev1.Outcome{surfacev1.OutcomeBlocked}},
	Risks:      []surfacev1.Risk{},
	Shortfalls: []surfacev1.Shortfall{},
	Findings: []surfacev1.Finding{{
		ID: "f1", Lens: "correctness", Severity: surfacev1.FindingSeverityBlocking, Anchor: anchor,
		Substance: surfacev1.Substance{Problem: "Totals drift since #12.", Impact: "Buyers overpay.", Remedy: "Round each amount."},
		Citations: []surfacev1.CodeRef{{Path: path, StartLine: 3, EndLine: 3}},
	}, {
		ID: "f2", Lens: "tests", Severity: surfacev1.FindingSeverityAdvisory, Anchor: surfacev1.Anchor{Kind: surfacev1.AnchorKindLines, Path: &path, StartLine: &start, EndLine: &end},
		Substance: surfacev1.Substance{Problem: "Nothing covers rounding", Impact: "A later change can break it", Remedy: "Cover it"},
		Citations: []surfacev1.CodeRef{{Path: path, StartLine: 3, EndLine: 4}},
	}},
	Closed:          []surfacev1.ClosedFinding{{ID: "f0", Anchor: anchor, Problem: "Nothing tests rounding.", Cause: surfacev1.ClosedFindingCauseFixed}},
	Excluded:        []surfacev1.Exclusion{},
	RulesNotApplied: []surfacev1.RuleNotApplied{},
	Usage:           []surfacev1.PersonaUsage{},
}

func TestSession_AQuestionIsReadAndAnsweredOnce(t *testing.T) {
	ctx := context.Background()
	host := adapter.NewMockHost(t)
	host.EXPECT().Open(mock.Anything, "acme", "shop").Return(github.Access{}, nil).Once()
	host.EXPECT().PullRequest(mock.Anything, 42).Return(pr, nil)
	sam := github.Account{ID: 12, Login: "sam"}
	messages := []github.Message{{Number: 3312, ID: "IC_3312", By: sam, Body: "/panel why retry?"}}
	host.EXPECT().ConversationMessages(mock.Anything, 42).RunAndReturn(func(context.Context, int) ([]github.Message, error) { return messages, nil })
	host.EXPECT().Role(mock.Anything, pr, sam).Return(surfacev1.RoleWriter, nil)
	host.EXPECT().Comment(mock.Anything, 42, mock.Anything).RunAndReturn(func(_ context.Context, _ int, body string) error {
		messages = append(messages, github.Message{Number: 3313, Own: true, Body: body})
		return nil
	}).Once()
	calling := served(t, host)
	declared, err := calling.Initialize(ctx, asked)
	require.NoError(t, err)
	assert.True(t, *declared.Capabilities.Conversation)

	read, err := calling.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "3312"})
	require.NoError(t, err)
	assert.True(t, read.CanWrite)
	assert.False(t, read.Answered)

	text, bears := "It carries a key.", false
	answer := surfacev1.AnswerParams{Message: "3312", Change: change, Answer: surfacev1.MessageAnswer{Text: &text, MayChangeVerdict: &bears}}
	require.NoError(t, calling.Answer(ctx, answer))
	require.NoError(t, calling.Answer(ctx, answer), "a retry posts nothing")

	read, err = calling.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "3312"})
	require.NoError(t, err)
	assert.True(t, read.Answered)

	host.EXPECT().MergeBase(mock.Anything, "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().PeoplesComments(mock.Anything, pr, mock.Anything).Return(nil, nil).Once()
	again, err := calling.ReadChange(ctx)
	require.NoError(t, err)
	require.Len(t, again.Answers, 1)
	assert.Equal(t, "IC_3312", again.Answers[0].To)
	assert.Contains(t, again.Answers[0].Text, "It carries a key")
	assert.NotContains(t, again.Answers[0].Text, "<!--")
}
