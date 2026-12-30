package companion

import "github.com/one-harsh/panel/internal/inference"

type Assignment struct {
	Persona string
	Model   string
	Effort  string
	Charter string
	Opening []inference.Segment
	Task    string
	Tools   []inference.Tool
}

// Each reply advances one assignment to its next tool call, cumulative usage
// or end. Only Panel can say whether the persona finished.
type Event struct {
	Call  *inference.ToolCall `json:",omitempty"`
	Usage *inference.Usage    `json:",omitempty"`
	End   bool                `json:",omitempty"`
}

func (e Event) Valid() bool {
	switch {
	case e.Call != nil:
		return e.Usage == nil && !e.End && e.Call.ID != "" && e.Call.Name != ""
	case e.Usage != nil:
		return !e.End
	default:
		return e.End
	}
}
