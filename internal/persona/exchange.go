package persona

import "github.com/one-harsh/panel/internal/inference"

// What a persona and Panel have said, in the order a provider takes it: what
// the model sent comes back untouched, and Panel adds only at the tail.
type exchange struct {
	messages []inference.Message
	// What Panel has added since the last request, for the transcript.
	unsent []inference.Block
}

func (e *exchange) say(text string) {
	e.add(inference.Block{Kind: inference.BlockText, Text: text})
}

// Harness text joins the newest user message, so turns keep alternating.
// That message is unsent, and what earlier requests stored for reuse stays as
// it was, except after an empty reply, which adds no message of its own.
func (e *exchange) add(block inference.Block) {
	e.unsent = append(e.unsent, block)
	if n := len(e.messages); n > 0 && e.messages[n-1].Role == inference.RoleUser {
		e.messages[n-1].Content = append(e.messages[n-1].Content, block)
		return
	}
	e.messages = append(e.messages, inference.Message{Role: inference.RoleUser, Content: []inference.Block{block}})
}

// A provider rejects an assistant message with nothing in it.
func (e *exchange) reply(content []inference.Block) {
	if len(content) > 0 {
		e.messages = append(e.messages, inference.Message{Role: inference.RoleAssistant, Content: content})
	}
}

func (e *exchange) sent() []inference.Block {
	sent := e.unsent
	e.unsent = nil
	return sent
}
