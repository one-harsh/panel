package session

import (
	"bytes"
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
// out; a result that does is the answering side having failed at what it was
// asked.
func (s *Session) validParams(method string, params json.RawMessage) error {
	schema, known := s.schemas.params[method]
	if !known {
		return &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: method + " is not a method of the protocol"}
	}
	if err := valid(schema, params); err != nil {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("%s's parameters break the protocol: %v", method, err)}
	}
	return nil
}

func (s *Session) validResult(method string, result json.RawMessage) error {
	if err := valid(s.schemas.results[method], result); err != nil {
		return &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: fmt.Sprintf("%s's result breaks the protocol: %v", method, err)}
	}
	return nil
}
