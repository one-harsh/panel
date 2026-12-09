package tools

import (
	"context"
	"encoding/json"

	"github.com/one-harsh/panel/internal/inference"
)

type Kind string

const (
	KindRead    Kind = "read"
	KindDeclare Kind = "declare"
)

// An error from Run is the model's to read, so it says what went wrong in
// terms the model can act on.
type Tool struct {
	Definition inference.Tool
	Kind       Kind
	Run        func(ctx context.Context, input json.RawMessage) (string, error)
}

func Decode(input json.RawMessage, into any) error {
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	return json.Unmarshal(input, into)
}
