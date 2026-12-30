package messages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
)

// The provider takes four marks: two for the opening, and two for the
// conversation when another turn may follow.
const maxSharedMarks = 2

var _ inference.Provider = (*Provider)(nil)

type Sender interface {
	Send(ctx context.Context, params sdk.MessageNewParams) (*sdk.Message, error)
}

type Provider struct {
	sender Sender
	logger *logging.Logger
	retry  retry
}

// The SDK retries a failure the response's status names; one that arrives
// after the answer has begun, mid-stream, reaches Panel unretried.
type retry struct {
	attempts int
	backoff  time.Duration
}

var midStreamRetry = retry{attempts: 3, backoff: 2 * time.Second}

func New(sender Sender, logger *logging.Logger) *Provider {
	return &Provider{sender: sender, logger: logger, retry: midStreamRetry}
}

func (p *Provider) Complete(ctx context.Context, request inference.Request) (inference.Response, error) {
	params, err := toParams(request)
	if err != nil {
		return inference.Response{}, fmt.Errorf("model request: %w", err)
	}

	log := p.logger.WithContext(ctx)
	started := time.Now()
	message, err := p.send(ctx, params)
	if err != nil {
		return inference.Response{}, fmt.Errorf("model request: %w", err)
	}
	response, err := fromMessage(message)
	if err != nil {
		return inference.Response{}, fmt.Errorf("model response: %w", err)
	}

	usage := response.Usage
	log.Debug("model answered", append(
		logging.Tokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, usage.OutputTokens),
		logging.Duration(time.Since(started)))...)
	return response, nil
}

