package tools

import (
	"slices"
	"strings"
)

// The most diff a Specialist is given of a change planned from a map: as much
// as a change read whole can give one, so a block examined in a small change
// is examined in a large one too.
const MaxPartitionBytes = 256 << 10

// The header is the file's, shown once above its first block. A file that
// changed without a changed line has only a text, so its number stands above
// the file's own header.
type Block struct {
	Number string
	Path   string
	Header string
	Text   string
}

// Always in the diff's order.
type Blocks []Block

func (b Blocks) Show() string {
	var shown strings.Builder
	header := ""
	for _, block := range b {
		if block.Header != header {
			header = block.Header
			shown.WriteString(header)
		}
		// No line of a diff starts with "[", so a number on its own line
		// cannot be read as part of the code.
		shown.WriteString("[")
		shown.WriteString(block.Number)
		shown.WriteString("]\n")
		shown.WriteString(block.Text)
	}
	return shown.String()
}

// Named takes a number, such as h3, or a range, such as h3-h7, and gives
// nothing when either end is not a number Panel issued.
func (b Blocks) Named(raw string) Blocks {
	first, last, ranged := strings.Cut(strings.Trim(raw, "[] "), "-")
	if !ranged {
		last = first
	}
	from := slices.IndexFunc(b, func(block Block) bool { return block.Number == first })
	to := slices.IndexFunc(b, func(block Block) bool { return block.Number == last })
	if from < 0 || to < from {
		return nil
	}
	return b[from : to+1]
}

// Spans names numbers by range, and each by itself when the change was read
// whole, as no blocks are given then. Nothing is silently lost: a number no
// block has is named as it is.
func (b Blocks) Spans(numbers []string) string {
	if len(b) == 0 {
		return strings.Join(numbers, ", ")
	}
	named := map[string]bool{}
	for _, number := range numbers {
		named[number] = true
	}
	var spans []string
	for start := 0; start < len(b); start++ {
		end := start
		for end < len(b) && named[b[end].Number] {
			end++
		}
		if end > start {
			spans = append(spans, b[start:end].Span())
			start = end
		}
	}
	for _, number := range numbers {
		if !slices.ContainsFunc(b, func(block Block) bool { return block.Number == number }) {
			spans = append(spans, number)
		}
	}
	return strings.Join(spans, ", ")
}

func (b Blocks) Span() string {
	if len(b) == 1 {
		return b[0].Number
	}
	return b[0].Number + "-" + b[len(b)-1].Number
}
