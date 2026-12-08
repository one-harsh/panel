package inference

import (
	"context"
	"encoding/json"
)

// One model request per call, and no tools run here: the caller runs what
// the model asked for. Nothing names a model provider, so a second one is a
// translation behind this interface.
type Provider interface {
	Complete(ctx context.Context, request Request) (Response, error)
}

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

type BlockKind string

const (
	BlockText       BlockKind = "text"
	BlockToolCall   BlockKind = "tool_call"
	BlockToolResult BlockKind = "tool_result"
)

type Block struct {
	Kind       BlockKind
	Text       string
	ToolCall   *ToolCall
	ToolResult *ToolResult
}

type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

type ToolResult struct {
	CallID  string
	Content string
	IsError bool
}

type Message struct {
	Role    Role
	Content []Block
}

type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

type Segment struct {
	Text string
	// This segment and everything before it is repeated verbatim by other
	// requests, which is what lets a provider reuse it.
	Shared bool
}

type Request struct {
	Model           string
	Opening         []Segment
	Messages        []Message
	Tools           []Tool
	MaxOutputTokens int
}

type StopReason string

const (
	StopFinished    StopReason = "finished"
	StopToolCalls   StopReason = "tool_calls"
	StopOutputLimit StopReason = "output_limit"
)

type Usage struct {
	InputTokens int
	// Kept apart from InputTokens: token economics is measured by that split.
	CachedTokens int
	OutputTokens int
}

type Response struct {
	Content []Block
	Stop    StopReason
	Usage   Usage
}
