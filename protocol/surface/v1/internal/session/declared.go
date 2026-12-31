package session

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func on(flag *bool) bool { return flag != nil && *flag }

func broken(code int, format string, args ...any) error {
	return &jsonrpc.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func (s *Session) agreed() *surfacev1.Capabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.declared
}

// Both sides hold to what the contract's schema cannot say, so an adapter is
// protected from a caller that is not Panel.
func (s *Session) declaredParams(method string, params json.RawMessage) (json.RawMessage, error) {
	agreed := s.agreed()
	if method != surfacev1.MethodInitialize && agreed == nil {
		return nil, broken(jsonrpc.CodeInvalidRequest, "%s cannot be called before initialize is answered", method)
	}
	if method == surfacev1.MethodReadRecord && !on(agreed.Record) {
		return nil, broken(jsonrpc.CodeMethodNotFound, "%s cannot be called, since record was not declared", method)
	}
	if method == surfacev1.MethodReadPrevious && !on(agreed.PreviousReview) {
		return nil, broken(jsonrpc.CodeMethodNotFound, "%s cannot be called, since previous_review was not declared", method)
	}
	if method == surfacev1.MethodAcknowledge && !on(agreed.Acknowledge) {
		return nil, broken(jsonrpc.CodeMethodNotFound, "%s cannot be called, since it was not declared", method)
	}
	if (method == surfacev1.MethodReadMessage || method == surfacev1.MethodAnswer) && !on(agreed.Conversation) {
		return nil, broken(jsonrpc.CodeMethodNotFound, "%s cannot be called, since conversation was not declared", method)
	}
	if method != surfacev1.MethodPublish {
		return params, nil
	}
	left, err := undeclaredLeft(params, *agreed)
	if err != nil {
		return nil, broken(jsonrpc.CodeInvalidParams, "publish's parameters: %v", err)
	}
	return left, nil
}

func undeclaredLeft(params json.RawMessage, declared surfacev1.Capabilities) (json.RawMessage, error) {
	var publish surfacev1.PublishParams
	if err := json.Unmarshal(params, &publish); err != nil {
		return nil, err
	}
	actions := surfacev1.CapabilitiesActions{}
	if declared.Actions != nil {
		actions = *declared.Actions
	}
	publish.Actions.Approve = publish.Actions.Approve && on(actions.Approve)
	if !on(actions.RequestChanges) {
		publish.Actions.RequestChanges = surfacev1.ActionsRequestChangesLeave
	}
	if !on(actions.Check) {
		publish.Actions.Check = surfacev1.ActionsCheckNone
	}
	if declared.Reads == nil || !on(declared.Reads.Discussion) {
		for i := range publish.Review.Findings {
			publish.Review.Findings[i].AgreesWith = nil
		}
	}
	if !on(declared.Record) {
		publish.Record = nil
	}
	return json.Marshal(publish)
}

// Not offered is a field left out and absent is an empty one, and neither is
// taken for the other: the calling side drops what was not declared and
// refuses a declared read left out. The answering side sends a declared read
// left out as empty, since a Go adapter's empty list is omitted.
func (s *Session) declaredReads(method string, result json.RawMessage) (json.RawMessage, error) {
	if method != surfacev1.MethodReadChange {
		return result, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(result, &fields); err != nil {
		return nil, broken(jsonrpc.CodeInternalError, "read_change's result: %v", err)
	}
	declared, reads := s.agreed(), surfacev1.CapabilitiesReads{}
	if declared.Reads != nil {
		reads = *declared.Reads
	}
	for field, offers := range map[string]struct {
		capability string
		declared   bool
	}{
		"issues":     {"reads.issues", on(reads.Issues)},
		"discussion": {"reads.discussion", on(reads.Discussion)},
		"checks":     {"reads.checks", on(reads.Checks)},
		"answers":    {"conversation", on(declared.Conversation)},
	} {
		_, present := fields[field]
		switch {
		case !offers.declared:
			delete(fields, field)
		case present:
		case s.side == Answering:
			fields[field] = json.RawMessage("[]")
		default:
			return nil, broken(jsonrpc.CodeInternalError, "%s is declared but read_change left %s out", offers.capability, field)
		}
	}
	return json.Marshal(fields)
}

func declaration(method string, params, result json.RawMessage) (*surfacev1.Capabilities, error) {
	if method != surfacev1.MethodInitialize {
		return nil, nil
	}
	var asked surfacev1.InitializeParams
	var answered struct {
		Version      surfacev1.Version
		Capabilities surfacev1.Capabilities
	}
	if json.Unmarshal(params, &asked) != nil || json.Unmarshal(result, &answered) != nil {
		return nil, broken(jsonrpc.CodeInternalError, "initialize could not be read")
	}
	if !slices.Contains(asked.Versions, answered.Version) {
		return nil, broken(jsonrpc.CodeInternalError, "initialize answered version %q, which was not offered", answered.Version)
	}
	return &answered.Capabilities, nil
}

func (s *Session) record(declared *surfacev1.Capabilities) {
	if declared == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.declared = declared
}
