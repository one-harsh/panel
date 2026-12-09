package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/one-harsh/panel/internal/inference"
)

// A Box is one persona's tools, offered in a fixed order and run by name.
type Box struct {
	tools    []Tool
	finished func() bool
}

func NewBox(tools []Tool, finished func() bool) *Box {
	return &Box{tools: tools, finished: finished}
}

func (b *Box) Definitions() []inference.Tool {
	definitions := make([]inference.Tool, 0, len(b.tools))
	for _, tool := range b.tools {
		definitions = append(definitions, tool.Definition)
	}
	return definitions
}

func (b *Box) Kind(name string) (Kind, bool) {
	tool, ok := b.lookup(name)
	return tool.Kind, ok
}

func (b *Box) Run(ctx context.Context, name string, input json.RawMessage) (string, error) {
	tool, ok := b.lookup(name)
	if !ok {
		return "", fmt.Errorf("there is no tool named %q", name)
	}
	return tool.Run(ctx, input)
}

func (b *Box) Finished() bool {
	return b.finished()
}

func (b *Box) lookup(name string) (Tool, bool) {
	for _, tool := range b.tools {
		if tool.Definition.Name == name {
			return tool, true
		}
	}
	return Tool{}, false
}
