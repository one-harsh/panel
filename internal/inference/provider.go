package inference

import (
	"context"
	"encoding/json"

	"github.com/one-harsh/panel/internal/inference/instruction"
)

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
	BlockReasoning  BlockKind = "reasoning"
)

type Block struct {
	Kind       BlockKind
	Text       string
	ToolCall   ToolCall
	ToolResult ToolResult
	Reasoning  Reasoning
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

type Reasoning struct {
	Summary string
	// A provider checks that its reasoning comes back exactly as it gave it, so
	// this is the provider's own record, returned untouched and never read.
	Sealed json.RawMessage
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
	Model        string
	Instructions instruction.Text
	// The start of the first user message, ahead of that message's own
	// content: reviewed material goes here and never in Instructions.
	Opening         []Segment
	Messages        []Message
	Tools           []Tool
	MaxOutputTokens int
	// How long the model reasons before it answers: low, medium or high.
	// Empty leaves it to the provider's default.
	Effort string
}

type StopReason string

const (
	StopFinished    StopReason = "finished"
	StopToolCalls   StopReason = "tool_calls"
	StopOutputLimit StopReason = "output_limit"
	StopRefused     StopReason = "refused"
)

type Usage struct {
	InputTokens int
	// Kept apart from InputTokens: token economics is measured by that split.
	// Storing an opening for reuse costs more than reading it plainly, and
	// reusing it costs far less.
	CachedTokens     int
	CacheWriteTokens int
	OutputTokens     int
}

type Response struct {
	Content []Block
	Stop    StopReason
	Usage   Usage
}

type ErrorKind string

const (
	ErrorTransient   ErrorKind = "transient"
	ErrorRateLimited ErrorKind = "rate_limited"
	ErrorRejected    ErrorKind = "rejected"
	ErrorInvalid     ErrorKind = "invalid"
)

// A provider has already retried what is worth retrying, so this is the
// request's final answer; its kind says whether asking again later could help.
type Error struct {
	Kind ErrorKind
	Err  error
	// What the failed attempts spent before failing: spent all the same.
	Spent Usage
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Err.Error() }

func (e *Error) Unwrap() error { return e.Err }
