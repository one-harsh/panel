package responses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	openai "github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/packages/param"
	sdk "github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"

	"github.com/one-harsh/panel/internal/inference"
)

type Sender interface {
	Send(ctx context.Context, params sdk.ResponseNewParams) (*sdk.Response, error)
}

func toParams(request inference.Request) (sdk.ResponseNewParams, error) {
	// Every persona has instructions, and a request without them would store
	// a beginning no persona's request shares.
	instructions := request.Instructions.String()
	if strings.TrimSpace(instructions) == "" {
		return sdk.ResponseNewParams{}, errors.New("a request carries Panel's instructions")
	}

	params := sdk.ResponseNewParams{
		Model:           request.Model,
		MaxOutputTokens: openai.Int(int64(request.MaxOutputTokens)),
		// Panel sends each persona's reasoning back itself, so the endpoint
		// keeps nothing of a review.
		Store:   openai.Bool(false),
		Include: []sdk.ResponseIncludable{sdk.ResponseIncludableReasoningEncryptedContent},
	}
	if request.Effort != "" {
		params.Reasoning.Effort = shared.ReasoningEffort(request.Effort)
	}

	opening := toOpening(request.Opening)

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
	for i, message := range request.Messages {
		var ahead sdk.ResponseInputMessageContentListParam
		if i == 0 {
			if len(opening) > 0 && message.Role != inference.RoleUser {
				return sdk.ResponseNewParams{}, fmt.Errorf("an opening starts the first user message, and this request starts with a message from %q", message.Role)
			}
			ahead = opening
		}
		items, err := toItems(message, ahead)
		if err != nil {
			return sdk.ResponseNewParams{}, err
		}
		input = append(input, items...)
	}
	params.Input = sdk.ResponseNewParamsInputUnion{OfInputItemList: input}
	return params, nil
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

func toOpening(segments []inference.Segment) sdk.ResponseInputMessageContentListParam {
	parts := make(sdk.ResponseInputMessageContentListParam, 0, len(segments))
	for _, segment := range segments {
		parts = append(parts, sdk.ResponseInputContentUnionParam{OfInputText: &sdk.ResponseInputTextParam{Text: segment.Text}})
	}
	return parts
}

func toItems(message inference.Message, ahead sdk.ResponseInputMessageContentListParam) (sdk.ResponseInputParam, error) {
	if message.Role != inference.RoleUser && message.Role != inference.RoleAssistant {
		return nil, fmt.Errorf("a message has the unknown role %q", message.Role)
	}
	// The model says whether its text is a final answer; it is not kept, so it
	// is told again from what the text came with.
	phase := sdk.EasyInputMessagePhaseFinalAnswer
	if slices.ContainsFunc(message.Content, func(block inference.Block) bool { return block.Kind == inference.BlockToolCall }) {
		phase = sdk.EasyInputMessagePhaseCommentary
	}

	var items sdk.ResponseInputParam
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
			text = append(text, sdk.ResponseInputContentUnionParam{OfInputText: &sdk.ResponseInputTextParam{Text: block.Text}})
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
		case inference.BlockReasoning:
			flush()
			reasoning, err := unseal(block.Reasoning)
			if err != nil {
				return nil, err
			}
			items = append(items, reasoning)
		default:
			return nil, fmt.Errorf("a message holds a block of unknown kind %q", block.Kind)
		}
	}
	flush()
	return items, nil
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
