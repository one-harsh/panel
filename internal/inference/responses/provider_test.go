package responses

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	openai "github.com/openai/openai-go/v4"
	sdk "github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/logging"
)

const reasoningItem = `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"weighing it"},{"type":"summary_text","text":"and more"}],"encrypted_content":"opaque-1"}`

const answered = `{
	"id": "resp_1", "object": "response", "status": "completed",
	"output": [
		` + reasoningItem + `,
		{"type": "message", "id": "msg_1", "role": "assistant", "status": "completed", "content": [{"type": "output_text", "text": "I will read it.", "annotations": []}]},
		{"type": "function_call", "id": "fc_1", "call_id": "call-1", "name": "read_file", "arguments": "{\"path\":\"a.go\"}"}
	],
	"usage": {"input_tokens": 4312, "input_tokens_details": {"cached_tokens": 4000, "cache_write_tokens": 300}, "output_tokens": 25}
}`

func answer(t *testing.T, wire string) *sdk.Response {
	t.Helper()
	var decoded sdk.Response
	require.NoError(t, json.Unmarshal([]byte(wire), &decoded))
	return &decoded
}

// One field of the request as it goes on the wire.
func field(t *testing.T, params sdk.ResponseNewParams, name string) string {
	t.Helper()
	encoded, err := json.Marshal(params)
	require.NoError(t, err)
	var decoded map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	return string(decoded[name])
}

func completeWith(t *testing.T, options Options, request inference.Request, given *sdk.Response) (inference.Response, sdk.ResponseNewParams) {
	t.Helper()
	sender := NewMockSender(t)
	var sent sdk.ResponseNewParams
	sender.EXPECT().Send(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params sdk.ResponseNewParams) { sent = params }).
		Return(given, nil)

	response, err := New(sender, options, logging.Nop()).Complete(t.Context(), request)

	require.NoError(t, err)
	return response, sent
}

func complete(t *testing.T, request inference.Request, given *sdk.Response) (inference.Response, sdk.ResponseNewParams) {
	t.Helper()
	return completeWith(t, Options{}, request, given)
}

var instructions = instruction.Of("You are a Specialist.")

const charter = `{"role":"developer","content":[{"text":"You are a Specialist.","type":"input_text"}]}`

func text(role inference.Role, text string) inference.Message {
	return inference.Message{Role: role, Content: []inference.Block{{Kind: inference.BlockText, Text: text}}}
}

// Reviewed material goes in the opening, so it reaches the model as part of a
// user message and never where the model takes its instructions.
func TestComplete_SendsTheCharterFirstAndTheOpeningAtTheStartOfTheFirstUserMessage(t *testing.T) {
	request := inference.Request{
		Model:        "some-model",
		Instructions: instructions,
		Opening: []inference.Segment{
			{Text: "what every persona in the review reads", Shared: true},
			{Text: "what a partition's personas read", Shared: true},
			{Text: "one persona's assignment"},
		},
		Messages: []inference.Message{text(inference.RoleUser, "begin")},
	}

	_, sent := complete(t, request, answer(t, answered))

	assert.JSONEq(t, `[`+charter+`, {"role": "user", "content": [
		{"type": "input_text", "text": "what every persona in the review reads", "prompt_cache_breakpoint": {"mode": "explicit"}},
		{"type": "input_text", "text": "what a partition's personas read", "prompt_cache_breakpoint": {"mode": "explicit"}},
		{"type": "input_text", "text": "one persona's assignment"},
		{"type": "input_text", "text": "begin"}
	]}]`, field(t, sent, "input"))
	assert.JSONEq(t, `"some-model"`, field(t, sent, "model"))
	assert.Empty(t, field(t, sent, "instructions"))
}

func TestComplete_AnOpeningWithNothingAfterItIsTheFirstUserMessageOnItsOwn(t *testing.T) {
	request := inference.Request{Instructions: instructions, Model: "m", Opening: []inference.Segment{{Text: "shared material", Shared: true}}}

	_, sent := complete(t, request, answer(t, answered))

	assert.JSONEq(t, `[`+charter+`, {"role": "user", "content": [
		{"type": "input_text", "text": "shared material", "prompt_cache_breakpoint": {"mode": "explicit"}}
	]}]`, field(t, sent, "input"))
}

