package messages

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/inference/instruction"
	"github.com/one-harsh/panel/internal/logging"
)

const answered = `{
	"id": "msg_1", "type": "message", "role": "assistant", "model": "some-model",
	"content": [
		{"type": "thinking", "thinking": "weighing it", "signature": "sig-1"},
		{"type": "text", "text": "I will read it."},
		{"type": "tool_use", "id": "call-1", "name": "read_file", "input": {"path": "a.go"}}
	],
	"stop_reason": "tool_use",
	"usage": {"input_tokens": 12, "cache_creation_input_tokens": 300, "cache_read_input_tokens": 4000, "output_tokens": 25}
}`

func message(t *testing.T, wire string) *sdk.Message {
	t.Helper()
	var decoded sdk.Message
	require.NoError(t, json.Unmarshal([]byte(wire), &decoded))
	return &decoded
}

func wire(t *testing.T, params sdk.MessageNewParams) string {
	t.Helper()
	encoded, err := json.Marshal(params)
	require.NoError(t, err)
	return string(encoded)
}

func complete(t *testing.T, request inference.Request, answer *sdk.Message) (inference.Response, sdk.MessageNewParams) {
	t.Helper()
	sender := NewMockSender(t)
	var sent sdk.MessageNewParams
	sender.EXPECT().Send(mock.Anything, mock.Anything).
		Run(func(_ context.Context, params sdk.MessageNewParams) { sent = params }).
		Return(answer, nil)

	response, err := New(sender, logging.Nop()).Complete(t.Context(), request)

	require.NoError(t, err)
	return response, sent
}

var instructions = instruction.Of("You are a Specialist.")

func system() []sdk.TextBlockParam {
	return []sdk.TextBlockParam{{Text: "You are a Specialist."}}
}

func adaptive() sdk.ThinkingConfigParamUnion {
	return sdk.ThinkingConfigParamUnion{OfAdaptive: &sdk.ThinkingConfigAdaptiveParam{
		Display: sdk.ThinkingConfigAdaptiveDisplaySummarized,
	}}
}

func shared(text string) sdk.ContentBlockParamUnion {
	block := sdk.NewTextBlock(text)
	block.OfText.CacheControl = sdk.NewCacheControlEphemeralParam()
	return block
}

// Reviewed material goes in the opening, so it reaches the model as part of a
// user message and never where the model takes its instructions.
func TestComplete_SendsInstructionsAloneAndTheOpeningAtTheStartOfTheFirstMessage(t *testing.T) {
	request := inference.Request{
		Model:           "some-model",
		Instructions:    instructions,
		MaxOutputTokens: 4096,
		Opening: []inference.Segment{
			{Text: "what every persona in the review reads", Shared: true},
			{Text: "what a partition's personas read", Shared: true},
			{Text: "one persona's assignment"},
		},
		Messages: []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{{Kind: inference.BlockText, Text: "begin"}}}},
	}

	_, sent := complete(t, request, message(t, answered))

	assert.JSONEq(t, wire(t, sdk.MessageNewParams{
		Model:     "some-model",
		MaxTokens: 4096,
		Thinking:  adaptive(),
		System:    system(),
		Messages: []sdk.MessageParam{sdk.NewUserMessage(
			shared("what every persona in the review reads"),
			shared("what a partition's personas read"),
			sdk.NewTextBlock("one persona's assignment"),
			sdk.NewTextBlock("begin"),
		)},
	}), wire(t, sent))
}

func TestComplete_AnOpeningWithNothingAfterItIsTheFirstMessageOnItsOwn(t *testing.T) {
	request := inference.Request{Instructions: instructions, Model: "m", Opening: []inference.Segment{{Text: "shared material", Shared: true}}}

	_, sent := complete(t, request, message(t, `{"content": [], "usage": {}}`))

	assert.JSONEq(t, wire(t, sdk.MessageNewParams{
		Model:    "m",
		System:   system(),
		Thinking: adaptive(),
		Messages: []sdk.MessageParam{sdk.NewUserMessage(shared("shared material"))},
	}), wire(t, sent))
}

