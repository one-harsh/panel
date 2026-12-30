package codex

import (
	"github.com/one-harsh/panel/internal/companion"
)

const specialistAddendum = `

Before marking a finding blocking, show how a supported operation or accepted input leads to the failure. Identify the consequence for the people or systems that rely on the behavior, and explain why it warrants holding up this change.

Use the project's documented guarantees, callers, and operating conditions to check your assumptions. Weigh both the likelihood and the consequence. A rare failure can still be blocking.

Apply the blocking criteria for your lens. If the behavior matches the documented design, explain what would still make it a defect. Leave it out if the evidence shows no problem.`

func developerInstructions(a companion.Assignment) string {
	instructions := "Use only the tools provided for this assignment."
	if a.Persona == "specialist" {
		instructions += specialistAddendum
	}
	return instructions
}