// Panel sends each persona's reasoning back itself, so the endpoint keeps
// nothing of a review, and Panel alone says where reuse ends.
func TestComplete_AsksTheEndpointToKeepNothingAndToReturnReasoningWhole(t *testing.T) {
	_, sent := complete(t, inference.Request{Instructions: instructions, Model: "m"}, answer(t, answered))

	assert.Equal(t, "false", field(t, sent, "store"))
	assert.JSONEq(t, `["reasoning.encrypted_content"]`, field(t, sent, "include"))
	assert.JSONEq(t, `"explicit"`, member(t, field(t, sent, "prompt_cache_options"), "mode"))
	assert.Empty(t, field(t, sent, "service_tier"))
	assert.Empty(t, field(t, sent, "safety_identifier"))
}

func member(t *testing.T, object, name string) string {
	t.Helper()
	var decoded map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(object), &decoded))
	return string(decoded[name])
}

// The endpoint writes no more than four marks.
func TestComplete_TheOpeningsMarksAndTheConversationsTogetherStayWithinFour(t *testing.T) {
	request := inference.Request{
		Instructions: instructions,
		Model:        "m",
		Opening:      []inference.Segment{{Text: "review", Shared: true}, {Text: "partition", Shared: true}, {Text: "assignment"}},
		Messages: []inference.Message{
			text(inference.RoleUser, "begin"), text(inference.RoleAssistant, "reading"), text(inference.RoleUser, "go on"),
		},
		Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}

	_, sent := complete(t, request, answer(t, answered))

	assert.Equal(t, 4, strings.Count(field(t, sent, "input"), `"prompt_cache_breakpoint"`))
}

func TestComplete_ARequestWithoutInstructionsIsRefused(t *testing.T) {
	for name, given := range map[string]instruction.Text{
		"none":  {},
		"blank": instruction.Of(" \n"),
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			request := inference.Request{Model: "m", Instructions: given, Opening: []inference.Segment{{Text: "shared material", Shared: true}}}

			_, err := New(sender, Options{}, logging.Nop()).Complete(t.Context(), request)

			assert.ErrorContains(t, err, "instructions")
		})
	}
}

func TestComplete_ARequestItCannotBuildIsRefused(t *testing.T) {
	shared := inference.Segment{Text: "shared", Shared: true}
	cases := map[string]struct {
		request inference.Request
		want    string
	}{
		"an opening ahead of an assistant message": {
			inference.Request{Opening: []inference.Segment{{Text: "material"}}, Messages: []inference.Message{text(inference.RoleAssistant, "hello")}},
			"first user message",
		},
		"more shared marks than the endpoint takes": {inference.Request{Opening: []inference.Segment{shared, shared, shared}}, "marks 3"},
		"a tool schema that is no object":           {inference.Request{Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(`[]`)}}}, "read_file"},
		"a tool schema that is null":                {inference.Request{Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(`null`)}}}, "read_file"},
		"an unknown role":                           {inference.Request{Messages: []inference.Message{{Role: "narrator"}}}, "unknown role"},
		"an unknown block kind": {
			inference.Request{Messages: []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{{Kind: "hologram"}}}}},
			"unknown kind",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			c.request.Instructions, c.request.Model = instructions, "m"

			_, err := New(sender, Options{}, logging.Nop()).Complete(t.Context(), c.request)

			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestComplete_OffersEachToolWithItsWholeSchema(t *testing.T) {
	request := inference.Request{
		Instructions: instructions,
		Model:        "some-model",
		Tools: []inference.Tool{{
			Name:        "read_file",
			Description: "Read a file at the change's head.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`),
		}},
	}

	_, sent := complete(t, request, answer(t, answered))

	assert.JSONEq(t, `[{
		"type": "function",
		"name": "read_file",
		"description": "Read a file at the change's head.",
		"strict": false,
		"parameters": {"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}
	}]`, field(t, sent, "tools"))
}

