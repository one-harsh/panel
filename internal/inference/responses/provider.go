package responses

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/packages/param"
	sdk "github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
)

const (
	// The endpoint writes four marks: two for the opening, and two for the
	// conversation when another turn may follow.
	maxSharedMarks = 2
	// The fewest output tokens the endpoint accepts, which a keep-alive asks for.
	minOutputTokens = 16
	// The longest lifetime the endpoint keeps a store at its plain price.
	shortLifetime = 30 * time.Minute
)

var _ inference.Provider = (*Provider)(nil)

type Sender interface {
	Send(ctx context.Context, params sdk.ResponseNewParams) (*sdk.Response, error)
}

type Options struct {
	CacheLifetime time.Duration
	// The endpoint refuses summaries to an account it has not verified, so
	// they are asked for only where they are kept: in a transcript.
	Summaries bool
}

type Provider struct {
	sender  Sender
	options Options
	logger  *logging.Logger
	retry   retry
}

// The SDK retries a failure the response's status names; one that arrives
// after the answer has begun, mid-stream, reaches Panel unretried.
type retry struct {
	attempts int
	backoff  time.Duration
}

var midStreamRetry = retry{attempts: 3, backoff: 2 * time.Second}

func New(sender Sender, options Options, logger *logging.Logger) *Provider {
	return &Provider{sender: sender, options: options, logger: logger, retry: midStreamRetry}
}

func (p *Provider) Complete(ctx context.Context, request inference.Request) (inference.Response, error) {
	params, err := toParams(request, p.options)
	if err != nil {
		return inference.Response{}, fmt.Errorf("model request: %w", err)
	}

	log := p.logger.WithContext(ctx)
	started := time.Now()
	answer, spent, err := p.send(ctx, params)
	if err != nil {
		return inference.Response{}, fmt.Errorf("model request: %w", err)
	}
	response, err := fromResponse(answer)
	if err != nil {
		return inference.Response{}, fmt.Errorf("model response: %w", err)
	}
	// What a failed attempt spent before it failed is spent all the same, so
	// the persona's allowance is charged for it too.
	response.Usage = add(response.Usage, spent)

	usage := response.Usage
	log.Debug("model answered", append(
		logging.Tokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, usage.OutputTokens),
		logging.Duration(time.Since(started)))...)
	return response, nil
}

func (p *Provider) send(ctx context.Context, params sdk.ResponseNewParams) (*sdk.Response, inference.Usage, error) {
	log := p.logger.WithContext(ctx)
	var spent inference.Usage
	for attempt := 1; ; attempt++ {
		answer, err := p.sender.Send(ctx, params)
		if err == nil {
			return answer, spent, nil
		}
		if answer != nil {
			spent = add(spent, usageOf(answer.Usage))
		}
		classified := classify(ctx, err)
		if attempt >= p.retry.attempts || !retriedHere(classified) {
			var failed *inference.Error
			if errors.As(classified, &failed) {
				failed.Spent = spent
			}
			return nil, inference.Usage{}, classified
		}
		wait := p.retry.backoff << (attempt - 1)
		log.Warn("model request failed, trying again", logging.Attempt(attempt), logging.Duration(wait), logging.Error(classified))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, inference.Usage{}, ctx.Err()
		case <-timer.C:
		}
	}
}

// The SDK already retried a request that got no answer in time and one refused
// with a passing failure (see NewSender), so neither is retried again here.
func retriedHere(err error) bool {
	var failed *inference.Error
	if !errors.As(err, &failed) || failed.Kind != inference.ErrorTransient {
		return false
	}
	var unanswered *url.Error
	if errors.As(err, &unanswered) && unanswered.Timeout() {
		return false
	}
	var answered *openai.Error
	return !errors.As(err, &answered)
}

