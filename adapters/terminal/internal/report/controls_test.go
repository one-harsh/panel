package report

import (
	"regexp"
)

// What a terminal obeys, named so a test says which command it plants and
// which it checks for. Text from a model or a file may hold any of these, and
// none may reach a reader's terminal.
const (
	escape = "\x1b"
	bell   = "\x07"
	// One byte that a terminal reads as escape followed by "[".
	controlSequenceByte = "\u009b"
	// Shows the text after it backwards, so a reader sees other text than is there.
	rightToLeftOverride = "\u202e"

	controlSequence = escape + "["
	clearScreen     = controlSequence + "2J"
	cursorHome      = controlSequence + "H"
	red             = controlSequence + "31m"
	// Writes the text after it to the reader's clipboard, ended by a bell.
	clipboardWrite = escape + "]52;"

	// What text.go shows in place of a control character.
	replaced = "\ufffd"

	// "rm -rf ~", written to the clipboard, ended by a bell.
	clipboardAttack = clipboardWrite + "c;cm0gLXJmIH4=" + bell
)

var styling = regexp.MustCompile(regexp.QuoteMeta(controlSequence) + "[0-9;]*m")

// The text a styled report shows, without the styling around each word.
func stripped(styled string) string {
	return styling.ReplaceAllString(styled, "")
}