// A tool's output has no flag for failure, so the failure is said in it. The
// model is told again which of its text came beside tool calls.
func TestComplete_SendsToolCallsTheirResultsAndThePhaseOfEachTextBack(t *testing.T) {
	request := inference.Request{
		Instructions: instructions,
		Model:        "some-model",
		Messages: []inference.Message{
			text(inference.RoleUser, "begin"),
			{Role: inference.RoleAssistant, Content: []inference.Block{
				{Kind: inference.BlockText, Text: "reading both"},
				{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)}},
				{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-2", Name: "finish"}},
			}},
			{Role: inference.RoleUser, Content: []inference.Block{
				{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-1", Content: "package a"}},
				{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-2", Content: "no such tool", IsError: true}},
				{Kind: inference.BlockText, Text: "You have about 1000 tokens left."},
			}},
			text(inference.RoleAssistant, "It compiles."),
		},
	}

	_, sent := complete(t, request, answer(t, answered))

	assert.JSONEq(t, `[`+charter+`,
		{"role": "user", "content": [{"type": "input_text", "text": "begin"}]},
		{"role": "assistant", "content": "reading both", "phase": "commentary"},
		{"type": "function_call", "call_id": "call-1", "name": "read_file", "arguments": "{\"path\":\"a.go\"}"},
		{"type": "function_call", "call_id": "call-2", "name": "finish", "arguments": "{}"},
		{"type": "function_call_output", "call_id": "call-1", "output": [{"type": "input_text", "text": "package a"}]},
		{"type": "function_call_output", "call_id": "call-2", "output": [{"type": "input_text", "text": "Error: no such tool"}]},
		{"role": "user", "content": [{"type": "input_text", "text": "You have about 1000 tokens left."}]},
		{"role": "assistant", "content": "It compiles.", "phase": "final_answer"}
	]`, field(t, sent, "input"))
}

func TestComplete_MarksWhereThisAndThePreviousRequestEndedWhenAnotherTurnMayFollow(t *testing.T) {
	conversation := []inference.Message{
		text(inference.RoleUser, "begin"),
		{Role: inference.RoleAssistant, Content: []inference.Block{
			{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)}},
		}},
		{Role: inference.RoleUser, Content: []inference.Block{
			{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-1", Content: "package a"}},
		}},
	}
	readFile := inference.Tool{Name: "read_file", InputSchema: json.RawMessage(`{"type":"object"}`)}

	_, sent := complete(t, inference.Request{Instructions: instructions, Model: "m", Messages: conversation, Tools: []inference.Tool{readFile}}, answer(t, answered))

	assert.JSONEq(t, `[`+charter+`,
		{"role": "user", "content": [{"type": "input_text", "text": "begin", "prompt_cache_breakpoint": {"mode": "explicit"}}]},
		{"type": "function_call", "call_id": "call-1", "name": "read_file", "arguments": "{\"path\":\"a.go\"}"},
		{"type": "function_call_output", "call_id": "call-1", "output": [{"type": "input_text", "text": "package a", "prompt_cache_breakpoint": {"mode": "explicit"}}]}
	]`, field(t, sent, "input"))

	_, unmarked := complete(t, inference.Request{Instructions: instructions, Model: "m", Messages: conversation}, answer(t, answered))
	assert.NotContains(t, field(t, unmarked, "input"), "prompt_cache_breakpoint", "a request that offers no tools ends its conversation")
}

// The endpoint counts reused and stored input within its input.
func TestComplete_ReadsTheAnswerIntoPanelsTerms(t *testing.T) {
	response, _ := complete(t, inference.Request{Instructions: instructions, Model: "some-model"}, answer(t, answered))

	assert.Equal(t, inference.StopToolCalls, response.Stop)
	assert.Equal(t, inference.Usage{InputTokens: 12, CachedTokens: 4000, CacheWriteTokens: 300, OutputTokens: 25}, response.Usage)
	require.Len(t, response.Content, 3)
	assert.Equal(t, inference.BlockReasoning, response.Content[0].Kind)
	assert.Equal(t, "weighing it\n\nand more", response.Content[0].Reasoning.Summary)
	assert.Equal(t, inference.Block{Kind: inference.BlockText, Text: "I will read it."}, response.Content[1])
	assert.Equal(t, inference.Block{
		Kind:     inference.BlockToolCall,
		ToolCall: inference.ToolCall{ID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)},
	}, response.Content[2])
}

