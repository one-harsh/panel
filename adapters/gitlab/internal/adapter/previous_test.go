package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/gitlab/internal/gitlab"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

var (
	jo       = gitlab.Account{ID: 12, Username: "jo"}
	reporter = gitlab.Account{ID: 13, Username: "kim"}
	bot      = gitlab.Account{ID: 14, Username: "project_7_bot"}
)

func TestReadPrevious_GivesEachFindingsThreadTheRepliesOnItAndWhoWroteThem(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().IsPerson(ctx, jo.ID).Return(true, nil).Once()
	host.EXPECT().Role(ctx, "7", jo.ID).Return(gitlab.Developer, nil).Once()
	host.EXPECT().IsPerson(ctx, reporter.ID).Return(true, nil).Once()
	host.EXPECT().Role(ctx, "7", reporter.ID).Return(gitlab.Developer-1, nil).Once()
	host.EXPECT().IsPerson(ctx, bot.ID).Return(false, nil).Once()
	drifts := opened("d1", "f1", false, "An answer to a question.")
	drifts.Answers = []gitlab.Answer{{ID: "31", By: ann, Body: "It rounds."}, {ID: "32", By: jo, Body: "Does it?"}, {By: reporter, Body: "No."}, {By: bot, Body: "Tests pass."}, {Body: "Gone."}}
	untested := opened("d2", "f2", false)
	untested.Answers = []gitlab.Answer{{By: jo, Body: "Agreed."}}
	edited := opened("d4", "f4", true)
	edited.Edited, edited.ResolvedBy, edited.Answers = true, jo, untested.Answers
	discussing(host, drifts, gitlab.Discussion{ID: "summary", Body: "# Blocked\n" + markerOf("k0"), Answers: untested.Answers}, untested, opened("d3", "f3", false), edited)

	got, err := a.ReadPrevious(ctx)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Thread{
		{Thread: "d1", Finding: ref("f1"), Replies: []surfacev1.Reply{
			{ID: "31", By: "ann", Role: surfacev1.RoleAuthor, Body: "It rounds."}, {ID: "32", By: "jo", Role: surfacev1.RoleWriter, Body: "Does it?"},
			{By: "kim", Role: surfacev1.RoleOther, Body: "No."}, {By: "project_7_bot", Role: surfacev1.RoleOther, Body: "Tests pass."},
			{Role: surfacev1.RoleOther, Body: "Gone."}}},
		{Thread: "d2", Finding: ref("f2"), Replies: []surfacev1.Reply{{By: "jo", Role: surfacev1.RoleWriter, Body: "Agreed."}}},
		{Thread: "d3", Finding: ref("f3")},
	}, got.Threads)
}

func TestReadPrevious_OnlyAPersonOtherThanTheAuthorCountsAsAPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		by   gitlab.Account
		want surfacev1.ThreadResolvedBy
	}{
		"nobody named":   {gitlab.Account{}, surfacev1.ThreadResolvedByProgram},
		"Panel":          {gitlab.Account{ID: panel, Username: "panel"}, surfacev1.ThreadResolvedByProgram},
		"a bot":          {bot, surfacev1.ThreadResolvedByProgram},
		"the author":     {ann, surfacev1.ThreadResolvedByAuthor},
		"anyone who may": {reporter, surfacev1.ThreadResolvedByPerson},
	} {
		t.Run(name, func(t *testing.T) {
			a, host := initialized(t)
			host.EXPECT().IsPerson(ctx, bot.ID).Return(false, nil).Maybe()
			host.EXPECT().IsPerson(ctx, reporter.ID).Return(true, nil).Maybe()
			host.EXPECT().Role(ctx, "7", reporter.ID).Return(gitlab.Planner, nil).Maybe()
			thread := opened("d1", "f1", true)
			thread.ResolvedBy = tc.by
			discussing(host, thread)

			got, err := a.ReadPrevious(ctx)

			require.NoError(t, err)
			want := surfacev1.Thread{Thread: "d1", Finding: ref("f1"), ResolvedBy: &tc.want}
			if tc.by.Username != "" {
				want.Resolver = &tc.by.Username
			}
			assert.Equal(t, []surfacev1.Thread{want}, got.Threads)
		})
	}
}

