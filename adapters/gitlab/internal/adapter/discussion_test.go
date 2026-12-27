package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func commented(id string, by gitlab.Account, internal bool) gitlab.Comment {
	return gitlab.Comment{Comment: surfacev1.Comment{ID: id, Author: by.Username, Body: "body of " + id}, By: by, Internal: internal}
}

func TestReadChange_CommentsAreEveryonesButPanelsAndInternalOnesOnlyWhenTheOperatorSaysSo(t *testing.T) {
	for _, taken := range []bool{false, true} {
		a, host := initializedAs(t, gitlab.Planner-1, Options{IncludeConfidential: taken})
		host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
		host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
		host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{
			commented("own", gitlab.Account{ID: panel}, false), commented("author", ann, false), commented("writer", jo, false),
			commented("bot", bot, false), commented("private", jo, true)}, nil).Once()
		host.EXPECT().IsPerson(ctx, jo.ID).Return(true, nil).Once()
		host.EXPECT().Role(ctx, "7", jo.ID).Return(gitlab.Developer, nil).Once()
		host.EXPECT().IsPerson(ctx, bot.ID).Return(false, nil).Once()

		got, err := a.ReadChange(ctx)

		require.NoError(t, err)
		roles := map[string]surfacev1.Role{}
		for _, comment := range got.Discussion {
			roles[comment.ID] = comment.Role
		}
		want := map[string]surfacev1.Role{"author": surfacev1.RoleAuthor, "writer": surfacev1.RoleWriter, "bot": surfacev1.RoleOther}
		if taken {
			want["private"] = surfacev1.RoleWriter
		}
		assert.Equal(t, want, roles)
	}
}

func TestReadChange_CommentsThatCouldNotBeReadAreAFailedReadNeverNone(t *testing.T) {
	a, host := initializedAs(t, gitlab.Planner-1, Options{})
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Twice()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Twice()
	host.EXPECT().Comments(ctx, "7", 42, head).Return(nil, &surfacev1.NotThisAdapters{Message: "404"}).Once()
	_, err := a.ReadChange(ctx)
	assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, err)

	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{commented("writer", jo, false)}, nil).Once()
	host.EXPECT().IsPerson(ctx, jo.ID).Return(false, down).Once()
	_, err = a.ReadChange(ctx)
	assert.Same(t, down, err)
}

func TestReadChange_OnlyTheCommentsOfAWriterTheTokenMayNotAskAboutAreLeftOut(t *testing.T) {
	a, host := initializedAs(t, gitlab.Planner-1, Options{})
	host.EXPECT().MergeRequest(ctx, "7", 42).Return(mr, nil).Once()
	host.EXPECT().MergeBase(ctx, "7", "main", head).Return(mergeBase, nil).Once()
	host.EXPECT().Comments(ctx, "7", 42, head).Return([]gitlab.Comment{
		commented("private", jo, false), commented("author", ann, false), commented("private again", jo, false)}, nil).Once()
	host.EXPECT().IsPerson(ctx, jo.ID).Return(false, &surfacev1.NotPermitted{Message: "403"}).Once()

	got, err := a.ReadChange(ctx)

	require.NoError(t, err)
	require.Len(t, got.Discussion, 1)
	assert.Equal(t, "author", got.Discussion[0].ID)
}