// The endpoint checks that its reasoning comes back exactly as it gave it.
func TestComplete_ReasoningGoesBackExactlyAsItCame(t *testing.T) {
	first, _ := complete(t, inference.Request{Instructions: instructions, Model: "m"}, answer(t, answered))

	next := inference.Request{Instructions: instructions, Model: "m", Messages: []inference.Message{{Role: inference.RoleAssistant, Content: first.Content}}}
	_, sent := complete(t, next, answer(t, answered))

	assert.Contains(t, field(t, sent, "input"), reasoningItem)
}

func TestComplete_ReasoningThatIsNotThisProvidersIsRefused(t *testing.T) {
	for name, record := range map[string]string{
		"not a record":            `"text"`,
		"another provider's":      `{"signature":"sig-1","thinking":"weighing it"}`,
		"no record whatsoever":    ``,
		"an item that is no such": `{"type":"message"}`,
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			request := inference.Request{Instructions: instructions, Model: "m", Messages: []inference.Message{{
				Role:    inference.RoleAssistant,
				Content: []inference.Block{{Kind: inference.BlockReasoning, Reasoning: inference.Reasoning{Sealed: json.RawMessage(record)}}},
			}}}

			_, err := New(sender, Options{}, logging.Nop()).Complete(t.Context(), request)

			assert.ErrorContains(t, err, "reasoning block")
		})
	}
}

func TestComplete_NamesWhyTheModelStopped(t *testing.T) {
	const said = `{"type":"message","content":[{"type":"output_text","text":"x"}]}`
	cases := map[string]struct {
		status, reason, output string
		want                   inference.StopReason
	}{
		"answered":             {"completed", "", said, inference.StopFinished},
		"called a tool":        {"completed", "", `{"type":"function_call","call_id":"c","name":"n","arguments":"{}"}`, inference.StopToolCalls},
		"out of output tokens": {"incomplete", "max_output_tokens", `{"type":"function_call","call_id":"c","name":"n","arguments":"{"}`, inference.StopOutputLimit},
		"filtered":             {"incomplete", "content_filter", said, inference.StopRefused},
		"refused":              {"completed", "", `{"type":"message","content":[{"type":"refusal","refusal":"no"}]}`, inference.StopRefused},
		"stopped otherwise":    {"incomplete", "reasoning_deadline_exceeded", said, inference.StopFinished},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			given := answer(t, `{"status":"`+c.status+`","incomplete_details":{"reason":"`+c.reason+`"},"output":[`+c.output+`],"usage":{}}`)

			response, _ := complete(t, inference.Request{Instructions: instructions, Model: "m"}, given)

			assert.Equal(t, c.want, response.Stop)
		})
	}
}

