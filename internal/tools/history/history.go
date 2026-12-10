package history

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	defaultHistory = 10
	maxHistory     = 30
	shortRevision  = 12
	defaultContext = 3
	maxContext     = 100
	maxDiffBytes   = 48 << 10
)

type Toolset struct {
	reader   repository.Reader
	standing review.Standing
	reads    *tools.Reads
}

func New(reader repository.Reader, standing review.Standing, reads *tools.Reads) *Toolset {
	return &Toolset{reader: reader, standing: standing, reads: reads}
}

func (s *Toolset) FileHistory() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "file_history",
			Description: fmt.Sprintf("List the commits that changed a path, newest first, up to the change's head. "+
				"%d by default, at most %d.", defaultHistory, maxHistory),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"A file or directory from the repository's root."},` +
				fmt.Sprintf(`"limit":{"type":"integer","minimum":1,"maximum":%d}},`, maxHistory) +
				`"required":["path"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Path  string `json:"path"`
				Limit int    `json:"limit"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what file_history takes: %w", err)
			}
			limit := args.Limit
			if limit <= 0 {
				limit = defaultHistory
			}
			commits, err := s.reader.History(ctx, s.standing.Head, tools.CleanPath(args.Path), min(limit, maxHistory))
			if err != nil {
				return "", err
			}
			if len(commits) == 0 {
				return "No commit up to the change's head changed " + args.Path + ".", nil
			}
			var shown strings.Builder
			for _, commit := range commits {
				revision := string(commit.Revision)
				fmt.Fprintf(&shown, "%s %s %s: %s\n", revision[:min(len(revision), shortRevision)], commit.Date, commit.Author, commit.Subject)
			}
			return shown.String(), nil
		},
	}
}

func (s *Toolset) Diff() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "diff",
			Description: fmt.Sprintf("Show the change, its head against its merge base, for the paths named, or for the whole change "+
				"when none are. context is how many unchanged lines surround each change, %d by default; whole_function shows "+
				"the whole function each change is in. A renamed file shows as a rename only when both its paths are named. "+
				"What it shows counts as read: its new lines at the head, its old lines at the merge base. At most %d KiB "+
				"comes back; name fewer paths to see more.", defaultContext, maxDiffBytes>>10),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"paths":{"type":"array","items":{"type":"string"},"description":"Files or directories from the repository's root."},` +
				fmt.Sprintf(`"context":{"type":"integer","minimum":0,"maximum":%d},`, maxContext) +
				`"whole_function":{"type":"boolean"}},` +
				`"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Paths         []string `json:"paths"`
				Context       *int     `json:"context"`
				WholeFunction bool     `json:"whole_function"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what diff takes: %w", err)
			}
			// A whole function is context enough, so it adds lines around
			// itself only when asked.
			around := repository.DiffContext{Lines: defaultContext, WholeFunction: args.WholeFunction}
			if args.WholeFunction {
				around.Lines = 0
			}
			if args.Context != nil {
				if *args.Context < 0 || *args.Context > maxContext {
					return "", fmt.Errorf("context must be between 0 and %d lines", maxContext)
				}
				around.Lines = *args.Context
			}
			var paths []string
			for _, name := range args.Paths {
				if cleaned := tools.CleanPath(name); cleaned != "" {
					paths = append(paths, cleaned)
				}
			}

			patch, err := s.reader.Diff(ctx, s.standing.MergeBase, s.standing.Head, paths, around)
			if err != nil {
				return "", err
			}
			if patch.Text == "" {
				if len(paths) == 0 {
					return "The change changes nothing.", nil
				}
				return "The change leaves " + strings.Join(paths, ", ") + " as they were.", nil
			}
			// Cutting a diff short would leave a hunk whose lines no longer
			// match its header, so one too long is not shown at all.
			if len(patch.Text) > maxDiffBytes {
				return "", fmt.Errorf("the diff is %d KiB, more than the %d KiB shown at once; name fewer paths, or ask for less context",
					len(patch.Text)>>10, maxDiffBytes>>10)
			}
			for _, old := range patch.Old {
				old.At = review.SideMergeBase
				s.reads.Mark(old)
			}
			s.reads.Mark(patch.New...)
			return patch.Text, nil
		},
	}
}