// The provider refuses a request with more than four marks.
func TestComplete_TheOpeningsMarksAndTheConversationsTogetherStayWithinFour(t *testing.T) {
	text := func(role inference.Role, text string) inference.Message {
		return inference.Message{Role: role, Content: []inference.Block{{Kind: inference.BlockText, Text: text}}}
	}
	request := inference.Request{
		Instructions: instructions,
		Model:        "m",
		Opening:      []inference.Segment{{Text: "review", Shared: true}, {Text: "partition", Shared: true}, {Text: "assignment"}},
		Messages: []inference.Message{
			text(inference.RoleUser, "begin"), text(inference.RoleAssistant, "reading"), text(inference.RoleUser, "go on"),
		},
		Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}

	_, sent := complete(t, request, message(t, answered))

	assert.Equal(t, 4, strings.Count(wire(t, sent), `"cache_control"`))
}

func TestComplete_ARequestWithoutInstructionsIsRefused(t *testing.T) {
	for name, given := range map[string]instruction.Text{
		"none":  {},
		"blank": instruction.Of(" \n"),
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			request := inference.Request{Model: "m", Instructions: given, Opening: []inference.Segment{{Text: "shared material", Shared: true}}}

			_, err := New(sender, logging.Nop()).Complete(t.Context(), request)

			assert.ErrorContains(t, err, "instructions")
		})
	}
}

func TestComplete_AnOpeningAheadOfAnAssistantMessageIsRefused(t *testing.T) {
	sender := NewMockSender(t)
	request := inference.Request{
		Instructions: instructions,
		Model:        "m",
		Opening:      []inference.Segment{{Text: "shared material"}},
		Messages:     []inference.Message{{Role: inference.RoleAssistant, Content: []inference.Block{{Kind: inference.BlockText, Text: "hello"}}}},
	}

	_, err := New(sender, logging.Nop()).Complete(t.Context(), request)

	assert.ErrorContains(t, err, "first user message")
}

func TestComplete_AnOpeningWithMoreSharedMarksThanTheProviderTakesIsRefused(t *testing.T) {
	sender := NewMockSender(t)
	request := inference.Request{Instructions: instructions, Model: "some-model", MaxOutputTokens: 1}
	for range 3 {
		request.Opening = append(request.Opening, inference.Segment{Text: "shared", Shared: true})
	}

	_, err := New(sender, logging.Nop()).Complete(t.Context(), request)

	assert.ErrorContains(t, err, "marks 3")
}

func TestComplete_OffersEachToolWithItsWholeSchema(t *testing.T) {
	request := inference.Request{
		Instructions:    instructions,
		Model:           "some-model",
		MaxOutputTokens: 1,
		Tools: []inference.Tool{{
			Name:        "read_file",
			Description: "Read a file at the change's head.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}`),
		}},
	}

	_, sent := complete(t, request, message(t, answered))

	var decoded struct {
		Tools json.RawMessage `json:"tools"`
	}
	require.NoError(t, json.Unmarshal([]byte(wire(t, sent)), &decoded))
	assert.JSONEq(t, `[{
		"name": "read_file",
		"description": "Read a file at the change's head.",
		"input_schema": {"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}
	}]`, string(decoded.Tools))
}

func TestComplete_AToolSchemaItCannotReadIsRefused(t *testing.T) {
	for name, schema := range map[string]string{
		"not an object":            `[]`,
		"a required name not text": `{"type":"object","required":[1]}`,
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			request := inference.Request{Instructions: instructions, Model: "m", Tools: []inference.Tool{{Name: "read_file", InputSchema: json.RawMessage(schema)}}}

			_, err := New(sender, logging.Nop()).Complete(t.Context(), request)

			assert.ErrorContains(t, err, "read_file")
		})
	}
}

