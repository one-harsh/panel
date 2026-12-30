package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
)

func (s *appServerClient) next() (companion.Event, error) {
	for {
		m, err := s.read()
		if err != nil {
			return companion.Event{}, err
		}
		switch m.Method {
		case "":
			if string(m.ID) != "3" {
				return companion.Event{}, errors.New("unexpected turn reply")
			}
		case "item/completed":
			if !s.transcript {
				continue
			}
			var completed struct {
				Item struct {
					Type    string
					Text    string
					Summary []string
				}
			}
			if err := json.Unmarshal(m.Params, &completed); err != nil {
				return companion.Event{}, err
			}
			item := completed.Item
			switch item.Type {
			case "agentMessage":
				if item.Text != "" {
					return companion.Event{Text: item.Text}, nil
				}
			case "reasoning":
				if summary := strings.Join(item.Summary, "\n\n"); summary != "" {
					return companion.Event{Summary: summary}, nil
				}
			}
		case "item/tool/call":
			var call struct {
				CallID, Tool string
				Arguments    json.RawMessage
			}
			if err := json.Unmarshal(m.Params, &call); err != nil {
				return companion.Event{}, err
			}
			if m.ID == nil || call.CallID == "" {
				return companion.Event{}, errors.New("tool call without an id")
			}
			s.pending, s.callID = m.ID, call.CallID
			return companion.Event{Call: &inference.ToolCall{ID: call.CallID, Name: call.Tool, Input: call.Arguments}}, nil
		case "thread/tokenUsage/updated":
			// Codex can hold this update until the tool result is sent.
			// Waiting for it before replying would stall both sides.
			var update struct {
				TokenUsage struct {
					Total struct{ InputTokens, CachedInputTokens, OutputTokens int }
				}
			}
			if err := json.Unmarshal(m.Params, &update); err != nil {
				return companion.Event{}, err
			}
			total := update.TokenUsage.Total
			return companion.Event{Usage: &inference.Usage{
				InputTokens:  total.InputTokens - total.CachedInputTokens,
				CachedTokens: total.CachedInputTokens, OutputTokens: total.OutputTokens,
			}}, nil
		case "turn/completed":
			var completed struct {
				Turn struct {
					Status string
					Error  *failure
				}
			}
			if err := json.Unmarshal(m.Params, &completed); err != nil {
				return companion.Event{}, err
			}
			if completed.Turn.Error != nil {
				return companion.Event{}, completed.Turn.Error
			}
			if completed.Turn.Status != "completed" {
				return companion.Event{}, fmt.Errorf("the App Server ended the turn as %q", completed.Turn.Status)
			}
			return companion.Event{End: true}, nil
		default:
			if m.ID != nil {
				return companion.Event{}, errors.New("unexpected App Server request")
			}
		}
	}
}