func classify(ctx context.Context, err error) error {
	// A response that never started also reads as a deadline exceeded, so only
	// the caller's own context says that the caller gave up.
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return err
	}
	var failed *openai.Error
	if !errors.As(err, &failed) {
		return &inference.Error{Kind: inference.ErrorTransient, Err: err}
	}
	switch status := failed.StatusCode; {
	// Out of credit or past a spending limit: waiting does not cure it.
	case status == http.StatusTooManyRequests && failed.Code == "insufficient_quota":
		return &inference.Error{Kind: inference.ErrorRejected, Err: err}
	case status == http.StatusTooManyRequests:
		return &inference.Error{Kind: inference.ErrorRateLimited, Err: err}
	case status == http.StatusUnauthorized, status == http.StatusPaymentRequired,
		status == http.StatusForbidden, status == http.StatusNotFound:
		return &inference.Error{Kind: inference.ErrorRejected, Err: err}
	case status == http.StatusRequestTimeout, status == http.StatusConflict, status >= http.StatusInternalServerError:
		return &inference.Error{Kind: inference.ErrorTransient, Err: err}
	default:
		return &inference.Error{Kind: inference.ErrorInvalid, Err: err}
	}
}

func toParams(request inference.Request, options Options) (sdk.ResponseNewParams, error) {
	// Every persona has instructions, and a request without them would store
	// a beginning no persona's request shares.
	instructions := request.Instructions.String()
	if strings.TrimSpace(instructions) == "" {
		return sdk.ResponseNewParams{}, errors.New("a request carries Panel's instructions")
	}

	ttl := "30m"
	if options.CacheLifetime > shortLifetime {
		ttl = "12h"
	}
	params := sdk.ResponseNewParams{
		Model:           request.Model,
		MaxOutputTokens: openai.Int(int64(max(request.MaxOutputTokens, minOutputTokens))),
		// Panel sends each persona's reasoning back itself, so the endpoint
		// keeps nothing of a review.
		Store:   openai.Bool(false),
		Include: []sdk.ResponseIncludable{sdk.ResponseIncludableReasoningEncryptedContent},
		// Panel marks where reuse ends, and the endpoint adds no mark of its own.
		PromptCacheOptions: sdk.ResponseNewParamsPromptCacheOptions{Mode: "explicit", Ttl: ttl},
		PromptCacheKey:     openai.String(cacheKey(instructions, request.Opening)),
	}
	if request.Effort != "" {
		params.Reasoning.Effort = shared.ReasoningEffort(request.Effort)
	}
	if options.Summaries {
		params.Reasoning.Summary = shared.ReasoningSummaryAuto
	}

	opening, err := toOpening(request.Opening)
	if err != nil {
		return sdk.ResponseNewParams{}, err
	}

	for _, tool := range request.Tools {
		function, err := toTool(tool)
		if err != nil {
			return sdk.ResponseNewParams{}, err
		}
		params.Tools = append(params.Tools, sdk.ToolUnionParam{OfFunction: &function})
	}

	// The charter goes in as a message rather than as the request's
	// instructions, which some models read after the input, where nothing of
	// it is reused.
	input := sdk.ResponseInputParam{sdk.ResponseInputItemParamOfMessage(
		sdk.ResponseInputMessageContentListParam{{OfInputText: &sdk.ResponseInputTextParam{Text: instructions}}},
		sdk.EasyInputMessageRoleDeveloper)}
	// A request that only populates the store has an opening and nothing to
	// follow it.
	if len(request.Messages) == 0 && len(opening) > 0 {
		input = append(input, sdk.ResponseInputItemParamOfMessage(opening, sdk.EasyInputMessageRoleUser))
	}
	ends := make([]func(), len(request.Messages))
	for i, message := range request.Messages {
		var ahead sdk.ResponseInputMessageContentListParam
		if i == 0 {
			if len(opening) > 0 && message.Role != inference.RoleUser {
				return sdk.ResponseNewParams{}, fmt.Errorf("an opening starts the first user message, and this request starts with a message from %q", message.Role)
			}
			ahead = opening
		}
		items, end, err := toItems(message, ahead)
		if err != nil {
			return sdk.ResponseNewParams{}, err
		}
		input = append(input, items...)
		ends[i] = end
	}

	// A request that offers tools may be followed by one that repeats it and
	// adds a turn. The end of this conversation is marked so that one reuses
	// it, and so is the end of the previous request's, where what this one
	// reuses was stored.
	if len(request.Tools) > 0 {
		for _, back := range []int{1, 3} {
			if back <= len(ends) && ends[len(ends)-back] != nil {
				ends[len(ends)-back]()
			}
		}
	}
	params.Input = sdk.ResponseNewParamsInputUnion{OfInputItemList: input}
	return params, nil
}

