package companion

import "github.com/one-harsh/panel/internal/inference"

type Assignment struct {
	Persona    string
	Model      string
	Effort     string
	Charter    string
	Opening    []inference.Segment
	Task       string
	Tools      []inference.Tool
	Transcript bool `json:",omitempty"`
}

// Each reply advances one assignment to its next tool call, cumulative usage
// or end. When the assignment asks for a transcript, a reply can also carry the
// instructions the companion added, the model's text or a reasoning summary.
// Only Panel can say whether the persona finished.
type Event struct {
	Instructions string              `json:",omitempty"`
	Text         string              `json:",omitempty"`
	Summary      string              `json:",omitempty"`
	Call         *inference.ToolCall `json:",omitempty"`
	Usage        *inference.Usage    `json:",omitempty"`
	End          bool                `json:",omitempty"`
}

func (e Event) Valid() bool {
	if e.Call != nil && (e.Call.ID == "" || e.Call.Name == "") {
		return false
	}
	count := 0
	for _, present := range []bool{e.Instructions != "", e.Text != "", e.Summary != "", e.Call != nil, e.Usage != nil, e.End} {
		if present {
			count++
		}
	}
	return count == 1
}
