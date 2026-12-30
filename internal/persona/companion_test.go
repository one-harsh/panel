package persona

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/protocol/jsonrpc"
)

const (
	callRead   = `{"Call":{"ID":"r","Name":"read_file","Input":{}}}`
	callRecord = `{"Call":{"ID":"d","Name":"record_finding","Input":{}}}`
	callFinish = `{"Call":{"ID":"f","Name":"finish","Input":{}}}`
	used500    = `{"Usage":{"InputTokens":400,"CachedTokens":5000,"OutputTokens":100}}`
	used1500   = `{"Usage":{"InputTokens":1300,"CachedTokens":9000,"OutputTokens":200}}`
	turnOver   = `{"End":true}`
)

// Each reply answers one request. Any failure comes after the last of them.
func companionReplying(t *testing.T, failure error, replies ...string) (conn *MockConn, results func() []inference.ToolResult) {
	conn = NewMockConn(t)
	var given []inference.ToolResult
	asked := 0
	conn.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
		var result inference.ToolResult
		if call.Method == "next" && json.Unmarshal(call.Params, &result) == nil && result.CallID != "" {
			given = append(given, result)
		}
		asked++
		if asked > len(replies) {
			require.Error(t, failure, "asked for more than the companion was given to say")
			return nil, failure
		}
		return json.RawMessage(replies[asked-1]), nil
	})
	return conn, func() []inference.ToolResult { return given }
}

func examining(t *testing.T, f *fixture, conn Conn, budget Budget) Result {
	t.Helper()
	a := assignment()
	a.Budget = budget
	result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)
	require.NoError(t, err)
	return result
}

func TestCompanion_FinishingEndsTheRunWithItsUsage(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	conn, _ := companionReplying(t, nil, used500, callFinish, used1500)

	result := examining(t, f, conn, Budget{Tokens: 1000})

	assert.Equal(t, Result{Finished: true, Turns: 2, Usage: inference.Usage{InputTokens: 1300, CachedTokens: 9000, OutputTokens: 200}}, result)
}

func TestCompanion_WhatWasFinishedStandsWhenTheCompanionStopsAfterwards(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	conn, _ := companionReplying(t, errors.New("gone"), used500, callFinish)

	result := examining(t, f, conn, Budget{Tokens: 1000})

	assert.True(t, result.Finished)
	assert.Empty(t, result.Shortfall)
}

func TestCompanion_ASpentAllowanceRefusesReadsAndStillTakesDeclarations(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil).Once()
	conn, given := companionReplying(t, nil, used1500, callRead, callRecord, turnOver)

	result := examining(t, f, conn, Budget{Tokens: 1000})

	require.Len(t, given(), 2)
	assert.True(t, given()[0].IsError)
	assert.Contains(t, given()[0].Content, "your budget is spent")
	assert.Equal(t, inference.ToolResult{CallID: "d", Content: "Recorded."}, given()[1])
	assert.True(t, result.RanOut)
	assert.False(t, result.Finished)
	assert.Equal(t, "its budget ran out before it finished", result.Shortfall)
}

func TestCompanion_ASpentAllowanceLeavesOnlyTheClosingTurns(t *testing.T) {
	f := newFixture(t)
	replies := []string{used1500}
	for range closingTurns + 1 {
		replies = append(replies, callRead, used1500)
	}
	conn, given := companionReplying(t, nil, replies...)

	result := examining(t, f, conn, Budget{Tokens: 1000})

	assert.Len(t, given(), closingTurns+1)
	assert.True(t, result.RanOut)
	assert.Equal(t, "its budget ran out before it finished", result.Shortfall)
}

func TestCompanion_ASilentCompanionIsStoppedWhenTheClosingTimeIsUp(t *testing.T) {
	conn := NewMockConn(t)
	conn.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *jsonrpc.Call) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}).Once()

	result := examining(t, newFixture(t), conn, Budget{Tokens: 1000, Until: time.Now().Add(50*time.Millisecond - companionClosing)})

	assert.True(t, result.RanOut)
	assert.False(t, result.Finished)
	assert.Equal(t, ranOutOfTime, result.Shortfall)
}

func TestCompanion_ACancelledReviewIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	conn := NewMockConn(t)
	conn.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *jsonrpc.Call) (json.RawMessage, error) {
		cancel()
		return nil, errors.New("gone")
	}).Once()

	_, err := Companion{Logger: logging.Nop()}.Exchange(ctx, conn, assignment(), newFixture(t).box)

	assert.ErrorIs(t, err, context.Canceled)
}

func TestCompanion_EveryOtherEndIsAShortfallThatSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		failure error
		replies []string
		says    string
	}{
		"it stopped":                 {&jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Codex: sign in again"}, nil, "Codex: sign in again"},
		"an event of two kinds":      {nil, []string{`{"End":true,"Usage":{}}`}, "an invalid event"},
		"an event of none":           {nil, []string{`{}`}, "an invalid event"},
		"a call with no id":          {nil, []string{`{"Call":{"Name":"read_file"}}`}, "an invalid event"},
		"usage that went backwards":  {nil, []string{used1500, used500}, "went backwards"},
		"a turn that never finished": {nil, []string{used500, turnOver}, "without finishing"},
		"no usage":                   {nil, []string{turnOver}, "no usage"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, _ := companionReplying(t, tc.failure, tc.replies...)

			result := examining(t, newFixture(t), conn, Budget{Tokens: 1_000_000})

			assert.False(t, result.Finished)
			assert.False(t, result.RanOut)
			assert.Contains(t, result.Shortfall, tc.says)
		})
	}
}
