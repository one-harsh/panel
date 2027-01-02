package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	"github.com/one-harsh/panel/adapters/internal/layout"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestReadPrevious_GivesEachThreadTheRepliesOnItAndWhoResolvedIt(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	author, jo := github.Account{ID: 7, Login: "ann"}, github.Account{ID: 8, Login: "jo"}
	host.EXPECT().Role(ctx, pr, author).Return(surfacev1.RoleAuthor, nil).Once()
	host.EXPECT().Role(ctx, pr, jo).Return(surfacev1.RoleWriter, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{
		{ID: "PRRC_1", Body: "Drifts." + layout.ThreadMarker("f1"), Answers: []github.Answer{{ID: "PRRC_7", By: author, Body: "It rounds."}, {ID: "PRRC_8", By: jo, Body: "Does it?"}}},
		{ID: "PRRC_2", Body: "Untested." + layout.ThreadMarker("f2"), Answers: []github.Answer{{By: jo, Body: "Agreed."}}},
		{ID: "PRRC_3", Body: "Slow." + layout.ThreadMarker("f3"), Replies: []string{"**Accepted**." + closedMarker}},
		{ID: "PRRC_4", Body: "A comment that holds no finding."},
		{ID: "PRRC_6", Body: "Leaks." + layout.ThreadMarker("f4"), Edited: true, Answers: []github.Answer{{By: jo, Body: "Not a leak."}}},
		{ID: "PRRC_5", Body: "Drops totals." + layout.RiskMarker("r1"), Answers: []github.Answer{{By: jo, Body: "Kept in the ledger."}},
			Replies: []string{"**Reopened**." + markerOf("k0"), "**Still a risk**." + layout.AnsweredMarker("first")}},
	}, nil).Once()
	host.EXPECT().Resolutions(ctx, pr).Return(map[string]github.Resolution{
		"PRRC_1": {By: surfacev1.ThreadResolvedByPerson, Login: "reviewer"},
		"PRRC_2": {By: surfacev1.ThreadResolvedByProgram},
		"PRRC_5": {By: surfacev1.ThreadResolvedByPerson, Login: "reviewer"},
		"PRRC_6": {By: surfacev1.ThreadResolvedByPerson, Login: "reviewer"},
	}, nil).Once()

	got, err := a.ReadPrevious(ctx)

	require.NoError(t, err)
	f1, f2, f3, r1 := "f1", "f2", "f3", "r1"
	person, program, name := surfacev1.ThreadResolvedByPerson, surfacev1.ThreadResolvedByProgram, "reviewer"
	assert.Equal(t, []surfacev1.Thread{
		{Thread: "PRRC_1", Finding: &f1, ResolvedBy: &person, Resolver: &name,
			Replies: []surfacev1.Reply{{ID: "PRRC_7", By: "ann", Role: surfacev1.RoleAuthor, Body: "It rounds."}, {ID: "PRRC_8", By: "jo", Role: surfacev1.RoleWriter, Body: "Does it?"}}},
		{Thread: "PRRC_2", Finding: &f2, ResolvedBy: &program, Replies: []surfacev1.Reply{{By: "jo", Role: surfacev1.RoleWriter, Body: "Agreed."}}},
		{Thread: "PRRC_3", Finding: &f3},
		{Thread: "PRRC_5", Risk: &r1, ResolvedBy: &person, Resolver: &name, Replies: []surfacev1.Reply{{By: "jo", Role: surfacev1.RoleWriter, Body: "Kept in the ledger."}}, Answered: []string{"first"}},
	}, got.Threads)
}

func TestReadPrevious_WhatGitHubWillNotGiveIsAnErrorNeverAThreadLeftOut(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "502", Retryable: true}
	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{{ID: "PRRC_1", Body: layout.ThreadMarker("f1")}}, nil).Once()
	host.EXPECT().Resolutions(ctx, pr).Return(nil, down).Once()

	_, err := a.ReadPrevious(ctx)

	assert.ErrorIs(t, err, down)
}

func TestReadPrevious_AWriterGitHubWillNotPlaceIsAnError(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "502", Retryable: true}
	a, host := initialized(t, github.Access{})
	jo := github.Account{ID: 8, Login: "jo"}
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{{ID: "PRRC_1", Body: layout.ThreadMarker("f1"), Answers: []github.Answer{{By: jo, Body: "No."}}}}, nil).Once()
	host.EXPECT().Resolutions(ctx, pr).Return(nil, nil).Once()
	host.EXPECT().Role(ctx, pr, jo).Return("", down).Once()

	_, err := a.ReadPrevious(ctx)

	assert.ErrorIs(t, err, down)
}