func TestComplete_SendsToolCallsAndTheirResultsBack(t *testing.T) {
	request := inference.Request{
		Instructions:    instructions,
		Model:           "some-model",
		MaxOutputTokens: 1,
		Messages: []inference.Message{
			{Role: inference.RoleUser, Content: []inference.Block{{Kind: inference.BlockText, Text: "begin"}}},
			{Role: inference.RoleAssistant, Content: []inference.Block{
				{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)}},
				{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-2", Name: "finish"}},
			}},
			{Role: inference.RoleUser, Content: []inference.Block{
				{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-1", Content: "package a"}},
				{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-2", Content: "no such tool", IsError: true}},
			}},
		},
	}

	_, sent := complete(t, request, message(t, answered))

	assert.JSONEq(t, wire(t, sdk.MessageNewParams{
		Model:     "some-model",
		System:    system(),
		MaxTokens: 1,
		Thinking:  adaptive(),
		Messages: []sdk.MessageParam{
			sdk.NewUserMessage(sdk.NewTextBlock("begin")),
			sdk.NewAssistantMessage(
				sdk.NewToolUseBlock("call-1", json.RawMessage(`{"path":"a.go"}`), "read_file"),
				sdk.NewToolUseBlock("call-2", json.RawMessage(`{}`), "finish"),
			),
			sdk.NewUserMessage(
				sdk.NewToolResultBlock("call-1", "package a", false),
				sdk.NewToolResultBlock("call-2", "no such tool", true),
			),
		},
	}), wire(t, sent))
}

func TestComplete_MarksWhereThisAndThePreviousRequestEndedWhenAnotherTurnMayFollow(t *testing.T) {
	conversation := []inference.Message{
		{Role: inference.RoleUser, Content: []inference.Block{{Kind: inference.BlockText, Text: "begin"}}},
		{Role: inference.RoleAssistant, Content: []inference.Block{
			{Kind: inference.BlockToolCall, ToolCall: inference.ToolCall{ID: "call-1", Name: "read_file", Input: json.RawMessage(`{"path":"a.go"}`)}},
		}},
		{Role: inference.RoleUser, Content: []inference.Block{
			{Kind: inference.BlockToolResult, ToolResult: inference.ToolResult{CallID: "call-1", Content: "package a"}},
		}},
	}
	readFile := inference.Tool{Name: "read_file", InputSchema: json.RawMessage(`{"type":"object"}`)}

	_, sent := complete(t, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1, Messages: conversation, Tools: []inference.Tool{readFile}}, message(t, answered))

	begin := sdk.TextBlockParam{Text: "begin", CacheControl: sdk.NewCacheControlEphemeralParam()}
	result := sdk.NewToolResultBlock("call-1", "package a", false)
	result.OfToolResult.CacheControl = sdk.NewCacheControlEphemeralParam()
	var decoded struct {
		Messages json.RawMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(wire(t, sent)), &decoded))
	want, err := json.Marshal([]sdk.MessageParam{
		sdk.NewUserMessage(sdk.ContentBlockParamUnion{OfText: &begin}),
		sdk.NewAssistantMessage(sdk.NewToolUseBlock("call-1", json.RawMessage(`{"path":"a.go"}`), "read_file")),
		sdk.NewUserMessage(result),
	})
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(decoded.Messages))

	_, unmarked := complete(t, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1, Messages: conversation}, message(t, answered))
	assert.NotContains(t, wire(t, unmarked), "cache_control", "a request that offers no tools ends its conversation")
}

func TestComplete_ReadsTheAnswerIntoPanelsTerms(t *testing.T) {
	response, _ := complete(t, inference.Request{Instructions: instructions, Model: "some-model", MaxOutputTokens: 1}, message(t, answered))

	assert.Equal(t, inference.StopToolCalls, response.Stop)
	assert.Equal(t, inference.Usage{InputTokens: 12, CachedTokens: 4000, CacheWriteTokens: 300, OutputTokens: 25}, response.Usage)
	require.Len(t, response.Content, 3)
	assert.Equal(t, inference.BlockReasoning, response.Content[0].Kind)
	assert.Equal(t, "weighing it", response.Content[0].Reasoning.Summary)
	assert.Equal(t, inference.Block{Kind: inference.BlockText, Text: "I will read it."}, response.Content[1])
	assert.Equal(t, inference.BlockToolCall, response.Content[2].Kind)
	assert.Equal(t, "call-1", response.Content[2].ToolCall.ID)
	assert.Equal(t, "read_file", response.Content[2].ToolCall.Name)
	assert.JSONEq(t, `{"path":"a.go"}`, string(response.Content[2].ToolCall.Input))
}

