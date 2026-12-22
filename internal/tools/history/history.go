package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/inference"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	defaultHistory = 10
	maxHistory     = 30
	shortRevision  = 12
	maxContext     = 100
	maxDiffBytes   = 48 << 10
	maxBlameLines  = 200
	maxBlameText   = 500
	blameTimeout   = 20 * time.Second
)

// Only a hash names a commit here: it is what file_history and blame show,
// and it cannot be read as an option or name a moving branch.
var commitHash = regexp.MustCompile(`^[0-9a-f]{4,64}$`)

type Toolset struct {
	reader       repository.Reader
	trees        tools.Trees
	reads        *tools.Reads
	blameTimeout time.Duration
}

func New(reader repository.Reader, trees tools.Trees, reads *tools.Reads) *Toolset {
	return &Toolset{reader: reader, trees: trees, reads: reads, blameTimeout: blameTimeout}
}

func describe(commit repository.Commit) string {
	return fmt.Sprintf("%s %s %s: %s", short(commit.Revision), commit.Date, commit.Author, commit.Subject)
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
			commits, err := s.reader.History(ctx, s.trees.Head, tools.CleanPath(args.Path), min(limit, maxHistory))
			if err != nil {
				return "", err
			}
			if len(commits) == 0 {
				return "No commit up to the change's head changed " + args.Path + ".", nil
			}
			var shown strings.Builder
			for _, commit := range commits {
				shown.WriteString(describe(commit) + "\n")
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
				"comes back; name fewer paths to see more.", tools.ContextLines, maxDiffBytes>>10),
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
			around := repository.DiffContext{Lines: tools.ContextLines, WholeFunction: args.WholeFunction}
			if args.WholeFunction {
				around.Lines = 0
			}
			if args.Context != nil {
				if *args.Context < 0 || *args.Context > maxContext {
					return "", fmt.Errorf("context must be between 0 and %d lines", maxContext)
				}
				around.Lines = *args.Context
			}
			paths := cleanPaths(args.Paths)

			patch, err := s.reader.Diff(ctx, s.trees.MergeBase, s.trees.Head, paths, around)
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

// The Scout alone reads blocks, and it raises no findings, so what is shown
// here is not marked as read.
func (s *Toolset) ReadBlocks(blocks tools.Blocks) tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "read_blocks",
			Description: fmt.Sprintf("Show blocks of the change named by their numbers in its map, each as the change's diff shows it, "+
				"under its number and its file's header. At most %d KiB comes back at once.", maxDiffBytes>>10),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"blocks":{"type":"array","minItems":1,"items":{"type":"string"},"description":"Numbers of the blocks, such as h3, or ranges of them, such as h3-h7."}},` +
				`"required":["blocks"],"additionalProperties":false}`),
		},
		Run: func(_ context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Blocks []string `json:"blocks"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what read_blocks takes: %w", err)
			}
			if len(args.Blocks) == 0 {
				return "", errors.New("name at least one block")
			}
			wanted := map[string]bool{}
			for _, raw := range args.Blocks {
				named := blocks.Named(raw)
				if len(named) == 0 {
					return "", fmt.Errorf("%q is not a number in the map", raw)
				}
				for _, block := range named {
					wanted[block.Number] = true
				}
			}
			return showBlocks(slices.DeleteFunc(slices.Clone(blocks), func(b tools.Block) bool { return !wanted[b.Number] })), nil
		},
	}
}

func showBlocks(wanted tools.Blocks) string {
	fit := 1
	for size := len(wanted[:1].Show()); fit < len(wanted); fit++ {
		if size += len(wanted[fit].Header) + len(wanted[fit].Text); size > maxDiffBytes {
			break
		}
	}
	shown := wanted[:fit].Show()
	if len(shown) > maxDiffBytes {
		_, lines, _ := strings.Cut(wanted[0].Text, "\n")
		// The file's header and the block's own are no excerpt of it.
		if end := strings.LastIndexByte(shown[:maxDiffBytes], '\n') + 1; end > len(shown)-len(lines) {
			shown = shown[:end] + fmt.Sprintf("Only the start of %s is shown; read the rest of %s with read_file.\n", wanted[0].Number, wanted[0].Path)
		} else {
			shown = fmt.Sprintf("%s is not shown, as no line of it ends within the %d KiB one call returns; read %s with read_file instead.\n",
				wanted[0].Number, maxDiffBytes>>10, wanted[0].Path)
		}
	}
	if fit < len(wanted) {
		shown += fmt.Sprintf("Nothing from %s on is shown, past what one call returns; read it with another.\n", wanted[fit].Number)
	}
	return shown
}

