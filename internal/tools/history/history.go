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
)

type Toolset struct {
	reader repository.Reader
	head   review.Revision
}

func New(reader repository.Reader, head review.Revision) *Toolset {
	return &Toolset{reader: reader, head: head}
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
			commits, err := s.reader.History(ctx, s.head, tools.CleanPath(args.Path), min(limit, maxHistory))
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