func TestComplete_ReasoningGoesBackExactlyAsItCame(t *testing.T) {
	const withBoth = `{
		"type": "message", "role": "assistant",
		"content": [
			{"type": "thinking", "thinking": "weighing it", "signature": "sig-1"},
			{"type": "redacted_thinking", "data": "opaque-bytes"},
			{"type": "thinking", "thinking": "from an endpoint that signs nothing"}
		],
		"stop_reason": "end_turn",
		"usage": {"input_tokens": 1, "output_tokens": 1}
	}`
	first, _ := complete(t, inference.Request{Instructions: instructions, Model: "some-model", MaxOutputTokens: 1}, message(t, withBoth))

	next := inference.Request{
		Instructions:    instructions,
		Model:           "some-model",
		MaxOutputTokens: 1,
		Messages:        []inference.Message{{Role: inference.RoleAssistant, Content: first.Content}},
	}
	_, sent := complete(t, next, message(t, answered))

	assert.JSONEq(t, wire(t, sdk.MessageNewParams{
		Model:     "some-model",
		System:    system(),
		MaxTokens: 1,
		Thinking:  adaptive(),
		Messages: []sdk.MessageParam{sdk.NewAssistantMessage(
			sdk.NewThinkingBlock("sig-1", "weighing it"),
			sdk.NewRedactedThinkingBlock("opaque-bytes"),
			sdk.NewThinkingBlock("", "from an endpoint that signs nothing"),
		)},
	}), wire(t, sent))
}

func TestComplete_ReasoningThatIsNotThisProvidersIsRefused(t *testing.T) {
	for name, record := range map[string]string{
		"not a record":         `"text"`,
		"a record of nothing":  `{}`,
		"no record whatsoever": ``,
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			request := inference.Request{Instructions: instructions, Model: "m", Messages: []inference.Message{{
				Role:    inference.RoleAssistant,
				Content: []inference.Block{{Kind: inference.BlockReasoning, Reasoning: inference.Reasoning{Sealed: json.RawMessage(record)}}},
			}}}

			_, err := New(sender, logging.Nop()).Complete(t.Context(), request)

			assert.ErrorContains(t, err, "reasoning block")
		})
	}
}

func TestComplete_NamesWhyTheModelStopped(t *testing.T) {
	cases := map[string]inference.StopReason{
		"end_turn":                      inference.StopFinished,
		"stop_sequence":                 inference.StopFinished,
		"tool_use":                      inference.StopToolCalls,
		"max_tokens":                    inference.StopOutputLimit,
		"model_context_window_exceeded": inference.StopOutputLimit,
		"refusal":                       inference.StopRefused,
	}
	for reason, want := range cases {
		t.Run(reason, func(t *testing.T) {
			answer := message(t, `{"content": [{"type":"text","text":"x"}], "stop_reason": "`+reason+`", "usage": {}}`)

			response, _ := complete(t, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1}, answer)

			assert.Equal(t, want, response.Stop)
		})
	}
}

func TestComplete_PopulatingTheStoreForASharedOpeningAnswersNothing(t *testing.T) {
	answer := message(t, `{"content": [], "usage": {"cache_creation_input_tokens": 5000}}`)

	response, sent := complete(t, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 0}, answer)

	assert.Zero(t, sent.MaxTokens)
	assert.Empty(t, response.Content)
	assert.Equal(t, 5000, response.Usage.CacheWriteTokens)
}

func TestComplete_AnAnswerItCannotReadIsAnError(t *testing.T) {
	for name, answer := range map[string]string{
		"an unknown stop reason": `{"content": [{"type":"text","text":"x"}], "stop_reason": "something_new", "usage": {}}`,
		"an unknown block":       `{"content": [{"type":"hologram"}], "stop_reason": "end_turn", "usage": {}}`,
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			sender.EXPECT().Send(mock.Anything, mock.Anything).Return(message(t, answer), nil)

			_, err := New(sender, logging.Nop()).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

			assert.ErrorContains(t, err, "unknown")
		})
	}
}

