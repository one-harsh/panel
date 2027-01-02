package adapter

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const answeredQuestion = "<!-- panel:answered:3312 -->"

var panels = gitlab.Account{ID: panel, Username: "panel"}

func saying(note int64, by gitlab.Account, body string) gitlab.Comment {
	return gitlab.Comment{Note: note, Discussion: "d7", By: by, Comment: surfacev1.Comment{
		ID: strconv.FormatInt(note, 10), Author: by.Username, Body: body, At: time.Date(2026, 12, 30, 9, 0, int(note%60), 0, time.UTC)}}
}

func answerSaying(text string) surfacev1.AnswerParams {
	next := surfacev1.AnswerNextFirstReviewPending
	return surfacev1.AnswerParams{Message: "note_3312", Change: change, Answer: surfacev1.MessageAnswer{Text: &text, Next: &next}}
}

func TestReadMessage_SaysWhetherWhoeverAskedCanWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		by     gitlab.Account
		person bool
		level  int
		role   surfacev1.Role
		want   bool
	}{
		"a writer":                     {jo, true, gitlab.Developer, surfacev1.RoleWriter, true},
		"an author who can write":      {ann, true, gitlab.Developer, surfacev1.RoleAuthor, true},
		"an author from outside":       {ann, true, 0, surfacev1.RoleAuthor, false},
		"an author that is a program":  {ann, false, 0, surfacev1.RoleAuthor, false},
		"someone who can only read it": {reporter, true, gitlab.Developer - 1, surfacev1.RoleOther, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			question := saying(3312, tc.by, "/panel why retry?")
			path, thread := "orders.py", "d7"
			question.Thread, question.Anchor = &thread, &surfacev1.Anchor{Kind: surfacev1.AnchorKindFile, Path: &path}
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{question}, nil).Once()
			host.EXPECT().IsPerson(ctx, tc.by.ID).Return(tc.person, nil).Once()
			if tc.person {
				host.EXPECT().Role(ctx, "7", tc.by.ID).Return(tc.level, nil).Once()
			}

			got, err := a.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "note_3312"})

			require.NoError(t, err)
			want := question.Comment
			want.Role = tc.role
			assert.Equal(t, surfacev1.ReadMessageResult{Message: want, CanWrite: tc.want}, got)
		})
	}
}

func TestReadMessage_OnlyAReadableCommentOnThisMergeRequestByAnyoneElseIsAQuestion(t *testing.T) {
	for _, taken := range []bool{false, true} {
		a, host := initializedAs(t, gitlab.Planner-1, Options{IncludeConfidential: taken})
		private := saying(3313, jo, "/panel is the key safe?")
		private.Internal = true
		host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil)
		host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{private, saying(3400, panels, "Hello.")}, nil)
		host.EXPECT().IsPerson(ctx, jo.ID).Return(false, nil).Maybe()

		for _, name := range []string{"3313", "note_3400", "9", "", "../issues/7"} {
			_, err := a.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: name})
			assert.ErrorAs(t, err, new(*surfacev1.NotThisAdapters), name)
		}
		_, err := a.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "note_3313"})
		if taken {
			assert.NoError(t, err)
		} else {
			assert.ErrorAs(t, err, new(*surfacev1.NotThisAdapters))
		}
	}
}

func TestReadMessage_OnlyPanelsOwnAnswerToItCounts(t *testing.T) {
	for name, tc := range map[string]struct {
		said gitlab.Comment
		want bool
	}{
		"Panel's answer":                   {saying(3400, panels, "Yes.\n\n"+answeredQuestion+"\n"), true},
		"its answer to another":            {saying(3400, panels, "Yes.\n\n<!-- panel:answered:33 -->"), false},
		"a marker quoted inside a comment": {saying(3400, panels, "`"+answeredQuestion+"`\n\n<!-- panel:answered:33 -->"), false},
		"a marker someone else wrote":      {saying(3400, jo, answeredQuestion), false},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
			host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{saying(3312, jo, "/panel why?"), tc.said}, nil).Once()
			host.EXPECT().IsPerson(ctx, jo.ID).Return(false, nil).Once()

			got, err := a.ReadMessage(ctx, surfacev1.ReadMessageParams{Message: "note_3312"})

			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Answered)
		})
	}
}

