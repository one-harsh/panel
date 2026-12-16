package persona

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/review"
)

// A transcript holds the code under review, so a persona writes one only
// when the operator has configured where it goes.
type Transcript interface {
	Record(entry Entry) error
}

type Event string

const (
	EventStart     Event = "start"
	EventSent      Event = "sent"
	EventReceived  Event = "received"
	EventEnd       Event = "end"
	EventKeepAlive Event = "keep_alive"
)

// Sent entries hold what Panel added to the conversation since the previous
// request, and received entries hold the model's reply, so a persona's whole
// conversation is its start entry followed by those in turn.
type Entry struct {
	At        time.Time            `json:"at"`
	Event     Event                `json:"event"`
	Persona   string               `json:"persona"`
	Lens      review.Lens          `json:"lens,omitempty"`
	Partition review.PartitionID   `json:"partition,omitempty"`
	Turn      int                  `json:"turn,omitempty"`
	Model     string               `json:"model,omitempty"`
	Charter   string               `json:"charter,omitempty"`
	Opening   []string             `json:"opening,omitempty"`
	Tools     []string             `json:"tools,omitempty"`
	Blocks    []Block              `json:"blocks,omitempty"`
	Stop      inference.StopReason `json:"stop,omitempty"`
	Usage     *Usage               `json:"usage,omitempty"`
	Finished  bool                 `json:"finished,omitempty"`
	Shortfall string               `json:"shortfall,omitempty"`
}

// A provider's sealed reasoning record is left out: it is the provider's to
// read, and its readable part is already in Text.
type Block struct {
	Kind    inference.BlockKind `json:"kind"`
	Text    string              `json:"text,omitempty"`
	CallID  string              `json:"call_id,omitempty"`
	Tool    string              `json:"tool,omitempty"`
	Input   json.RawMessage     `json:"input,omitempty"`
	IsError bool                `json:"is_error,omitempty"`
}

type Usage struct {
	InputTokens      int `json:"input_tokens"`
	CachedTokens     int `json:"cached_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
	OutputTokens     int `json:"output_tokens"`
}

func usageOf(usage inference.Usage) *Usage {
	return &Usage{
		InputTokens:      usage.InputTokens,
		CachedTokens:     usage.CachedTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		OutputTokens:     usage.OutputTokens,
	}
}

func openingText(opening []inference.Segment) []string {
	texts := make([]string, 0, len(opening))
	for _, segment := range opening {
		texts = append(texts, segment.Text)
	}
	return texts
}

func blocksOf(content []inference.Block) []Block {
	blocks := make([]Block, 0, len(content))
	for _, block := range content {
		switch block.Kind {
		case inference.BlockText:
			blocks = append(blocks, Block{Kind: block.Kind, Text: block.Text})
		case inference.BlockReasoning:
			blocks = append(blocks, Block{Kind: block.Kind, Text: block.Reasoning.Summary})
		case inference.BlockToolCall:
			blocks = append(blocks, Block{Kind: block.Kind, CallID: block.ToolCall.ID, Tool: block.ToolCall.Name, Input: block.ToolCall.Input})
		case inference.BlockToolResult:
			blocks = append(blocks, Block{Kind: block.Kind, CallID: block.ToolResult.CallID, Text: block.ToolResult.Content, IsError: block.ToolResult.IsError})
		}
	}
	return blocks
}

// A TranscriptFile is one review's transcript, one JSON entry per line.
// Personas run in parallel and share it, so each entry is written whole
// before the next.
type TranscriptFile struct {
	mu   sync.Mutex
	file *os.File
}

// The file must not exist yet: a review never writes over another's
// transcript. Only its owner may read it, since it holds the code under
// review.
func CreateTranscriptFile(path string) (*TranscriptFile, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fmt.Errorf("transcript: %w", err)
	}
	return &TranscriptFile{file: file}, nil
}

func (f *TranscriptFile) Record(entry Entry) error {
	line, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("transcript: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.file == nil {
		return errors.New("transcript: the file is closed")
	}
	if _, err := f.file.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("transcript: %w", err)
	}
	return nil
}

func (f *TranscriptFile) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.file == nil {
		return nil
	}
	err := f.file.Close()
	f.file = nil
	return err
}
