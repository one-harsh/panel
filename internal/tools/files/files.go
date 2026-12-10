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
	maxFound         = 200
)

// Every read tool takes it, so a persona can read the code a change replaced
// as well as the code it wrote.
const atProperty = `"at":{"type":"string","enum":["head","merge_base"],` +
	`"description":"The side of the change to read: its head, the default, or its merge base, from before the change."}`

type Toolset struct {
	reader        repository.Reader
	standing      review.Standing
	reads         *tools.Reads
	searchTimeout time.Duration
}

func New(reader repository.Reader, standing review.Standing, reads *tools.Reads) *Toolset {
	return &Toolset{reader: reader, standing: standing, reads: reads, searchTimeout: searchTimeout}
}

func (s *Toolset) side(at review.Side) (review.Side, review.Revision, error) {
	switch at {
	case "", review.SideHead:
		return review.SideHead, s.standing.Head, nil
	case review.SideMergeBase:
		return review.SideMergeBase, s.standing.MergeBase, nil
	}
	return "", "", fmt.Errorf("at must be head or merge_base, not %q", at)
}

func where(side review.Side) string {
	if side == review.SideMergeBase {
		return "the merge base"
	}
	return "the change's head"
}

func (s *Toolset) ReadFile() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "read_file",
			Description: fmt.Sprintf("Read a file at the change's head or at its merge base, with line numbers. At most %d lines come back at once; "+
				"ask for a range with start_line and end_line to read further.", maxLinesPerRead),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"Path from the repository's root."},` +
				`"start_line":{"type":"integer","minimum":1},` +
				`"end_line":{"type":"integer","minimum":1},` + atProperty + `},` +
				`"required":["path"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Path      string      `json:"path"`
				StartLine int         `json:"start_line"`
				EndLine   int         `json:"end_line"`
				At        review.Side `json:"at"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what read_file takes: %w", err)
			}
			side, revision, err := s.side(args.At)
			if err != nil {
				return "", err
			}
			content, err := s.reader.File(ctx, revision, tools.CleanPath(args.Path))
			switch {
			case errors.Is(err, repository.ErrNotFound):
				return "", fmt.Errorf("%s does not exist at %s", args.Path, where(side))
			case errors.Is(err, repository.ErrNotAFile):
				return "", fmt.Errorf("%s is a directory; list it with list_directory", args.Path)
			case err != nil:
				return "", err
			}
			if bytes.IndexByte(content, 0) >= 0 {
				return "", fmt.Errorf("%s is a binary file and is not shown", args.Path)
			}
			return s.numbered(side, tools.CleanPath(args.Path), string(content), args.StartLine, args.EndLine)
		},
	}
}

func (s *Toolset) numbered(side review.Side, name, content string, start, end int) (string, error) {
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
	s.reads.Mark(review.CodeRef{Path: name, StartLine: start, EndLine: last, At: side})

	header := fmt.Sprintf("%s at %s, lines %d–%d of %d\n", name, where(side), start, last, total)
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
			Description: fmt.Sprintf("Search every text file at the change's head or at its merge base for lines matching an extended regular "+
				"expression. At most %d matches come back; narrow the pattern to see others.", maxSearchMatches),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"pattern":{"type":"string","description":"An extended regular expression, as grep -E takes."},` +
				atProperty + `},` +
				`"required":["pattern"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Pattern string      `json:"pattern"`
				At      review.Side `json:"at"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what search takes: %w", err)
			}
			if args.Pattern == "" {
				return "", errors.New("search needs a pattern")
			}
			side, revision, err := s.side(args.At)
			if err != nil {
				return "", err
			}
			bounded, cancel := context.WithTimeout(ctx, s.searchTimeout)
			defer cancel()
			matches, err := s.reader.Search(bounded, revision, args.Pattern)
			if err != nil {
				// Git stopped by the deadline reports only that it was killed,
				// so the deadline is read from the search's own context.
				if ctx.Err() == nil && bounded.Err() != nil {
					return "", fmt.Errorf("the search took longer than %s; narrow the pattern", s.searchTimeout)
				}
				return "", err
			}
			if len(matches) == 0 {
				return fmt.Sprintf("No line matches %s at %s.", args.Pattern, where(side)), nil
			}

			var shown strings.Builder
			fmt.Fprintf(&shown, "Matches at %s:\n", where(side))
			for _, match := range matches[:min(len(matches), maxSearchMatches)] {
				text := match.Text
				if len(text) > maxMatchLength {
					text = text[:maxMatchLength] + "…"
				}
				fmt.Fprintf(&shown, "%s:%d: %s\n", match.Path, match.Line, text)
				s.reads.Mark(review.CodeRef{Path: match.Path, StartLine: match.Line, EndLine: match.Line, At: side})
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
			Description: "List what a directory holds at the change's head or at its merge base. Directories end with a slash.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"A directory from the repository's root; empty for the root."},` +
				atProperty + `},` +
				`"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Path string      `json:"path"`
				At   review.Side `json:"at"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what list_directory takes: %w", err)
			}
			side, revision, err := s.side(args.At)
			if err != nil {
				return "", err
			}
			names, err := s.reader.List(ctx, revision, tools.CleanPath(args.Path))
			if errors.Is(err, repository.ErrNotFound) {
				return "", fmt.Errorf("%s is not a directory at %s", args.Path, where(side))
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

func (s *Toolset) FindFiles() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "find_files",
			Description: fmt.Sprintf("Find files at the change's head or at its merge base by name or by path. A pattern "+
				"without a slash matches a file's name in any directory, as *_test.go does; a pattern with one matches "+
				"the path from the repository's root, where * stays within a directory and ** spans any number of them, "+
				"as internal/**/*.go does. At most %d files come back; narrow the pattern to see others.", maxFound),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"pattern":{"type":"string","description":"A file's name, or a path from the repository's root; * ? and [] match as in a shell."},` +
				atProperty + `},` +
				`"required":["pattern"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Pattern string      `json:"pattern"`
				At      review.Side `json:"at"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what find_files takes: %w", err)
			}
			pattern, err := compile(args.Pattern)
			if err != nil {
				return "", err
			}
			side, revision, err := s.side(args.At)
			if err != nil {
				return "", err
			}
			names, err := s.reader.Files(ctx, revision)
			if err != nil {
				return "", err
			}

			var found []string
			for _, name := range names {
				if pattern.matches(name) {
					found = append(found, name)
				}
			}
			if len(found) == 0 {
				return fmt.Sprintf("No file at %s matches %s.", where(side), args.Pattern), nil
			}
			var shown strings.Builder
			fmt.Fprintf(&shown, "Files at %s matching %s:\n", where(side), args.Pattern)
			for _, name := range found[:min(len(found), maxFound)] {
				shown.WriteString(name + "\n")
			}
			if len(found) > maxFound {
				fmt.Fprintf(&shown, "%d more files are not shown; narrow the pattern.\n", len(found)-maxFound)
			}
			return shown.String(), nil
		},
	}
}
