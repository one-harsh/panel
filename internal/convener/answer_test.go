package convener

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/persona"
	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/rules/settings"
)

func asking() Question {
	return Question{Change: change, BaseRevision: base, Asked: review.Reply{By: "jo", Body: "/panel why name it?"}}
}

func TestAnswer_TheScoutAnswersUnderTheQuestionsOwnBudget(t *testing.T) {
	runner := NewMockRunner(t)
	var given persona.Assignment
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, a persona.Assignment, box persona.Toolbox) (persona.Result, error) {
			given = a
			_, refused := box.Run(ctx, "submit_answer", json.RawMessage(`{"text":"So it reads.","citations":[{"path":"app/orders.py","start_line":2,"end_line":3}],"may_change_verdict":false}`))
			assert.NoError(t, refused, "lines the diff shows count as read")
			return persona.Result{Finished: true}, nil
		}).Once()
	c := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000)
	c.budget.Question = settings.Question{TokenCap: 60_000, TimeLimit: 2 * time.Minute}

	answer, err := c.Answer(t.Context(), asking())

	require.NoError(t, err)
	assert.Equal(t, review.MessageAnswer{Text: "So it reads.", Citations: []review.CodeRef{{Path: "app/orders.py", StartLine: 2, EndLine: 3}}}, answer)
	assert.Equal(t, opening.AnswerTask, given.Task)
	assert.Equal(t, persona.Budget{Tokens: 60_000, Until: fixed.Add(2 * time.Minute)}, given.Budget)
}

func TestAnswer_TheScoutIsToldWhoResolvedTheThread(t *testing.T) {
	for by, want := range map[Resolver]string{
		"": "nobody has resolved", ResolverPerson: "someone other than the change's author has resolved",
		ResolverAuthor: "which the change's author has resolved", ResolverProgram: "a program has resolved",
	} {
		runner := NewMockRunner(t)
		var given persona.Assignment
		runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
			func(_ context.Context, a persona.Assignment, _ persona.Toolbox) (persona.Result, error) {
				given = a
				return persona.Result{Shortfall: "stopped"}, nil
			}).Once()
		question := asking()
		question.On = &AskedOn{Thread: Thread{Risk: "r1", ResolvedBy: by}}

		_, err := newConvener(t, runner, newReader(t, files(), changePatch()), 500_000).Answer(t.Context(), question)

		require.Error(t, err)
		assert.Contains(t, given.Opening[len(given.Opening)-1].Text, want)
	}
}

func TestAnswer_WhatKeepsTheScoutFromAnsweringIsSaid(t *testing.T) {
	c := newConvener(t, NewMockRunner(t), newReaderOf(t, files(), repository.Patch{}, nil), 500_000)
	_, err := c.Answer(t.Context(), asking())
	assert.Equal(t, &NotAnswered{Reason: "the change is empty"}, err)

	patch := patchTooLargeToPlan()
	_, err = newConvener(t, NewMockRunner(t), newReaderOf(t, files(), patch, patch.Hunks), 500_000).Answer(t.Context(), asking())
	assert.Equal(t, &NotAnswered{Reason: "the change is too large"}, err)

	runner := NewMockRunner(t)
	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{Shortfall: "its budget ran out before it finished", RanOut: true}, nil).Once()
	_, err = newConvener(t, runner, newReader(t, files(), changePatch()), 500_000).Answer(t.Context(), asking())
	assert.Equal(t, &NotAnswered{Reason: "its budget ran out before it finished"}, err)

	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{Shortfall: persona.RanOutOfTime, RanOut: true}, nil).Once()
	_, err = newConvener(t, runner, newReader(t, files(), changePatch()), 500_000).Answer(t.Context(), asking())
	assert.Equal(t, &NotAnswered{Reason: "it ran out of time"}, err)

	runner.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).Return(persona.Result{}, errors.New("cancelled")).Once()
	_, err = newConvener(t, runner, newReader(t, files(), changePatch()), 500_000).Answer(t.Context(), asking())
	assert.EqualError(t, err, "convener: cancelled")
}
