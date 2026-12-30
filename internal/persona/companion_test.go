package persona

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/companion"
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
		if call.Method == "start" {
			var start companion.Assignment
			require.NoError(t, json.Unmarshal(call.Params, &start))
			assert.Equal(t, "specialist", start.Persona)
		}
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

func recording(t *testing.T, f *fixture, conn Conn) (Result, []Entry) {
	t.Helper()
	transcript := NewMockTranscript(t)
	var entries []Entry
	transcript.EXPECT().Record(mock.Anything).RunAndReturn(func(entry Entry) error {
		entries = append(entries, entry)
		return nil
	})
	result, err := Companion{Logger: logging.Nop(), Transcript: transcript}.Exchange(t.Context(), conn, assignment(), f.box)
	require.NoError(t, err)
	require.True(t, result.Finished)
	return result, entries
}

// What each entry is, in order, with no content.
func outline(entries []Entry) []Entry {
	var outlined []Entry
	for _, entry := range entries {
		outlined = append(outlined, Entry{Event: entry.Event, Turn: entry.Turn, Stop: entry.Stop})
	}
	return outlined
}

func TestCompanion_RecordsTheVisibleExchangeByInference(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("contents", nil).Once()
	f.finishes()
	conn, _ := companionReplying(t, nil, `{"Instructions":"extra instructions"}`,
		`{"Summary":"summary"}`, `{"Text":"reading"}`, callRead, used500, callFinish, used1500)
	result, entries := recording(t, f, conn)

	require.Equal(t, []Entry{
		{Event: EventStart},
		{Event: EventSent, Turn: 1}, {Event: EventReceived, Turn: 1, Stop: inference.StopToolCalls},
		{Event: EventSent, Turn: 2}, {Event: EventReceived, Turn: 2, Stop: inference.StopToolCalls},
		{Event: EventSent, Turn: 3},
		{Event: EventEnd},
	}, outline(entries))
	assert.Equal(t, "charter\n\nextra instructions", entries[0].Charter)
	assert.Equal(t, assignment().Task, entries[1].Blocks[0].Text)
	assert.Equal(t, []Block{
		{Kind: inference.BlockReasoning, Text: "summary"},
		{Kind: inference.BlockText, Text: "reading"},
		{Kind: inference.BlockToolCall, CallID: "r", Tool: "read_file", Input: json.RawMessage(`{}`)},
	}, entries[2].Blocks)
	assert.Equal(t, []Block{{Kind: inference.BlockToolResult, CallID: "r", Text: "contents"}}, entries[3].Blocks)
	assert.Equal(t, &Usage{InputTokens: 900, CachedTokens: 4000, OutputTokens: 100}, entries[4].Usage)
	assert.Equal(t, "Finished.", entries[5].Blocks[0].Text)
	assert.Equal(t, usageOf(result.Usage), entries[6].Usage)
	assert.True(t, entries[6].Finished)
}

func TestCompanion_ALateUsageReportLosesNoneOfTheReplyThatHasBegun(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("contents", nil).Once()
	f.finishes()
	conn, _ := companionReplying(t, nil, callRead, `{"Text":"the next reply"}`, used500, callFinish, used1500)

	_, entries := recording(t, f, conn)

	require.Len(t, entries, 7)
	assert.Equal(t, []Block{
		{Kind: inference.BlockToolCall, CallID: "r", Tool: "read_file", Input: json.RawMessage(`{}`)},
		{Kind: inference.BlockText, Text: "the next reply"},
	}, entries[2].Blocks)
	assert.Equal(t, "contents", entries[3].Blocks[0].Text)
	assert.Equal(t, "finish", entries[4].Blocks[0].Tool)
}

func TestCompanion_EachUsageReportIsATurnEvenWithNoReplyBetween(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	conn, _ := companionReplying(t, nil, used500, used1500, callFinish, `{"Usage":{"InputTokens":1400,"CachedTokens":9000,"OutputTokens":300}}`)

	result, entries := recording(t, f, conn)

	require.Len(t, entries, 7)
	received := entries[2:5]
	for i, entry := range received {
		assert.Equal(t, EventReceived, entry.Event)
		assert.Equal(t, i+1, entry.Turn)
	}
	assert.Equal(t, &Usage{InputTokens: 900, CachedTokens: 4000, OutputTokens: 100}, received[1].Usage)
	assert.Equal(t, result.Turns, received[2].Turn)
}

func TestCompanion_AnInterruptedReplyKeepsItsCallsWithoutInventingUsage(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	conn, _ := companionReplying(t, errors.New("gone"), callFinish)
	_, entries := recording(t, f, conn)

	require.Len(t, entries, 5)
	assert.Equal(t, "finish", entries[2].Blocks[0].Tool)
	assert.Nil(t, entries[2].Usage)
	assert.Equal(t, "Finished.", entries[3].Blocks[0].Text)
	assert.True(t, entries[4].Finished)
}