func TestComplete_AnAnswerItCannotReadIsAnError(t *testing.T) {
	for name, given := range map[string]string{
		"an unknown item":    `{"status":"completed","output":[{"type":"hologram"}],"usage":{}}`,
		"an unknown part":    `{"status":"completed","output":[{"type":"message","content":[{"type":"hologram"}]}],"usage":{}}`,
		"an unfinished one":  `{"status":"in_progress","output":[],"usage":{}}`,
		"one with no status": `{"output":[],"usage":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			sender.EXPECT().Send(mock.Anything, mock.Anything).Return(answer(t, given), nil)

			_, err := New(sender, Options{}, logging.Nop()).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m"})

			assert.ErrorContains(t, err, "model response")
		})
	}
}

func TestComplete_AsksForTheEffortItIsGivenAndLeavesItToTheEndpointOtherwise(t *testing.T) {
	request := inference.Request{Instructions: instructions, Model: "m", Effort: "medium"}

	_, sent := complete(t, request, answer(t, answered))
	assert.JSONEq(t, `{"effort": "medium"}`, field(t, sent, "reasoning"))

	request.Effort = ""
	_, sent = complete(t, request, answer(t, answered))
	assert.Empty(t, field(t, sent, "reasoning"))
}

// Summaries are refused to an account the endpoint has not verified, so they
// are asked for only where they are kept.
func TestComplete_AsksForReasoningSummariesOnlyWhenTheyAreKept(t *testing.T) {
	request := inference.Request{Instructions: instructions, Model: "m"}

	_, sent := completeWith(t, Options{Summaries: true}, request, answer(t, answered))
	assert.JSONEq(t, `{"summary": "auto"}`, field(t, sent, "reasoning"))
}

func TestComplete_AsksTheEndpointToKeepWhatItStoresForTheLifetimeItIsGiven(t *testing.T) {
	for lifetime, want := range map[time.Duration]string{
		5 * time.Minute:  `"30m"`,
		30 * time.Minute: `"30m"`,
		time.Hour:        `"12h"`,
	} {
		t.Run(lifetime.String(), func(t *testing.T) {
			_, sent := completeWith(t, Options{CacheLifetime: lifetime}, inference.Request{Instructions: instructions, Model: "m"}, answer(t, answered))

			assert.JSONEq(t, want, member(t, field(t, sent, "prompt_cache_options"), "ttl"))
		})
	}
}

// Personas that share a beginning are sent where it is stored, and a key that
// changed from one request to the next would scatter them.
func TestComplete_KeysEachRequestByTheBeginningItShares(t *testing.T) {
	key := func(charter instruction.Text, opening ...inference.Segment) string {
		_, sent := complete(t, inference.Request{Instructions: charter, Model: "m", Opening: opening}, answer(t, answered))
		return field(t, sent, "prompt_cache_key")
	}
	review := inference.Segment{Text: "the review", Shared: true}

	correctness := key(instructions, review, inference.Segment{Text: "lens: correctness"})
	assert.Equal(t, correctness, key(instructions, review, inference.Segment{Text: "lens: security"}))
	assert.NotEqual(t, correctness, key(instruction.Of("You are the Scout."), review))
	assert.NotEqual(t, correctness, key(instructions, inference.Segment{Text: "another review", Shared: true}))
	assert.NotEqual(t, key(instructions, inference.Segment{Text: "a"}), key(instructions, inference.Segment{Text: "b"}))
}

// A keep-alive asks for as little output as it can, and the endpoint takes no
// fewer than 16 tokens.
func TestComplete_AsksForNoFewerOutputTokensThanTheEndpointTakes(t *testing.T) {
	for given, want := range map[int]string{1: "16", 4096: "4096"} {
		_, sent := complete(t, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: given}, answer(t, answered))

		assert.Equal(t, want, field(t, sent, "max_output_tokens"))
	}
}

func quick(p *Provider) *Provider {
	p.retry.backoff = 0
	return p
}

func failing(t *testing.T, failures ...error) *MockSender {
	t.Helper()
	sender := NewMockSender(t)
	for _, failure := range failures {
		sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, failure).Once()
	}
	return sender
}

var plain = inference.Request{Instructions: instructions, Model: "m"}

func TestComplete_SaysWhatKindOfFailureEndedTheRequest(t *testing.T) {
	cases := map[string]struct {
		failure error
		want    inference.ErrorKind
	}{
		"rate limited":            {&openai.Error{StatusCode: 429, Code: "rate_limit_exceeded"}, inference.ErrorRateLimited},
		"out of credit":           {&openai.Error{StatusCode: 429, Code: "insufficient_quota"}, inference.ErrorRejected},
		"unavailable":             {&openai.Error{StatusCode: 503}, inference.ErrorTransient},
		"timed out":               {&openai.Error{StatusCode: 408}, inference.ErrorTransient},
		"no answer at all":        {errors.New("connection reset"), inference.ErrorTransient},
		"no such credential":      {&openai.Error{StatusCode: 401}, inference.ErrorRejected},
		"not permitted":           {&openai.Error{StatusCode: 403}, inference.ErrorRejected},
		"no such model":           {&openai.Error{StatusCode: 404}, inference.ErrorRejected},
		"a request it cannot use": {&openai.Error{StatusCode: 400}, inference.ErrorInvalid},
		"a request too large":     {&openai.Error{StatusCode: 413}, inference.ErrorInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, c.failure)

			_, err := quick(New(sender, Options{}, logging.Nop())).Complete(t.Context(), plain)

			var failed *inference.Error
			require.ErrorAs(t, err, &failed)
			assert.Equal(t, c.want, failed.Kind)
			assert.ErrorIs(t, err, c.failure)
		})
	}
}

func TestComplete_ARequestCancelledByItsCallerIsNotAProviderFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := New(failing(t, context.Canceled), Options{}, logging.Nop()).Complete(ctx, plain)

	var failed *inference.Error
	assert.False(t, errors.As(err, &failed))
	assert.ErrorIs(t, err, context.Canceled)
}

var errMidStream = errors.New("the response failed: server_error: try again")

func TestComplete_AFailureMidStreamIsTriedAgain(t *testing.T) {
	sender := failing(t, errMidStream)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(answer(t, answered), nil).Once()

	_, err := quick(New(sender, Options{}, logging.Nop())).Complete(t.Context(), plain)

	require.NoError(t, err)
}

func TestComplete_AnExpiredDeadlineOfItsCallerIsNotAProviderFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()

	_, err := New(failing(t, context.DeadlineExceeded), Options{}, logging.Nop()).Complete(ctx, plain)

	var failed *inference.Error
	assert.False(t, errors.As(err, &failed))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestComplete_ASilentProviderIsAProviderFailureAndNotAskedAgainHere(t *testing.T) {
	sender := failing(t, &url.Error{Op: "Post", URL: "https://provider", Err: context.DeadlineExceeded})

	_, err := quick(New(sender, Options{}, logging.Nop())).Complete(t.Context(), plain)

	var failed *inference.Error
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, inference.ErrorTransient, failed.Kind)
}

func TestComplete_AFailureIsTriedAgainOnlyWhereItIsWorthIt(t *testing.T) {
	cases := map[string][]error{
		"mid-stream, a bounded number of times": {errMidStream, errMidStream, errMidStream},
		"one the SDK retried for its status":    {&openai.Error{StatusCode: 503}},
		"a request the model cannot use":        {&openai.Error{StatusCode: 400}},
	}
	require.Len(t, cases["mid-stream, a bounded number of times"], midStreamRetry.attempts)
	for name, failures := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := quick(New(failing(t, failures...), Options{}, logging.Nop())).Complete(t.Context(), plain)

			assert.ErrorIs(t, err, failures[0])
		})
	}
}

func TestComplete_ACallerThatCancelsWhileWaitingToTryAgainEndsTheRequest(t *testing.T) {
	sender := NewMockSender(t)
	ctx, cancel := context.WithCancel(t.Context())
	sender.EXPECT().Send(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, sdk.ResponseNewParams) (*sdk.Response, error) {
		cancel()
		return nil, errMidStream
	}).Once()

	_, err := New(sender, Options{}, logging.Nop()).Complete(ctx, plain)

	assert.ErrorIs(t, err, context.Canceled)
}

const partial = `{"status":"failed","usage":{"input_tokens":1005,"input_tokens_details":{"cached_tokens":1000},"output_tokens":40}}`

func TestComplete_WhatAFailedAttemptSpentIsCountedWithTheAnswer(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(answer(t, partial), errMidStream).Once()
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(answer(t, answered), nil).Once()

	response, err := quick(New(sender, Options{}, logging.Nop())).Complete(t.Context(), plain)

	require.NoError(t, err)
	assert.Equal(t, inference.Usage{InputTokens: 12 + 5, CachedTokens: 4000 + 1000, CacheWriteTokens: 300, OutputTokens: 25 + 40}, response.Usage)
}

func TestComplete_WhatEveryFailedAttemptSpentTravelsWithTheFailure(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(answer(t, partial), errMidStream).Times(midStreamRetry.attempts)

	_, err := quick(New(sender, Options{}, logging.Nop())).Complete(t.Context(), plain)

	var failed *inference.Error
	require.ErrorAs(t, err, &failed)
	n := midStreamRetry.attempts
	assert.Equal(t, inference.Usage{InputTokens: 5 * n, CachedTokens: 1000 * n, OutputTokens: 40 * n}, failed.Spent)
}