func TestAnswer_IsOneReplyWhereTheQuestionWasAsked(t *testing.T) {
	a, host := initialized(t)
	question := saying(3312, jo, "/panel why retry?")
	var posted string
	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{question}, nil).Once()
	host.EXPECT().Reply(ctx, "7", 42, "d7", mock.Anything).Run(func(_ context.Context, _ string, _ int, _, body string) { posted = body }).Return(nil).Once()

	first := answerSaying("It carries a key.")
	kept := "1.H4s+/A=="
	first.Answer.Record = &kept
	require.NoError(t, a.Answer(ctx, first))

	assert.True(t, strings.HasPrefix(posted, "It carries a key"), "the thread shows the question, so it is not quoted: %s", posted)
	assert.Contains(t, posted, "request a review from Panel's account")
	assert.True(t, strings.HasSuffix(posted, layout.KeptMarker(kept)+"\n\n"+answeredQuestion), posted)
	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{question, saying(3400, panels, posted)}, nil).Once()
	require.NoError(t, a.Answer(ctx, answerSaying("It carries a key.")))
}

func TestAnswer_OneThatFailedLeavesTheQuestionOpen(t *testing.T) {
	a, host := initialized(t)
	why := "the budget ran out"
	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{saying(3312, jo, "/panel why?")}, nil).Once()
	host.EXPECT().Reply(ctx, "7", 42, "d7", mock.MatchedBy(func(body string) bool {
		return assert.Contains(t, body, why) && assert.NotContains(t, body, "panel:answered")
	})).Return(nil).Once()

	require.NoError(t, a.Answer(ctx, surfacev1.AnswerParams{Message: "note_3312", Change: change, Answer: surfacev1.MessageAnswer{Failed: &why}}))
}

func TestAnswer_SaysWhatKeptItFromBeingPosted(t *testing.T) {
	a, host := initialized(t)
	question := []gitlab.Comment{saying(3312, jo, "/panel why?")}
	host.EXPECT().Comments(ctx, "7", 42, head).Return(question, nil).Twice()
	host.EXPECT().Reply(ctx, "7", 42, "d7", mock.Anything).Return(down).Once()

	var failed *surfacev1.CouldNotPublish
	require.ErrorAs(t, a.Answer(ctx, answerSaying("Yes.")), &failed)
	assert.True(t, failed.Retryable)
	assert.False(t, failed.Published)

	failed = nil
	require.ErrorAs(t, a.Answer(ctx, answerSaying(strings.Repeat("a", maxBody))), &failed)
	assert.False(t, failed.Retryable)

	elsewhere := answerSaying("Yes.")
	elsewhere.Change.Repository = "acme/other"
	require.ErrorAs(t, a.Answer(ctx, elsewhere), &failed)

	host.EXPECT().Comments(ctx, "7", 42, head).Return(nil, nil).Once()
	assert.ErrorAs(t, a.Answer(ctx, answerSaying("Yes.")), new(*surfacev1.NotThisAdapters))
}

func TestReadChange_ReturnsPanelsAnswersButNoneSomebodyElseEditedOrFewerMayRead(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	answer := saying(3400, panels, "It carries a key.\n\n"+layout.KeptMarker("1.H4s+/A==")+"\n\n"+answeredQuestion)
	private := saying(3403, panels, "It is secret.\n\n"+answeredQuestion)
	private.Internal = true
	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{
		saying(3312, ann, "/panel why?"), answer,
		saying(3401, panels, "It is safe.\n\n"+answeredQuestion), saying(3402, ann, "It is safe.\n\n"+answeredQuestion),
		private, saying(3404, panels, "Hello.")}, nil).Once()
	host.EXPECT().EditedByOthers(ctx, "7", 42).Return(map[int64]bool{3400: false, 3401: true, 3403: false}, nil).Once()

	got, err := a.ReadChange(ctx)

	require.NoError(t, err)
	kept := "1.H4s+/A=="
	assert.Equal(t, []surfacev1.GivenAnswer{{To: "3312", Text: "It carries a key.", At: answer.At, Record: &kept}}, got.Answers)
}

func TestReadChange_AnswersWhoseEditorsCouldNotBeReadAreAFailedRead(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{saying(3312, ann, "/panel why?"), saying(3400, panels, answeredQuestion)}, nil).Once()
	host.EXPECT().EditedByOthers(ctx, "7", 42).Return(nil, down).Once()

	_, err := a.ReadChange(ctx)

	assert.Same(t, down, err)
}

// An answer on a finding's thread is among Panel's own replies there.
func TestPublish_AnAnswerOnAFindingsThreadNeitherClosesItNorAnswersItsReplies(t *testing.T) {
	said := "Yes.\n\n" + layout.KeptMarker("1.H4s+/A==") + "\n\n" + answeredQuestion
	thread := opened("d1", "f1", false, said)
	shown := visible{threads: map[string]gitlab.Discussion{"f1": thread}}

	assert.False(t, toldClosed(thread))
	assert.Len(t, shown.unanswered([]toAnswer{{id: "f1", to: "a reply's own name"}}), 1)
}
