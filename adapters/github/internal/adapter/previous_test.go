package adapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/adapters/github/internal/github"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func TestReadPrevious_GivesEachFindingsThreadAndWhoResolvedIt(t *testing.T) {
	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{
		{ID: "PRRC_1", Body: "Drifts." + threadMarkerOf("f1")},
		{ID: "PRRC_2", Body: "Untested." + threadMarkerOf("f2")},
		{ID: "PRRC_3", Body: "Slow." + threadMarkerOf("f3")},
		{ID: "PRRC_4", Body: "A comment that holds no finding."},
	}, nil).Once()
	host.EXPECT().Resolutions(ctx, pr).Return(map[string]github.Resolution{
		"PRRC_1": {By: surfacev1.ThreadResolvedByPerson, Login: "reviewer"},
		"PRRC_2": {By: surfacev1.ThreadResolvedByProgram},
	}, nil).Once()

	got, err := a.ReadPrevious(ctx)

	require.NoError(t, err)
	person, program, name := surfacev1.ThreadResolvedByPerson, surfacev1.ThreadResolvedByProgram, "reviewer"
	assert.Equal(t, []surfacev1.Thread{
		{Thread: "PRRC_1", Finding: "f1", ResolvedBy: &person, Resolver: &name},
		{Thread: "PRRC_2", Finding: "f2", ResolvedBy: &program},
		{Thread: "PRRC_3", Finding: "f3"},
	}, got.Threads)
}

func TestReadPrevious_WhatGitHubWillNotGiveIsAnErrorNeverAThreadLeftOut(t *testing.T) {
	down := &surfacev1.CouldNotRead{Message: "502", Retryable: true}
	a, host := initialized(t, github.Access{})
	host.EXPECT().PullRequest(ctx, 42).Return(pr, nil).Once()
	host.EXPECT().OwnThreads(ctx, 42).Return([]github.Thread{{ID: "PRRC_1", Body: threadMarkerOf("f1")}}, nil).Once()
	host.EXPECT().Resolutions(ctx, pr).Return(nil, down).Once()

	_, err := a.ReadPrevious(ctx)

	assert.ErrorIs(t, err, down)
}
