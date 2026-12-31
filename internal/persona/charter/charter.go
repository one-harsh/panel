package charter

import (
	"embed"
	"slices"

	"github.com/one-harsh/panel/internal/inference/instruction"
)

// Only hand-written charters belong here: whatever is embedded becomes Panel's
// instructions to a model, so nothing generated or fetched may be placed among
// these files.
//
//go:embed framing.md specialists.md scout.md synthesizer.md recheck.md replies.md answer.md lenses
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

var rechecking = must(instruction.Embedded(files, append(slices.Clone(forLenses), "recheck.md")...))

var scout = must(instruction.Embedded(files, "framing.md", "scout.md"))

var replies = must(instruction.Embedded(files, "framing.md", "replies.md"))

var answer = must(instruction.Embedded(files, "framing.md", "answer.md"))

var synthesizer = must(instruction.Embedded(files, "framing.md", "synthesizer.md"))

func Specialists() instruction.Text {
	return specialists
}

// Instructions are sent ahead of the opening every Specialist of a review
// shares, so in a review that re-checks earlier findings all of them are given
// this, and in any other none pays for it.
func Rechecking() instruction.Text {
	return rechecking
}

func Scout() instruction.Text {
	return scout
}

// The Scout's, when it answers replies on the risks it raised: planning is no
// part of that.
func Replies() instruction.Text {
	return replies
}

// The Scout's, when it answers a question on a change.
func Answer() instruction.Text {
	return answer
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
