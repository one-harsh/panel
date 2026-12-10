package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	maxLinesPerRead  = 400
	maxBytesPerRead  = 48 << 10
	maxSearchMatches = 100
	maxMatchLength   = 500
	searchTimeout    = 20 * time.Second
	maxListed        = 500
)

type Toolset struct {
	reader        repository.Reader
	head          review.Revision
	reads         *tools.Reads
	searchTimeout time.Duration
}

func New(reader repository.Reader, head review.Revision, reads *tools.Reads) *Toolset {
	return &Toolset{reader: reader, head: head, reads: reads, searchTimeout: searchTimeout}
}

func (s *Toolset) ReadFile() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "read_file",
			Description: fmt.Sprintf("Read a file at the change's head, with line numbers. At most %d lines come back at once; "+
				"ask for a range with start_line and end_line to read further.", maxLinesPerRead),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"Path from the repository's root."},` +
				`"start_line":{"type":"integer","minimum":1},` +
				`"end_line":{"type":"integer","minimum":1}},` +
				`"required":["path"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Path      string `json:"path"`
				StartLine int    `json:"start_line"`
				EndLine   int    `json:"end_line"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what read_file takes: %w", err)
			}
			content, err := s.reader.File(ctx, s.head, tools.CleanPath(args.Path))
			switch {
			case errors.Is(err, repository.ErrNotFound):
				return "", fmt.Errorf("%s does not exist at the change's head", args.Path)
			case errors.Is(err, repository.ErrNotAFile):
				return "", fmt.Errorf("%s is a directory; list it with list_directory", args.Path)
			case err != nil:
				return "", err
			}
			if bytes.IndexByte(content, 0) >= 0 {
				return "", fmt.Errorf("%s is a binary file and is not shown", args.Path)
			}
			return s.numbered(tools.CleanPath(args.Path), string(content), args.StartLine, args.EndLine)
		},
	}
}

func (s *Toolset) numbered(name, content string, start, end int) (string, error) {
	if content == "" {
		return name + " is empty.", nil
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	total := len(lines)
	start = max(start, 1)
	if start > total {
		return "", fmt.Errorf("%s has %d lines, so there is no line %d", name, total, start)
	}
	if end == 0 || end > total {
		end = total
	}
	if end < start {
		return "", fmt.Errorf("end_line %d comes before start_line %d", end, start)
	}
	end = min(end, start+maxLinesPerRead-1)

	var shown strings.Builder
	last := start - 1
	for number := start; number <= end; number++ {
		line := fmt.Sprintf("%6d\t%s\n", number, lines[number-1])
		// One line longer than the whole allowance is still shown, cut, so
		// a read always moves forward.
		if shown.Len()+len(line) > maxBytesPerRead {
			if number == start {
				shown.WriteString(strings.ToValidUTF8(line[:maxBytesPerRead], "") + "…\n")
				last = number
			}
			break
		}
		shown.WriteString(line)
		last = number
	}
	s.reads.Mark(review.CodeRef{Path: name, StartLine: start, EndLine: last})

	header := fmt.Sprintf("%s at the change's head, lines %d–%d of %d\n", name, start, last, total)
	if last < total {
		fmt.Fprintf(&shown, "Lines %d–%d are not shown; read them with start_line %d.\n", last+1, total, last+1)
	}
	return header + shown.String(), nil
}

func (s *Toolset) Search() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "search",
			Description: fmt.Sprintf("Search every text file at the change's head for lines matching an extended regular "+
				"expression. At most %d matches come back; narrow the pattern to see others.", maxSearchMatches),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"pattern":{"type":"string","description":"An extended regular expression, as grep -E takes."}},` +
				`"required":["pattern"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Pattern string `json:"pattern"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what search takes: %w", err)
			}
			if args.Pattern == "" {
				return "", errors.New("search needs a pattern")
			}
			bounded, cancel := context.WithTimeout(ctx, s.searchTimeout)
			defer cancel()
			matches, err := s.reader.Search(bounded, s.head, args.Pattern)
			if err != nil {
				// Git stopped by the deadline reports only that it was killed,
				// so the deadline is read from the search's own context.
				if ctx.Err() == nil && bounded.Err() != nil {
					return "", fmt.Errorf("the search took longer than %s; narrow the pattern", s.searchTimeout)
				}
				return "", err
			}
			if len(matches) == 0 {
				return "No line matches " + args.Pattern + ".", nil
			}

			var shown strings.Builder
			for _, match := range matches[:min(len(matches), maxSearchMatches)] {
				text := match.Text
				if len(text) > maxMatchLength {
					text = text[:maxMatchLength] + "…"
				}
				fmt.Fprintf(&shown, "%s:%d: %s\n", match.Path, match.Line, text)
				s.reads.Mark(review.CodeRef{Path: match.Path, StartLine: match.Line, EndLine: match.Line})
			}
			if len(matches) > maxSearchMatches {
				fmt.Fprintf(&shown, "%d more matches are not shown; narrow the pattern.\n", len(matches)-maxSearchMatches)
			}
			return shown.String(), nil
		},
	}
}

func (s *Toolset) ListDirectory() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name:        "list_directory",
			Description: "List what a directory holds at the change's head. Directories end with a slash.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"A directory from the repository's root; empty for the root."}},` +
				`"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Path string `json:"path"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what list_directory takes: %w", err)
			}
			names, err := s.reader.List(ctx, s.head, tools.CleanPath(args.Path))
			if errors.Is(err, repository.ErrNotFound) {
				return "", fmt.Errorf("%s is not a directory at the change's head", args.Path)
			}
			if err != nil {
				return "", err
			}
			if len(names) == 0 {
				return "The directory is empty.", nil
			}
			shown := strings.Join(names[:min(len(names), maxListed)], "\n") + "\n"
			if len(names) > maxListed {
				shown += fmt.Sprintf("%d more entries are not shown.\n", len(names)-maxListed)
			}
			return shown, nil
		},
	}
}