func TestReadPrevious_WhatGitLabWillNotGiveIsAnErrorNeverAThreadLeftOut(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().DiscussionsBy(ctx, "7", 42, panel).Return(nil, &surfacev1.NotThisAdapters{Message: "404"}).Once()
	_, err := a.ReadPrevious(ctx)
	assert.Equal(t, &surfacev1.CouldNotRead{Message: "404"}, err)

	replied, resolved := opened("d1", "f1", false), opened("d1", "f1", true)
	replied.Answers, resolved.ResolvedBy = []gitlab.Answer{{By: jo, Body: "No."}}, jo
	for _, thread := range []gitlab.Discussion{replied, resolved} {
		a, host = initialized(t)
		discussing(host, thread)
		host.EXPECT().IsPerson(ctx, jo.ID).Return(true, nil).Once()
		host.EXPECT().Role(ctx, "7", jo.ID).Return(0, down).Once()
		_, err = a.ReadPrevious(ctx)
		assert.Same(t, down, err)

		a, host = initialized(t)
		discussing(host, thread)
		host.EXPECT().IsPerson(ctx, jo.ID).Return(false, down).Once()
		_, err = a.ReadPrevious(ctx)
		assert.Same(t, down, err)
	}
}

func TestReadPrevious_OnlyTheRepliesOfAWriterTheTokenMayNotAskAboutAreLeftOut(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().IsPerson(ctx, jo.ID).Return(false, &surfacev1.NotPermitted{Message: "403"}).Once()
	thread := opened("d1", "f1", false)
	thread.Answers = []gitlab.Answer{{By: jo, Body: "Private."}, {By: ann, Body: "It rounds."}, {By: jo, Body: "Private again."}}
	discussing(host, thread)

	got, err := a.ReadPrevious(ctx)

	require.NoError(t, err)
	assert.Equal(t, []surfacev1.Thread{{Thread: "d1", Finding: ref("f1"), Replies: []surfacev1.Reply{
		{By: "ann", Role: surfacev1.RoleAuthor, Body: "It rounds."}}}}, got.Threads)
}

func TestReadPrevious_AResolverTheTokenMayNotAskAboutClosesNothing(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().IsPerson(ctx, jo.ID).Return(false, &surfacev1.NotPermitted{Message: "403"}).Once()
	thread := opened("d1", "f1", true)
	thread.ResolvedBy = jo
	discussing(host, thread)

	got, err := a.ReadPrevious(ctx)

	require.NoError(t, err)
	program := surfacev1.ThreadResolvedByProgram
	assert.Equal(t, []surfacev1.Thread{{Thread: "d1", Finding: ref("f1"), ResolvedBy: &program, Resolver: &jo.Username}}, got.Threads)
}

func TestReadPrevious_GivesEachRisksThreadItsRiskAndWhoResolvedIt(t *testing.T) {
	a, host := initialized(t)
	host.EXPECT().IsPerson(ctx, jo.ID).Return(true, nil).Once()
	host.EXPECT().Role(ctx, "7", jo.ID).Return(gitlab.Developer, nil).Once()
	byAuthor, byPerson, open := riskThread("d1", "k0", "r1", true), riskThread("d2", "k0", "r2", true), riskThread("d3", "k0", "r3", false)
	byAuthor.ResolvedBy, byPerson.ResolvedBy = ann, jo
	open.Answers = []gitlab.Answer{{By: jo, Body: "Staff may refund."}}
	open.Replies = []string{"**Still a risk**.\n\n" + layout.AnsweredMarker("first") + "\n" + layout.RiskMarker("r3")}
	discussing(host, byAuthor, byPerson, open)

	got, err := a.ReadPrevious(ctx)

	require.NoError(t, err)
	author, person := surfacev1.ThreadResolvedByAuthor, surfacev1.ThreadResolvedByPerson
	assert.Equal(t, []surfacev1.Thread{
		{Thread: "d1", Risk: ref("r1"), ResolvedBy: &author, Resolver: ref("ann")},
		{Thread: "d2", Risk: ref("r2"), ResolvedBy: &person, Resolver: ref("jo")},
		{Thread: "d3", Risk: ref("r3"), Replies: []surfacev1.Reply{{By: "jo", Role: surfacev1.RoleWriter, Body: "Staff may refund."}}, Answered: []string{"first"}},
	}, got.Threads)
}

func ref(id string) *string { return &id }