func (s *Toolset) Blame() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "blame",
			Description: fmt.Sprintf("Show a file's lines at the change's head, its merge base or the base revision, each under the commit that "+
				"last changed it, to learn why code is the way it is. At most %d lines come back at once; ask for a range "+
				"with start_line and end_line. The lines count as read.", maxBlameLines),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"path":{"type":"string","description":"Path from the repository's root."},` +
				`"start_line":{"type":"integer","minimum":1},` +
				`"end_line":{"type":"integer","minimum":1},` + tools.AtProperty + `},` +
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
				return "", fmt.Errorf("the input is not what blame takes: %w", err)
			}
			name := tools.CleanPath(args.Path)
			// The file is read first, so a range past its end is answered as
			// read_file answers it rather than with git's refusal.
			side, revision, err := s.trees.Resolve(args.At)
			if err != nil {
				return "", err
			}
			lines, err := tools.ReadLines(ctx, s.reader, revision, side, args.Path)
			if err != nil {
				return "", err
			}
			if len(lines) == 0 {
				return name + " is empty.", nil
			}
			start, end, err := tools.LineRange(name, len(lines), args.StartLine, args.EndLine, maxBlameLines)
			if err != nil {
				return "", err
			}

			bounded, cancel := context.WithTimeout(ctx, s.blameTimeout)
			defer cancel()
			blamed, err := s.reader.Blame(bounded, revision, name, start, end)
			if err != nil {
				if ctx.Err() == nil && bounded.Err() != nil {
					return "", fmt.Errorf("blame took longer than %s; ask for fewer lines", s.blameTimeout)
				}
				return "", err
			}
			if len(blamed) == 0 {
				return "", fmt.Errorf("blame returned no lines of %s", name)
			}

			var shown strings.Builder
			first, last := blamed[0].Number, blamed[len(blamed)-1].Number
			fmt.Fprintf(&shown, "%s at %s, lines %d–%d of %d, each under the commit that last changed it\n",
				name, tools.Where(side), first, last, len(lines))
			var previous review.Revision
			for _, line := range blamed {
				if line.Commit.Revision != previous {
					shown.WriteString(describe(line.Commit) + "\n")
					previous = line.Commit.Revision
				}
				text := line.Text
				if len(text) > maxBlameText {
					text = strings.ToValidUTF8(text[:maxBlameText], "") + "…"
				}
				fmt.Fprintf(&shown, "%6d\t%s\n", line.Number, text)
			}
			s.reads.Mark(review.CodeRef{Path: name, StartLine: first, EndLine: last, At: side})
			if last < len(lines) {
				fmt.Fprintf(&shown, "Lines %d–%d are not shown; blame them with start_line %d.\n", last+1, len(lines), last+1)
			}
			return shown.String(), nil
		},
	}
}

func (s *Toolset) ShowCommit() tools.Tool {
	return tools.Tool{
		Kind: tools.KindRead,
		Definition: inference.Tool{
			Name: "show_commit",
			Description: fmt.Sprintf("Show a commit in the change's history: its message, author, parents, and what it changed "+
				"against its first parent, for the paths named or for all of it. Name the commit by its hash, as file_history "+
				"and blame show it. A past commit is context: what it shows does not count as read. At most %d KiB of diff "+
				"comes back; name fewer paths to see more.", maxDiffBytes>>10),
			InputSchema: json.RawMessage(`{"type":"object","properties":{` +
				`"commit":{"type":"string","description":"The commit's hash, whole or its first characters."},` +
				`"paths":{"type":"array","items":{"type":"string"},"description":"Files or directories from the repository's root."}},` +
				`"required":["commit"],"additionalProperties":false}`),
		},
		Run: func(ctx context.Context, input json.RawMessage) (string, error) {
			var args struct {
				Commit string   `json:"commit"`
				Paths  []string `json:"paths"`
			}
			if err := tools.Decode(input, &args); err != nil {
				return "", fmt.Errorf("the input is not what show_commit takes: %w", err)
			}
			name := strings.ToLower(strings.TrimSpace(args.Commit))
			if !commitHash.MatchString(name) {
				return "", fmt.Errorf("%q is not a commit's hash; name it as file_history and blame show it", args.Commit)
			}
			revision, err := s.reader.Resolve(ctx, name)
			if errors.Is(err, repository.ErrUnknownRef) {
				return "", fmt.Errorf("no commit is named %s", name)
			}
			if err != nil {
				return "", err
			}
			// What a persona examines is the change and how it came to be,
			// so a commit on some other line of work is not shown.
			inHistory, err := s.reader.IsAncestor(ctx, revision, s.trees.Head)
			if err != nil {
				return "", err
			}
			if !inHistory {
				return "", fmt.Errorf("%s is not in the change's history", name)
			}
			paths := cleanPaths(args.Paths)
			shown, err := s.reader.Show(ctx, revision, paths, repository.DiffContext{Lines: tools.ContextLines})
			if err != nil {
				return "", err
			}
			return describeShown(shown, paths), nil
		},
	}
}

func describeShown(shown repository.ShownCommit, paths []string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "commit %s\n", shown.Commit.Revision)
	switch len(shown.Parents) {
	case 0:
		out.WriteString("A root commit, with no parent; its diff is everything it added.\n")
	case 1:
		fmt.Fprintf(&out, "Parent: %s\n", short(shown.Parents[0]))
	default:
		parents := make([]string, 0, len(shown.Parents))
		for _, parent := range shown.Parents {
			parents = append(parents, short(parent))
		}
		fmt.Fprintf(&out, "Parents: %s. A merge; its diff is against its first parent.\n", strings.Join(parents, ", "))
	}
	fmt.Fprintf(&out, "Author: %s, %s\n\n", shown.Commit.Author, shown.Commit.Date)
	for _, line := range strings.Split(shown.Message, "\n") {
		out.WriteString(strings.TrimRight("    "+line, " ") + "\n")
	}
	out.WriteString("\n")

	patch := shown.Patch.Text
	switch {
	case patch == "" && len(paths) > 0:
		fmt.Fprintf(&out, "It left %s as they were.\n", strings.Join(paths, ", "))
	case patch == "":
		out.WriteString("It changed no file.\n")
	case len(patch) > maxDiffBytes:
		fmt.Fprintf(&out, "Its diff is %d KiB, more than the %d KiB shown at once; name fewer paths.\n", len(patch)>>10, maxDiffBytes>>10)
	default:
		out.WriteString(patch)
	}
	return out.String()
}

func short(revision review.Revision) string {
	return string(revision[:min(len(revision), shortRevision)])
}

func cleanPaths(names []string) []string {
	var paths []string
	for _, name := range names {
		if cleaned := tools.CleanPath(name); cleaned != "" {
			paths = append(paths, cleaned)
		}
	}
	return paths
}