// Requests that begin alike are sent where what they share is stored, so the
// key is drawn from that beginning alone: the instructions, and the opening up
// to its first shared segment.
func cacheKey(instructions string, opening []inference.Segment) string {
	hash := sha256.New()
	hash.Write([]byte(instructions))
	for _, segment := range opening {
		hash.Write([]byte{0})
		hash.Write([]byte(segment.Text))
		if segment.Shared {
			break
		}
	}
	return hex.EncodeToString(hash.Sum(nil))[:32]
}

func toTool(tool inference.Tool) (sdk.FunctionToolParam, error) {
	var schema map[string]any
	if err := json.Unmarshal(tool.InputSchema, &schema); err != nil || schema == nil {
		return sdk.FunctionToolParam{}, fmt.Errorf("tool %s: its input schema is not a JSON object", tool.Name)
	}
	return sdk.FunctionToolParam{
		Name:        tool.Name,
		Description: openai.String(tool.Description),
		Parameters:  schema,
		Strict:      openai.Bool(false),
	}, nil
}

func toOpening(segments []inference.Segment) (sdk.ResponseInputMessageContentListParam, error) {
	parts := make(sdk.ResponseInputMessageContentListParam, 0, len(segments))
	shared := 0
	for _, segment := range segments {
		part := &sdk.ResponseInputTextParam{Text: segment.Text}
		if segment.Shared {
			shared++
			part.PromptCacheBreakpoint = sdk.NewResponseInputTextPromptCacheBreakpointParam()
		}
		parts = append(parts, sdk.ResponseInputContentUnionParam{OfInputText: part})
	}
	if shared > maxSharedMarks {
		return nil, fmt.Errorf("an opening may mark %d segments as shared, and this one marks %d", maxSharedMarks, shared)
	}
	return parts, nil
}

// One message becomes several items. What it returns besides marks the end of
// the message, where the last of them that can carry a mark ends.
func toItems(message inference.Message, ahead sdk.ResponseInputMessageContentListParam) (sdk.ResponseInputParam, func(), error) {
	if message.Role != inference.RoleUser && message.Role != inference.RoleAssistant {
		return nil, nil, fmt.Errorf("a message has the unknown role %q", message.Role)
	}
	// The model says whether its text is a final answer; it is not kept, so it
	// is told again from what the text came with.
	phase := sdk.EasyInputMessagePhaseFinalAnswer
	if slices.ContainsFunc(message.Content, func(block inference.Block) bool { return block.Kind == inference.BlockToolCall }) {
		phase = sdk.EasyInputMessagePhaseCommentary
	}

	var items sdk.ResponseInputParam
	var end func()
	text := slices.Clone(ahead)
	flush := func() {
		if len(text) > 0 {
			items = append(items, sdk.ResponseInputItemParamOfMessage(text, sdk.EasyInputMessageRoleUser))
			text = nil
		}
	}
	for _, block := range message.Content {
		switch block.Kind {
		case inference.BlockText:
			if message.Role == inference.RoleAssistant {
				item := sdk.ResponseInputItemParamOfMessage(block.Text, sdk.EasyInputMessageRoleAssistant)
				item.OfMessage.Phase = phase
				items = append(items, item)
				continue
			}
			part := &sdk.ResponseInputTextParam{Text: block.Text}
			text = append(text, sdk.ResponseInputContentUnionParam{OfInputText: part})
			end = func() { part.PromptCacheBreakpoint = sdk.NewResponseInputTextPromptCacheBreakpointParam() }
		case inference.BlockToolCall:
			flush()
			input := string(block.ToolCall.Input)
			if input == "" {
				input = "{}"
			}
			items = append(items, sdk.ResponseInputItemParamOfFunctionCall(input, block.ToolCall.ID, block.ToolCall.Name))
		case inference.BlockToolResult:
			flush()
			part := &sdk.ResponseInputTextContentParam{Text: toolOutput(block.ToolResult)}
			item := sdk.ResponseInputItemParamOfFunctionCallOutput(sdk.ResponseFunctionCallOutputItemListParam{{OfInputText: part}})
			item.OfFunctionCallOutput.CallID = openai.String(block.ToolResult.CallID)
			items = append(items, item)
			end = func() { part.PromptCacheBreakpoint = sdk.NewResponseInputTextContentPromptCacheBreakpointParam() }
		case inference.BlockReasoning:
			flush()
			reasoning, err := unseal(block.Reasoning)
			if err != nil {
				return nil, nil, err
			}
			items = append(items, reasoning)
		default:
			return nil, nil, fmt.Errorf("a message holds a block of unknown kind %q", block.Kind)
		}
	}
	flush()
	return items, end, nil
}

