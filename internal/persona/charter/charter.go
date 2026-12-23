package charter

import (
	"embed"

	"github.com/one-harsh/panel/internal/inference/instruction"
)

// Only hand-written charters belong here: whatever is embedded becomes Panel's
// instructions to a model, so nothing generated or fetched may be placed among
// these files.
//
//go:embed framing.md specialists.md scout.md synthesizer.md lenses
var files embed.FS

// Fixed order, so every lens is given the same bytes.
var forLenses = []string{
	"framing.md",
	"specialists.md",
	"lenses/correctness.md",
	"lenses/security.md",
	"lenses/intent_and_scope.md",
	"lenses/tests.md",
}

var specialists = must(instruction.Embedded(files, forLenses...))

var scout = must(instruction.Embedded(files, "framing.md", "scout.md"))

var synthesizer = must(instruction.Embedded(files, "framing.md", "synthesizer.md"))

func Specialists() instruction.Text {
	return specialists
}

func Scout() instruction.Text {
	return scout
}

func Synthesizer() instruction.Text {
	return synthesizer
}

// A charter missing from the build stops Panel when it starts, before any
// review, rather than giving a persona no instructions.
func must(text instruction.Text, err error) instruction.Text {
	if err != nil {
		panic(err)
	}
	return text
}
