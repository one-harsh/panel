// Command schemagen gathers a protocol version's OpenRPC document into the one
// JSON Schema go-jsonschema reads: its shapes, and each method's parameters
// and result.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: schemagen <openrpc.json> <schema.json>")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintf(os.Stderr, "schemagen: %v\n", err)
		os.Exit(1)
	}
}

type document struct {
	Methods []struct {
		Name   string
		Params []struct {
			Name     string
			Required bool
			Schema   any
		}
		Result struct{ Schema any }
	}
	Components struct {
		Schemas map[string]any
	}
}

func run(contract, schemaTo string) error {
	data, err := os.ReadFile(contract)
	if err != nil {
		return err
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	defs := map[string]any{}
	for name, schema := range doc.Components.Schemas {
		defs[name] = schema
	}
	for _, m := range doc.Methods {
		properties, required := map[string]any{}, []string{}
		for _, param := range m.Params {
			properties[param.Name] = param.Schema
			if param.Required {
				required = append(required, param.Name)
			}
		}
		if len(properties) > 0 {
			defs[typeName(m.Name)+"Params"] = map[string]any{"type": "object", "required": required, "properties": properties}
		}
		defs[typeName(m.Name)+"Result"] = m.Result.Schema
	}
	schema, err := json.MarshalIndent(map[string]any{"$schema": "https://json-schema.org/draft/2020-12/schema", "$defs": rewrite(defs)}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(schemaTo, schema, 0o644)
}

// Conditional and alternative keywords only constrain what the shapes
// declare, and the validator checks them against the document itself;
// go-jsonschema would turn an anyOf into types of its own that mean nothing.
var constraintsOnly = map[string]bool{"anyOf": true, "allOf": true, "oneOf": true, "not": true, "if": true, "then": true, "else": true}

func rewrite(defs map[string]any) map[string]any {
	out := map[string]any{}
	for name, schema := range defs {
		out[name] = rewriteSchema(schema)
	}
	return out
}

func rewriteSchema(node any) any {
	schema, ok := node.(map[string]any)
	if !ok {
		return node
	}
	out := map[string]any{}
	for key, child := range schema {
		switch {
		case constraintsOnly[key]:
		case key == "$ref":
			out[key] = strings.Replace(child.(string), "#/components/schemas/", "#/$defs/", 1)
		case key == "properties":
			out[key] = rewrite(child.(map[string]any))
		case key == "items":
			out[key] = rewriteSchema(child)
		default:
			out[key] = child
		}
	}
	return out
}

func typeName(wire string) string {
	var b strings.Builder
	for _, word := range strings.Split(wire, "_") {
		b.WriteString(strings.ToUpper(word[:1]))
		b.WriteString(word[1:])
	}
	return b.String()
}