func TestComplete_ARequestItCannotBuildIsRefused(t *testing.T) {
	for name, msg := range map[string]inference.Message{
		"an unknown role":       {Role: "narrator"},
		"an unknown block kind": {Role: inference.RoleUser, Content: []inference.Block{{Kind: "hologram"}}},
	} {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)

			_, err := New(sender, logging.Nop()).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", Messages: []inference.Message{msg}})

			assert.ErrorContains(t, err, "unknown")
		})
	}
}

func TestComplete_AFailedRequestIsAnError(t *testing.T) {
	sender := NewMockSender(t)
	failed := errors.New("overloaded")
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, failed)

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	assert.ErrorIs(t, err, failed)
}

func TestComplete_SaysWhatKindOfFailureEndedTheRequest(t *testing.T) {
	cases := map[string]struct {
		failure error
		want    inference.ErrorKind
	}{
		"rate limited":            {&sdk.Error{StatusCode: 429}, inference.ErrorRateLimited},
		"overloaded":              {&sdk.Error{StatusCode: 529}, inference.ErrorTransient},
		"unavailable":             {&sdk.Error{StatusCode: 503}, inference.ErrorTransient},
		"timed out":               {&sdk.Error{StatusCode: 408}, inference.ErrorTransient},
		"no answer at all":        {errors.New("connection reset"), inference.ErrorTransient},
		"no such credential":      {&sdk.Error{StatusCode: 401}, inference.ErrorRejected},
		"out of credit":           {&sdk.Error{StatusCode: 402}, inference.ErrorRejected},
		"not permitted":           {&sdk.Error{StatusCode: 403}, inference.ErrorRejected},
		"no such model":           {&sdk.Error{StatusCode: 404}, inference.ErrorRejected},
		"a request it cannot use": {&sdk.Error{StatusCode: 400}, inference.ErrorInvalid},
		"a request too large":     {&sdk.Error{StatusCode: 413}, inference.ErrorInvalid},
		"failed mid-stream":       {typed(200, "api_error"), inference.ErrorTransient},
		"overloaded mid-stream":   {typed(200, "overloaded_error"), inference.ErrorTransient},
		"failed, whatever status": {typed(400, "api_error"), inference.ErrorTransient},
		"rate limited by type":    {typed(200, "rate_limit_error"), inference.ErrorRateLimited},
		"refused by type":         {typed(200, "invalid_request_error"), inference.ErrorInvalid},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			sender := NewMockSender(t)
			sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, c.failure)

			_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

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
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, context.Canceled)

	_, err := New(sender, logging.Nop()).Complete(ctx, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	var failed *inference.Error
	assert.False(t, errors.As(err, &failed))
	assert.ErrorIs(t, err, context.Canceled)
}

func TestComplete_AnExpiredDeadlineOfItsCallerIsNotAProviderFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, context.DeadlineExceeded)

	_, err := New(sender, logging.Nop()).Complete(ctx, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	var failed *inference.Error
	assert.False(t, errors.As(err, &failed))
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestComplete_ASilentProviderIsAProviderFailureAndNotAskedAgainHere(t *testing.T) {
	sender := NewMockSender(t)
	silent := &url.Error{Op: "Post", URL: "https://provider", Err: context.DeadlineExceeded}
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, silent).Once()

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	var failed *inference.Error
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, inference.ErrorTransient, failed.Kind)
}

func TestComplete_AsksForTheEffortItIsGivenAndLeavesItToTheProviderOtherwise(t *testing.T) {
	request := inference.Request{
		Model:           "some-model",
		Instructions:    instructions,
		MaxOutputTokens: 4096,
		Effort:          "medium",
		Messages:        []inference.Message{{Role: inference.RoleUser, Content: []inference.Block{{Kind: inference.BlockText, Text: "begin"}}}},
	}

	_, sent := complete(t, request, message(t, answered))

	assert.JSONEq(t, wire(t, sdk.MessageNewParams{
		Model:        "some-model",
		MaxTokens:    4096,
		Thinking:     adaptive(),
		OutputConfig: sdk.OutputConfigParam{Effort: sdk.OutputConfigEffortMedium},
		System:       system(),
		Messages:     []sdk.MessageParam{sdk.NewUserMessage(sdk.NewTextBlock("begin"))},
	}), wire(t, sent))

	request.Effort = ""
	_, sent = complete(t, request, message(t, answered))

	assert.NotContains(t, wire(t, sent), "output_config")
}