func TestCompanion_GrantsPayTheExcessBeforeReadsResume(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.finishes()
	a, pool := pooled(t, 1000)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 200})).Once()
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	pool.EXPECT().Return(400).Once()
	conn, given := companionReplying(t, nil, used1500, callRead, callFinish,
		`{"Usage":{"InputTokens":1500,"CachedTokens":9000,"OutputTokens":300}}`)

	result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)

	require.NoError(t, err)
	assert.True(t, result.Finished)
	assert.False(t, result.RanOut)
	require.Len(t, given(), 2)
	assert.Equal(t, "read", given()[0].Content)
}

func TestCompanion_AFinishedSpecialistNeverWaitsForAGrant(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	a, _ := pooled(t, 1000)
	conn, given := companionReplying(t, nil, used1500, callFinish, used1500)

	result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)

	require.NoError(t, err)
	assert.True(t, result.Finished)
	require.Len(t, given(), 1)
	assert.Equal(t, "Finished.", given()[0].Content)
}

func TestCompanion_TheReviewDeadlineEndsAWaitForBudget(t *testing.T) {
	f := newFixture(t)
	a, pool := pooled(t, 1000)
	a.Budget.Until = time.Now().Add(100 * time.Millisecond)
	pool.EXPECT().Wait(mock.Anything).Return(make(chan Grant)).Once()
	conn, given := companionReplying(t, nil, used1500, callRead, turnOver)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	result, err := Companion{Logger: logging.Nop()}.Exchange(ctx, conn, a, f.box)

	require.NoError(t, err)
	assert.True(t, result.RanOut)
	assert.Equal(t, ranOutOfTime, result.Shortfall)
	require.Len(t, given(), 1)
	assert.Contains(t, given()[0].Content, "your time is spent")
}

func TestCompanion_TheDeadlineTakesPrecedenceWithoutAPool(t *testing.T) {
	conn, _ := companionReplying(t, nil, used1500, turnOver)
	result := examining(t, newFixture(t), conn, Budget{Tokens: 1000, Until: time.Now().Add(-time.Second)})

	assert.True(t, result.RanOut)
	assert.Equal(t, ranOutOfTime, result.Shortfall)
}

func TestCompanion_AnEmptyPoolLeavesOnlyDeclarations(t *testing.T) {
	f := newFixture(t)
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil).Once()
	a, pool := pooled(t, 1000)
	pool.EXPECT().Wait(mock.Anything).Return(noGrant()).Once()
	conn, given := companionReplying(t, nil, used1500, callRead, callRecord, callRead, turnOver)

	result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)

	require.NoError(t, err)
	assert.True(t, result.RanOut)
	assert.Equal(t, "its budget ran out before it finished", result.Shortfall)
	require.Len(t, given(), 3)
	assert.Contains(t, given()[0].Content, "your budget is spent")
	assert.Equal(t, inference.ToolResult{CallID: "d", Content: "Recorded."}, given()[1])
	assert.Contains(t, given()[2].Content, "your budget is spent")
}

func TestCompanion_FinishingEndsTheRunWithItsUsage(t *testing.T) {
	f := newFixture(t)
	f.finishes()
	conn, _ := companionReplying(t, nil, used500, callFinish, used1500)

	result := examining(t, f, conn, Budget{Tokens: 1000})

	assert.Equal(t, Result{Finished: true, Turns: 2, Usage: inference.Usage{InputTokens: 1300, CachedTokens: 9000, OutputTokens: 200}}, result)
}

func TestCompanion_NothingRunsAfterFinishOrReturnsAnUnconfirmedBalance(t *testing.T) {
	for name, replies := range map[string][]string{
		"late read with budget left": {used500, callFinish, callRead},
		"late read after exhaustion": {used1500, callFinish, callRead},
		"end":                        {used500, callFinish, turnOver},
		"failure":                    {used500, callFinish},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.finishes()
			a, _ := pooled(t, 1000)
			conn, given := companionReplying(t, errors.New("gone"), replies...)

			result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)

			require.NoError(t, err)
			assert.True(t, result.Finished)
			require.Len(t, given(), 1)
			assert.Equal(t, "f", given()[0].CallID)
		})
	}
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

