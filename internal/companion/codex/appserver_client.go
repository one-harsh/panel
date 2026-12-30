package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/one-harsh/panel/internal/companion"
	"github.com/one-harsh/panel/internal/inference"
)

type appServerClient struct {
	send       *json.Encoder
	receive    *json.Decoder
	transcript bool
	pending    json.RawMessage
	callID     string
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *failure        `json:"error,omitempty"`
}

type failure struct {
	Message string `json:"message"`
}

func (f *failure) Error() string { return "Codex: " + f.Message }

func (s *appServerClient) read() (message, error) {
	var m message
	if err := s.receive.Decode(&m); err != nil {
		return m, fmt.Errorf("the App Server stopped: %w", err)
	}
	if m.Error != nil {
		return m, m.Error
	}
	return m, nil
}

func (s *appServerClient) request(id, method string, params any) (json.RawMessage, error) {
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	if err := s.send.Encode(message{ID: json.RawMessage(id), Method: method, Params: data}); err != nil {
		return nil, err
	}
	for {
		m, err := s.read()
		if err != nil {
			return nil, err
		}
		if m.ID == nil {
			continue
		}
		if string(m.ID) != id || m.Method != "" {
			return nil, errors.New("unexpected App Server reply")
		}
		return m.Result, nil
	}
}

func (s *appServerClient) start(a companion.Assignment, instructions string) error {
	if _, err := s.request("1", "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "panel", "version": "0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}); err != nil {
		return err
	}
	if err := s.send.Encode(message{Method: "initialized"}); err != nil {
		return err
	}
	var offered []map[string]any
	for _, tool := range a.Tools {
		offered = append(offered, map[string]any{"type": "function", "name": tool.Name, "description": tool.Description, "inputSchema": tool.InputSchema})
	}
	// HLD-Deviation (shared openings): each Specialist starts a fresh thread,
	// so waiting for the first answer doesn't warm the others' preamble cache.
	// TODO: Share the preamble across Specialists once App Server supports
	// forking a common thread with isolated dynamic tools.
	// https://github.com/openai/codex/issues/21796
	raw, err := s.request("2", "thread/start", map[string]any{
		"model": a.Model, "ephemeral": true, "isolatedDynamicTools": true, "environments": []string{},
		"approvalPolicy": "never", "dynamicTools": offered, "baseInstructions": a.Charter,
		"developerInstructions": instructions,
	})
	if err != nil {
		return err
	}
	var started struct {
		Thread               struct{ ID string }
		Model                string
		IsolatedDynamicTools bool
	}
	if err := json.Unmarshal(raw, &started); err != nil {
		return err
	}
	if started.Thread.ID == "" {
		return errors.New("the App Server started no thread")
	}
	if started.Model != a.Model {
		return fmt.Errorf("the App Server started %q, not %q", started.Model, a.Model)
	}
	// What Panel reads is data: a Codex too old to know the setting ignores it,
	// and the persona would then follow instructions and use tools of its own.
	if !started.IsolatedDynamicTools {
		return errors.New("this version of Codex cannot keep its own instructions and tools out of a review; update it")
	}
	var input strings.Builder
	for _, segment := range a.Opening {
		input.WriteString(segment.Text)
	}
	input.WriteString("\n")
	input.WriteString(a.Task)
	turn := map[string]any{"threadId": started.Thread.ID, "input": []map[string]string{{"type": "text", "text": input.String()}}}
	if a.Effort != "" {
		turn["effort"] = a.Effort
	}
	if a.Transcript {
		turn["summary"] = "auto"
	}
	data, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	return s.send.Encode(message{ID: json.RawMessage("3"), Method: "turn/start", Params: data})
}

func (s *appServerClient) reply(answer inference.ToolResult) error {
	if answer.CallID != s.callID {
		return errors.New("expected the pending tool result")
	}
	if err := s.send.Encode(map[string]any{"id": s.pending, "result": map[string]any{
		"success": !answer.IsError, "contentItems": []map[string]any{{"type": "inputText", "text": answer.Content}},
	}}); err != nil {
		return err
	}
	s.pending = nil
	return nil
}