// The SDK fills an error's type from the body the API sent.
func typed(status int, kind string) *sdk.Error {
	failed := &sdk.Error{StatusCode: status}
	if err := failed.UnmarshalJSON([]byte(`{"type":"error","error":{"type":"` + kind + `","message":"m"}}`)); err != nil {
		panic(err)
	}
	return failed
}

func quick(p *Provider) *Provider {
	p.retry.backoff = 0
	return p
}

func TestComplete_AFailureMidStreamIsTriedAgain(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, typed(200, "api_error")).Once()
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(message(t, answered), nil).Once()

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	require.NoError(t, err)
}

func TestComplete_AFailureMidStreamIsTriedAgainOnlyABoundedNumberOfTimes(t *testing.T) {
	sender := NewMockSender(t)
	failed := typed(200, "overloaded_error")
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, failed).Times(midStreamRetry.attempts)

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	var given *inference.Error
	require.ErrorAs(t, err, &given)
	assert.Equal(t, inference.ErrorTransient, given.Kind)
	assert.ErrorIs(t, err, failed)
}

func TestComplete_AFailureTheSDKRetriedForItsStatusIsNotTriedAgain(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, &sdk.Error{StatusCode: 503}).Once()

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	require.Error(t, err)
}

func TestComplete_ARequestTheModelCannotUseIsNotTriedAgain(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, typed(200, "invalid_request_error")).Once()

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	require.Error(t, err)
}

func TestComplete_ACallerThatCancelsWhileWaitingToTryAgainEndsTheRequest(t *testing.T) {
	sender := NewMockSender(t)
	ctx, cancel := context.WithCancel(t.Context())
	sender.EXPECT().Send(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, sdk.MessageNewParams) (*sdk.Message, error) {
		cancel()
		return nil, typed(200, "api_error")
	}).Once()

	_, err := New(sender, logging.Nop()).Complete(ctx, inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	assert.ErrorIs(t, err, context.Canceled)
}

func TestComplete_WhatAFailedAttemptSpentIsCountedWithTheAnswer(t *testing.T) {
	sender := NewMockSender(t)
	partial := &sdk.Message{Usage: sdk.Usage{InputTokens: 5, CacheReadInputTokens: 1000, CacheCreationInputTokens: 0, OutputTokens: 40}}
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(partial, typed(200, "api_error")).Once()
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(message(t, answered), nil).Once()

	response, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	require.NoError(t, err)
	assert.Equal(t, inference.Usage{InputTokens: 12 + 5, CachedTokens: 4000 + 1000, CacheWriteTokens: 300, OutputTokens: 25 + 40}, response.Usage)
}

func TestComplete_AFailureTypedTransientIsTriedAgainUnderAStatusTheSDKDoesNotRetry(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, typed(400, "api_error")).Once()
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(message(t, answered), nil).Once()

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	require.NoError(t, err)
}

func TestComplete_AFailureTypedTransientUnderAStatusTheSDKRetriedIsNotTriedAgain(t *testing.T) {
	sender := NewMockSender(t)
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(nil, typed(503, "overloaded_error")).Once()

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	require.Error(t, err)
}

func TestComplete_WhatEveryFailedAttemptSpentTravelsWithTheFailure(t *testing.T) {
	sender := NewMockSender(t)
	partial := &sdk.Message{Usage: sdk.Usage{InputTokens: 5, CacheReadInputTokens: 1000, OutputTokens: 40}}
	sender.EXPECT().Send(mock.Anything, mock.Anything).Return(partial, typed(200, "api_error")).Times(midStreamRetry.attempts)

	_, err := quick(New(sender, logging.Nop())).Complete(t.Context(), inference.Request{Instructions: instructions, Model: "m", MaxOutputTokens: 1})

	var failed *inference.Error
	require.ErrorAs(t, err, &failed)
	n := midStreamRetry.attempts
	assert.Equal(t, inference.Usage{InputTokens: 5 * n, CachedTokens: 1000 * n, OutputTokens: 40 * n}, failed.Spent)
}