func (p *Provider) send(ctx context.Context, params sdk.MessageNewParams) (*sdk.Message, error) {
	log := p.logger.WithContext(ctx)
	var spent sdk.Usage
	for attempt := 1; ; attempt++ {
		message, err := p.sender.Send(ctx, params)
		if err == nil {
			// What a failed attempt spent before it failed is spent all the
			// same, so the persona's allowance is charged for it too.
			message.Usage.InputTokens += spent.InputTokens
			message.Usage.CacheReadInputTokens += spent.CacheReadInputTokens
			message.Usage.CacheCreationInputTokens += spent.CacheCreationInputTokens
			message.Usage.OutputTokens += spent.OutputTokens
			return message, nil
		}
		if message != nil {
			spent.InputTokens += message.Usage.InputTokens
			spent.CacheReadInputTokens += message.Usage.CacheReadInputTokens
			spent.CacheCreationInputTokens += message.Usage.CacheCreationInputTokens
			spent.OutputTokens += message.Usage.OutputTokens
		}
		classified := classify(ctx, err)
		if attempt >= p.retry.attempts || !retriedHere(classified) {
			var failed *inference.Error
			if errors.As(classified, &failed) {
				failed.Spent = usageOf(spent)
			}
			return nil, classified
		}
		wait := p.retry.backoff << (attempt - 1)
		log.Warn("model request failed, trying again", logging.Attempt(attempt), logging.Duration(wait), logging.Error(classified))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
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
	var answered *sdk.Error
	if !errors.As(err, &answered) {
		return true
	}
	switch status := answered.StatusCode; {
	case status == http.StatusRequestTimeout, status == http.StatusConflict,
		status == http.StatusTooManyRequests, status >= http.StatusInternalServerError:
		return false
	default:
		return true
	}
}

func classify(ctx context.Context, err error) error {
	// A response that never started also reads as a deadline exceeded, so only
	// the caller's own context says that the caller gave up.
	if ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return err
	}
	var failed *sdk.Error
	if !errors.As(err, &failed) {
		return &inference.Error{Kind: inference.ErrorTransient, Err: err}
	}
	// The error's type says what failed whatever status carries it, such as
	// an error event that arrives mid-stream after a successful status.
	switch failed.Type() {
	case sdk.ErrorTypeAPIError, sdk.ErrorTypeOverloadedError, sdk.ErrorTypeTimeoutError:
		return &inference.Error{Kind: inference.ErrorTransient, Err: err}
	case sdk.ErrorTypeRateLimitError:
		return &inference.Error{Kind: inference.ErrorRateLimited, Err: err}
	}
	switch status := failed.StatusCode; {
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

func toParams(request inference.Request) (sdk.MessageNewParams, error) {
	params := sdk.MessageNewParams{
		Model:     request.Model,
		MaxTokens: int64(request.MaxOutputTokens),
		Thinking: sdk.ThinkingConfigParamUnion{OfAdaptive: &sdk.ThinkingConfigAdaptiveParam{
			Display: sdk.ThinkingConfigAdaptiveDisplaySummarized,
		}},
	}
	if request.Effort != "" {
		params.OutputConfig = sdk.OutputConfigParam{Effort: sdk.OutputConfigEffort(request.Effort)}
	}

	// Every persona has instructions, and a request without them, such as one
	// populating the store, would store a beginning no persona's request shares.
	instructions := request.Instructions.String()
	if strings.TrimSpace(instructions) == "" {
		return sdk.MessageNewParams{}, errors.New("a request carries Panel's instructions")
	}
	params.System = []sdk.TextBlockParam{{Text: instructions}}

	opening, err := toOpening(request.Opening)
	if err != nil {
		return sdk.MessageNewParams{}, err
	}

	for _, tool := range request.Tools {
		param, err := toTool(tool)
		if err != nil {
			return sdk.MessageNewParams{}, err
		}
		params.Tools = append(params.Tools, sdk.ToolUnionParam{OfTool: &param})
	}

	// A request that only populates the store has an opening and nothing to
	// follow it.
	if len(request.Messages) == 0 && len(opening) > 0 {
		params.Messages = append(params.Messages, sdk.NewUserMessage(opening...))
	}
	for i, message := range request.Messages {
		var ahead []sdk.ContentBlockParamUnion
		if i == 0 {
			if len(opening) > 0 && message.Role != inference.RoleUser {
				return sdk.MessageNewParams{}, fmt.Errorf("an opening starts the first user message, and this request starts with a message from %q", message.Role)
			}
			ahead = opening
		}
		param, err := toMessage(message, ahead)
		if err != nil {
			return sdk.MessageNewParams{}, err
		}
		params.Messages = append(params.Messages, param)
	}

	// A request that offers tools may be followed by one that repeats it and
	// adds a turn. The end of this conversation is marked so that one reuses
	// it, and so is the end of the previous request's, because the provider
	// looks back only about twenty blocks from a mark and one turn of parallel
	// reads can add that many.
	if len(request.Tools) > 0 {
		for _, back := range []int{1, 3} {
			if back <= len(params.Messages) {
				markEnd(params.Messages[len(params.Messages)-back])
			}
		}
	}
	return params, nil
}

func markEnd(message sdk.MessageParam) {
	var content []sdk.ContentBlockParamUnion
	switch {
	case message.OfUser != nil:
		content = message.OfUser.Content
	case message.OfAssistant != nil:
		content = message.OfAssistant.Content
	}
	for i := len(content) - 1; i >= 0; i-- {
		if mark := content[i].GetCacheControl(); mark != nil {
			*mark = sdk.NewCacheControlEphemeralParam()
			return
		}
	}
}

func toTool(tool inference.Tool) (sdk.ToolParam, error) {
	var schema map[string]any
	if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
		return sdk.ToolParam{}, fmt.Errorf("tool %s: its input schema is not a JSON object: %w", tool.Name, err)
	}
	input := sdk.ToolInputSchemaParam{Properties: schema["properties"]}
	if required, ok := schema["required"].([]any); ok {
		for _, name := range required {
			text, ok := name.(string)
			if !ok {
				return sdk.ToolParam{}, fmt.Errorf("tool %s: a required property is not a name", tool.Name)
			}
			input.Required = append(input.Required, text)
		}
	}
	delete(schema, "properties")
	delete(schema, "required")
	delete(schema, "type")
	if len(schema) > 0 {
		input.ExtraFields = schema
	}
	return sdk.ToolParam{
		Name:        tool.Name,
		Description: sdk.String(tool.Description),
		InputSchema: input,
	}, nil
}

func toOpening(segments []inference.Segment) ([]sdk.ContentBlockParamUnion, error) {
	blocks := make([]sdk.ContentBlockParamUnion, 0, len(segments))
	shared := 0
	for _, segment := range segments {
		block := sdk.NewTextBlock(segment.Text)
		if segment.Shared {
			shared++
			block.OfText.CacheControl = sdk.NewCacheControlEphemeralParam()
		}
		blocks = append(blocks, block)
	}
	if shared > maxSharedMarks {
		return nil, fmt.Errorf("an opening may mark %d segments as shared, and this one marks %d", maxSharedMarks, shared)
	}
	return blocks, nil
}

func toMessage(message inference.Message, ahead []sdk.ContentBlockParamUnion) (sdk.MessageParam, error) {
	blocks := make([]sdk.ContentBlockParamUnion, 0, len(ahead)+len(message.Content))
	blocks = append(blocks, ahead...)
	for _, block := range message.Content {
		switch block.Kind {
		case inference.BlockText:
			blocks = append(blocks, sdk.NewTextBlock(block.Text))
		case inference.BlockToolCall:
			input := block.ToolCall.Input
			if len(input) == 0 {
				input = json.RawMessage("{}")
			}
			blocks = append(blocks, sdk.NewToolUseBlock(block.ToolCall.ID, input, block.ToolCall.Name))
		case inference.BlockToolResult:
			blocks = append(blocks, sdk.NewToolResultBlock(block.ToolResult.CallID, block.ToolResult.Content, block.ToolResult.IsError))
		case inference.BlockReasoning:
			reasoning, err := unseal(block.Reasoning)
			if err != nil {
				return sdk.MessageParam{}, err
			}
			blocks = append(blocks, reasoning)
		default:
			return sdk.MessageParam{}, fmt.Errorf("a message holds a block of unknown kind %q", block.Kind)
		}
	}

	switch message.Role {
	case inference.RoleUser:
		return sdk.NewUserMessage(blocks...), nil
	case inference.RoleAssistant:
		return sdk.NewAssistantMessage(blocks...), nil
	default:
		return sdk.MessageParam{}, fmt.Errorf("a message has the unknown role %q", message.Role)
	}
}

type sealed struct {
	Signature string `json:"signature,omitempty"`
	Thinking  string `json:"thinking,omitempty"`
	Redacted  string `json:"redacted,omitempty"`
}

func seal(record sealed) (json.RawMessage, error) {
	return json.Marshal(record)
}

func unseal(reasoning inference.Reasoning) (sdk.ContentBlockParamUnion, error) {
	var record sealed
	if err := json.Unmarshal(reasoning.Sealed, &record); err != nil {
		return sdk.ContentBlockParamUnion{}, fmt.Errorf("a reasoning block does not carry this provider's record: %w", err)
	}
	if record.Redacted != "" {
		return sdk.NewRedactedThinkingBlock(record.Redacted), nil
	}
	// An endpoint that does not sign its reasoning does not check it either,
	// so an unsigned record goes back as it came; only an empty one is foreign.
	if record.Signature == "" && record.Thinking == "" {
		return sdk.ContentBlockParamUnion{}, errors.New("a reasoning block does not carry this provider's record")
	}
	return sdk.NewThinkingBlock(record.Signature, record.Thinking), nil
}

func fromMessage(message *sdk.Message) (inference.Response, error) {
	response := inference.Response{
		Usage: usageOf(message.Usage),
	}

	switch message.StopReason {
	case sdk.StopReasonEndTurn, sdk.StopReasonStopSequence:
		response.Stop = inference.StopFinished
	case sdk.StopReasonToolUse:
		response.Stop = inference.StopToolCalls
	case sdk.StopReasonMaxTokens, sdk.StopReasonModelContextWindowExceeded:
		response.Stop = inference.StopOutputLimit
	case sdk.StopReasonRefusal:
		response.Stop = inference.StopRefused
	default:
		// Populating the store for a shared opening generates nothing, so it
		// stops for no reason at all.
		if message.StopReason != "" || len(message.Content) > 0 {
			return inference.Response{}, fmt.Errorf("the model stopped for the unknown reason %q", message.StopReason)
		}
		response.Stop = inference.StopFinished
	}

	for _, block := range message.Content {
		switch variant := block.AsAny().(type) {
		case sdk.TextBlock:
			response.Content = append(response.Content, inference.Block{Kind: inference.BlockText, Text: variant.Text})
		case sdk.ToolUseBlock:
			response.Content = append(response.Content, inference.Block{
				Kind:     inference.BlockToolCall,
				ToolCall: inference.ToolCall{ID: variant.ID, Name: variant.Name, Input: variant.Input},
			})
		case sdk.ThinkingBlock:
			record, err := seal(sealed{Signature: variant.Signature, Thinking: variant.Thinking})
			if err != nil {
				return inference.Response{}, err
			}
			response.Content = append(response.Content, inference.Block{
				Kind:      inference.BlockReasoning,
				Reasoning: inference.Reasoning{Summary: variant.Thinking, Sealed: record},
			})
		case sdk.RedactedThinkingBlock:
			record, err := seal(sealed{Redacted: variant.Data})
			if err != nil {
				return inference.Response{}, err
			}
			response.Content = append(response.Content, inference.Block{
				Kind:      inference.BlockReasoning,
				Reasoning: inference.Reasoning{Sealed: record},
			})
		default:
			return inference.Response{}, fmt.Errorf("the model returned a block of unknown type %q", block.Type)
		}
	}
	return response, nil
}

func usageOf(usage sdk.Usage) inference.Usage {
	return inference.Usage{
		InputTokens:      int(usage.InputTokens),
		CachedTokens:     int(usage.CacheReadInputTokens),
		CacheWriteTokens: int(usage.CacheCreationInputTokens),
		OutputTokens:     int(usage.OutputTokens),
	}
}
