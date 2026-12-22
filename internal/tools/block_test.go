package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBlocks_NamesOnlyNumbersPanelIssued(t *testing.T) {
	blocks := Blocks{{Number: "h1"}, {Number: "h2"}, {Number: "h3"}, {Number: "h4"}}
	for raw, want := range map[string]Blocks{
		"h3": blocks[2:3], "[h3]": blocks[2:3], "h2-h4": blocks[1:], "[h1-h2]": blocks[:2], "h2-h2": blocks[1:2],
		"": nil, "h5": nil, "h3-h5": nil, "h0-h2": nil, "h4-h2": nil, "h1-": nil, "-h2": nil, "h1-h2-h3": nil,
	} {
		assert.Equal(t, want, blocks.Named(raw), raw)
	}
}
