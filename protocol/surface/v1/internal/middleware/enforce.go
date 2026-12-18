package middleware

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

func on(flag *bool) bool { return flag != nil && *flag }

func broken(code int, format string, args ...any) error {
	return &jsonrpc.Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// What the contract's schema cannot say: nothing but initialize until it is
// answered, at a version that was offered; no undeclared action goes out; and
// a read is present exactly when it was declared. Both sides hold to it, so an
// adapter is protected from a caller that is not Panel. Each call to Enforce
// holds one session.
func Enforce(at Side) jsonrpc.Middleware {
	var mu sync.Mutex
	var declared *surfacev1.Capabilities
	return func(next jsonrpc.Handler) jsonrpc.Handler {
		return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
			mu.Lock()
			agreed := declared
			mu.Unlock()
			if call.Method != surfacev1.MethodInitialize && agreed == nil {
				return nil, broken(jsonrpc.CodeInvalidRequest, "%s cannot be called before initialize is answered", call.Method)
			}
			if call.Method == surfacev1.MethodPublish {
				var err error
				if call.Params, err = undeclaredLeft(call.Params, *agreed); err != nil {
					return nil, broken(jsonrpc.CodeInvalidParams, "publish's parameters: %v", err)
				}
			}
			result, err := next(ctx, call)
			switch {
			case err != nil:
				return nil, err
			case call.Method == surfacev1.MethodInitialize:
				var asked surfacev1.InitializeParams
				var answered struct {
					Version      surfacev1.Version
					Capabilities surfacev1.Capabilities
				}
				if json.Unmarshal(call.Params, &asked) != nil || json.Unmarshal(result, &answered) != nil {
					return nil, broken(jsonrpc.CodeInternalError, "initialize could not be read")
				}
				if !slices.Contains(asked.Versions, answered.Version) {
					return nil, broken(jsonrpc.CodeInternalError, "initialize answered version %q, which was not offered", answered.Version)
				}
				mu.Lock()
				declared = &answered.Capabilities
				mu.Unlock()
			case call.Method == surfacev1.MethodReadChange:
				return readsDeclared(result, *agreed, at)
			}
			return result, nil
		}
	}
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
	return json.Marshal(publish)
}

// Not offered is a field left out and absent is an empty one, and neither is
// taken for the other: the calling side drops what was not declared and
// refuses a declared read left out. The answering side sends a declared read
// left out as empty, since a Go adapter's empty list is omitted.
func readsDeclared(result json.RawMessage, declared surfacev1.Capabilities, at Side) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(result, &fields); err != nil {
		return nil, broken(jsonrpc.CodeInternalError, "read_change's result: %v", err)
	}
	reads := surfacev1.CapabilitiesReads{}
	if declared.Reads != nil {
		reads = *declared.Reads
	}
	for field, offered := range map[string]bool{"issues": on(reads.Issues), "discussion": on(reads.Discussion), "checks": on(reads.Checks)} {
		_, present := fields[field]
		switch {
		case !offered:
			delete(fields, field)
		case present:
		case at == Answering:
			fields[field] = json.RawMessage("[]")
		default:
			return nil, broken(jsonrpc.CodeInternalError, "reads.%s is declared but read_change left %s out", field, field)
		}
	}
	return json.Marshal(fields)
}