// A tool's output carries no flag for failure, so a failure says so itself.
func toolOutput(result inference.ToolResult) string {
	if result.IsError {
		return "Error: " + result.Content
	}
	return result.Content
}

func unseal(reasoning inference.Reasoning) (sdk.ResponseInputItemUnionParam, error) {
	var record struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(reasoning.Sealed, &record); err != nil || record.Type != "reasoning" {
		return sdk.ResponseInputItemUnionParam{}, errors.New("a reasoning block does not carry this provider's record")
	}
	return param.Override[sdk.ResponseInputItemUnionParam](reasoning.Sealed), nil
}

func fromResponse(answer *sdk.Response) (inference.Response, error) {
	if answer.Status != sdk.ResponseStatusCompleted && answer.Status != sdk.ResponseStatusIncomplete {
		return inference.Response{}, fmt.Errorf("the response ended as %q", answer.Status)
	}
	response := inference.Response{Usage: usageOf(answer.Usage)}
	refused, calls := false, false
	for _, item := range answer.Output {
		switch item.Type {
		case "reasoning":
			var summary []string
			for _, part := range item.AsReasoning().Summary {
				summary = append(summary, part.Text)
			}
			response.Content = append(response.Content, inference.Block{
				Kind:      inference.BlockReasoning,
				Reasoning: inference.Reasoning{Summary: strings.Join(summary, "\n\n"), Sealed: json.RawMessage(item.RawJSON())},
			})
		case "message":
			for _, part := range item.AsMessage().Content {
				switch part.Type {
				case "output_text":
					response.Content = append(response.Content, inference.Block{Kind: inference.BlockText, Text: part.Text})
				case "refusal":
					refused = true
					response.Content = append(response.Content, inference.Block{Kind: inference.BlockText, Text: part.Refusal})
				default:
					return inference.Response{}, fmt.Errorf("the model returned a message part of unknown type %q", part.Type)
				}
			}
		case "function_call":
			calls = true
			call := item.AsFunctionCall()
			response.Content = append(response.Content, inference.Block{
				Kind:     inference.BlockToolCall,
				ToolCall: inference.ToolCall{ID: call.CallID, Name: call.Name, Input: json.RawMessage(call.Arguments)},
			})
		default:
			return inference.Response{}, fmt.Errorf("the model returned an item of unknown type %q", item.Type)
		}
	}

	switch reason := answer.IncompleteDetails.Reason; {
	case reason == "max_output_tokens":
		response.Stop = inference.StopOutputLimit
	case refused, reason == "content_filter":
		response.Stop = inference.StopRefused
	case calls:
		response.Stop = inference.StopToolCalls
	default:
		response.Stop = inference.StopFinished
	}
	return response, nil
}

// The endpoint counts reused and stored input within its input; Panel keeps
// the three apart.
func usageOf(usage sdk.ResponseUsage) inference.Usage {
	cached := int(usage.InputTokensDetails.CachedTokens)
	stored := int(usage.InputTokensDetails.CacheWriteTokens)
	return inference.Usage{
		InputTokens:      max(int(usage.InputTokens)-cached-stored, 0),
		CachedTokens:     cached,
		CacheWriteTokens: stored,
		OutputTokens:     int(usage.OutputTokens),
	}
}

func add(a, b inference.Usage) inference.Usage {
	return inference.Usage{
		InputTokens:      a.InputTokens + b.InputTokens,
		CachedTokens:     a.CachedTokens + b.CachedTokens,
		CacheWriteTokens: a.CacheWriteTokens + b.CacheWriteTokens,
		OutputTokens:     a.OutputTokens + b.OutputTokens,
	}
}