func TestCompanion_DeclaringWithoutReadingCanExhaustTheClosingTurns(t *testing.T) {
	f := newFixture(t)
	a, _ := pooled(t, 1000)
	// Each declaration precedes its usage report. The fourth report stops
	// the run before the next read can ask for a grant.
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil).Times(closingTurns + 1)
	replies := []string{used1500}
	for range closingTurns + 1 {
		replies = append(replies, callRecord, used1500)
	}
	conn, given := companionReplying(t, nil, append(replies, callRead)...)

	result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)

	require.NoError(t, err)
	assert.Len(t, given(), closingTurns+1)
	assert.False(t, result.Finished)
	assert.Equal(t, "its budget ran out before it finished", result.Shortfall)
}

func TestCompanion_AGrantResetsTheClosingCount(t *testing.T) {
	f := newFixture(t)
	a, pool := pooled(t, 1000)
	pool.EXPECT().Wait(mock.Anything).Return(granting(Grant{Tokens: 1000})).Once()
	f.box.EXPECT().Run(mock.Anything, "read_file", mock.Anything).Return("read", nil).Once()
	f.box.EXPECT().Run(mock.Anything, "record_finding", mock.Anything).Return("Recorded.", nil).Times(closingTurns + 2)

	// One closing report precedes the grant. The read spends the restored
	// allowance, so the next exhaustion starts a fresh closing count.
	const used2000 = `{"Usage":{"InputTokens":1800,"CachedTokens":9000,"OutputTokens":200}}`
	replies := []string{used1500, callRecord, used1500, callRead, used2000}
	for range closingTurns + 1 {
		replies = append(replies, callRecord, used2000)
	}
	conn, given := companionReplying(t, nil, replies...)

	result, err := Companion{Logger: logging.Nop()}.Exchange(t.Context(), conn, a, f.box)

	require.NoError(t, err)
	assert.Len(t, given(), closingTurns+3)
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

func TestCompanion_ACancelledReviewIsAnErrorAndItsTranscriptHasNoEnd(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	conn := NewMockConn(t)
	conn.EXPECT().RoundTrip(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *jsonrpc.Call) (json.RawMessage, error) {
		cancel()
		return nil, errors.New("gone")
	}).Once()
	transcript := NewMockTranscript(t)
	var events []Event
	transcript.EXPECT().Record(mock.Anything).RunAndReturn(func(entry Entry) error {
		events = append(events, entry.Event)
		return nil
	})

	_, err := Companion{Logger: logging.Nop(), Transcript: transcript}.Exchange(ctx, conn, assignment(), newFixture(t).box)

	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []Event{EventStart, EventSent}, events)
}

// A shortfall is published, and the artifact names no provider.
func TestCompanion_ACompanionsReasonStaysOutOfTheShortfall(t *testing.T) {
	conn, _ := companionReplying(t, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Codex: sign in again"})

	result := examining(t, newFixture(t), conn, Budget{Tokens: 1000})

	assert.False(t, result.Finished)
	assert.Equal(t, "its companion stopped", result.Shortfall)
}

// The companion is another program, so Panel's keys must not reach it.
func TestCompanion_IsGivenNoneOfPanelsEnvironmentButHomeAndPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PANEL_MODEL_KEY", "a-key")
	program := filepath.Join(home, "companion")
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nenv > \"$HOME/seen\"\n"), 0o700))

	_, err := Companion{Command: program, Logger: logging.Nop()}.Run(t.Context(), assignment(), newFixture(t).box)

	require.NoError(t, err)
	seen, err := os.ReadFile(filepath.Join(home, "seen"))
	require.NoError(t, err)
	assert.Contains(t, string(seen), "HOME="+home+"\n")
	assert.Contains(t, string(seen), "PATH="+os.Getenv("PATH")+"\n")
	assert.NotContains(t, string(seen), "PANEL_MODEL_KEY")
}

func TestCompanion_EveryOtherEndIsAShortfallThatSaysWhy(t *testing.T) {
	for name, tc := range map[string]struct {
		replies []string
		says    string
	}{
		"an event of two kinds":      {[]string{`{"End":true,"Usage":{}}`}, "an invalid event"},
		"an event of none":           {[]string{`{}`}, "an invalid event"},
		"a call with no id":          {[]string{`{"Call":{"Name":"read_file"}}`}, "an invalid event"},
		"usage that went backwards":  {[]string{used1500, used500}, "went backwards"},
		"a turn that never finished": {[]string{used500, turnOver}, "without finishing"},
		"no usage":                   {[]string{turnOver}, "no usage"},
	} {
		t.Run(name, func(t *testing.T) {
			conn, _ := companionReplying(t, nil, tc.replies...)

			result := examining(t, newFixture(t), conn, Budget{Tokens: 1_000_000})

			assert.False(t, result.Finished)
			assert.False(t, result.RanOut)
			assert.Contains(t, result.Shortfall, tc.says)
		})
	}
}
