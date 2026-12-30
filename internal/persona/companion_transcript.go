package persona

import (
	"time"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/logging"
)

// Group calls and results by usage report. A delayed report can
// put parts of two model replies in the same entry.
type companionTranscript struct {
	sink       Transcript
	assignment Assignment
	log        *logging.BoundLogger
	tools      []string
	turn       int
	reply      []inference.Block
	results    []inference.Block
}

func (t *companionTranscript) record(entry Entry) {
	entry.At = time.Now()
	t.assignment.record(t.sink, t.log, entry)
}

func (t *companionTranscript) start(instructions string) {
	charter := t.assignment.Charter.String()
	if instructions != "" {
		charter += "\n\n" + instructions
	}
	t.record(Entry{
		Event: EventStart, Model: t.assignment.Model, Charter: charter,
		Opening: openingText(t.assignment.Opening), Tools: t.tools,
	})
	t.turn = 1
	t.record(Entry{Event: EventSent, Turn: t.turn, Blocks: []Block{{Kind: inference.BlockText, Text: t.assignment.Task}}})
}

func (t *companionTranscript) observe(event companion.Event) {
	// Tool results can contain entire files. Skip buffering them
	// when the operator has disabled transcripts.
	if t.sink == nil {
		return
	}
	if t.turn == 0 {
		t.start(event.Instructions)
	}
	switch {
	case event.Text != "":
		t.reply = append(t.reply, inference.Block{Kind: inference.BlockText, Text: event.Text})
	case event.Summary != "":
		t.reply = append(t.reply, inference.Block{Kind: inference.BlockReasoning, Reasoning: inference.Reasoning{Summary: event.Summary}})
	case event.Call != nil:
		t.reply = append(t.reply, inference.Block{Kind: inference.BlockToolCall, ToolCall: *event.Call})
	}
}

func (t *companionTranscript) answered(result inference.Block) {
	if t.sink == nil {
		return
	}
	t.results = append(t.results, result)
}

func (t *companionTranscript) used(total, previous inference.Usage) {
	if t.sink == nil {
		return
	}
	if t.turn == 0 {
		t.start("")
	}
	t.flush(&Usage{
		InputTokens:      total.InputTokens - previous.InputTokens,
		CachedTokens:     total.CachedTokens - previous.CachedTokens,
		CacheWriteTokens: total.CacheWriteTokens - previous.CacheWriteTokens,
		OutputTokens:     total.OutputTokens - previous.OutputTokens,
	})
}

func (t *companionTranscript) flush(usage *Usage) {
	if len(t.reply) == 0 && usage == nil {
		return
	}
	received := Entry{Event: EventReceived, Turn: t.turn, Blocks: blocksOf(t.reply), Usage: usage}
	if len(t.results) > 0 {
		received.Stop = inference.StopToolCalls
	} else if usage != nil {
		received.Stop = inference.StopFinished
	}
	t.record(received)
	t.turn++
	if len(t.results) > 0 {
		t.record(Entry{Event: EventSent, Turn: t.turn, Blocks: blocksOf(t.results)})
	}
	t.reply, t.results = nil, nil
}

func (t *companionTranscript) end(result Result, err error) {
	if t.sink == nil {
		return
	}
	if t.turn == 0 {
		t.start("")
	}
	t.flush(nil)
	// A cancelled review has no end to record, as in Runner.
	if err != nil {
		return
	}
	t.record(Entry{Event: EventEnd, Finished: result.Finished, Shortfall: result.Shortfall, Usage: usageOf(result.Usage)})
}
