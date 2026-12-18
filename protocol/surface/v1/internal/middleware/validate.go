package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/one-harsh/panel/protocol/jsonrpc"
	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

type schemas struct{ params, results map[string]*jsonschema.Schema }

const location = "urn:panel:surface-protocol"

// Each method's parameters and result are read from the OpenRPC document
// itself, so what is checked is the contract and never a copy of it. OpenRPC
// names each parameter apart and a request carries them as one object, so
// each method's object is added beside the document's shapes, pointing at
// the parameters' own schemas.
var compiled = sync.OnceValues(func() (schemas, error) {
	var listed struct {
		Methods []struct {
			Name   string
			Params []struct {
				Name     string
				Required bool
			}
		}
	}
	document := surfacev1.Document()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(document))
	if err != nil {
		return schemas{}, err
	}
	if err := json.Unmarshal(document, &listed); err != nil {
		return schemas{}, err
	}
	objects := map[string]any{}
	for i, m := range listed.Methods {
		properties, required := map[string]any{}, []any{}
		for j, param := range m.Params {
			properties[param.Name] = map[string]any{"$ref": "#/methods/" + strconv.Itoa(i) + "/params/" + strconv.Itoa(j) + "/schema"}
			if param.Required {
				required = append(required, param.Name)
			}
		}
		objects[m.Name] = map[string]any{"type": "object", "required": required, "properties": properties}
	}
	doc.(map[string]any)["x-params"] = objects
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	if err := compiler.AddResource(location, doc); err != nil {
		return schemas{}, err
	}
	s := schemas{params: map[string]*jsonschema.Schema{}, results: map[string]*jsonschema.Schema{}}
	for i, m := range listed.Methods {
		if s.params[m.Name], err = compiler.Compile(location + "#/x-params/" + m.Name); err != nil {
			return schemas{}, err
		}
		if s.results[m.Name], err = compiler.Compile(location + "#/methods/" + strconv.Itoa(i) + "/result/schema"); err != nil {
			return schemas{}, err
		}
	}
	return s, nil
})

func valid(schema *jsonschema.Schema, raw json.RawMessage) error {
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	return schema.Validate(instance)
}

// Parameters that break the contract are the caller's mistake and never go
// down; a result that does is the answering side having failed at what it
// was asked.
func Validate() (jsonrpc.Middleware, error) {
	s, err := compiled()
	if err != nil {
		return nil, fmt.Errorf("the protocol's contract: %w", err)
	}
	return func(next jsonrpc.Handler) jsonrpc.Handler {
		return func(ctx context.Context, call *jsonrpc.Call) (json.RawMessage, error) {
			params, known := s.params[call.Method]
			if !known {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: call.Method + " is not a method of the protocol"}
			}
			if err := valid(params, call.Params); err != nil {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("%s's parameters break the protocol: %v", call.Method, err)}
			}
			result, err := next(ctx, call)
			if err != nil {
				return nil, err
			}
			if err := valid(s.results[call.Method], result); err != nil {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: fmt.Sprintf("%s's result breaks the protocol: %v", call.Method, err)}
			}
			return result, nil
		}
	}, nil
}
