package convener

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// The names tools give a project's notes for agents, in the order they are
// shown: a review's own notes first, since the room for notes is shared and
// those say most about reviewing. A name ending in a slash is a directory of
// notes.
var noteNames = []string{
	"REVIEW.md",
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	".github/copilot-instructions.md",
	".cursorrules",
	".cursor/rules/",
	".windsurfrules",
	".clinerules",
}

type gathered struct {
	notes   []opening.Note
	listing []string
	readme  opening.Note
}

// The notes act as rules, so they are read at the base revision, which the
// change cannot choose, as it could choose its merge base by branching from
// before a rule; the listing and README describe the code the change is
// against, so they are read at the merge base.
func gather(ctx context.Context, reader repository.Reader, trees tools.Trees) (gathered, error) {
	listing, err := reader.List(ctx, trees.MergeBase, "")
	if err != nil {
		return gathered{}, err
	}
	notes, err := readNotes(ctx, reader, trees.Base)
	if err != nil {
		return gathered{}, err
	}
	readme, err := readReadme(ctx, reader, trees.MergeBase, listing)
	if err != nil {
		return gathered{}, err
	}
	return gathered{notes: notes, listing: listing, readme: readme}, nil
}

// One tool's notes are often another's copied over, so a file whose content
// repeats one already gathered is shown once.
func readNotes(ctx context.Context, reader repository.Reader, at review.Revision) ([]opening.Note, error) {
	var notes []opening.Note
	add := func(path string, content []byte) {
		text := string(content)
		if strings.TrimSpace(text) == "" || slices.ContainsFunc(notes, func(n opening.Note) bool {
			return strings.TrimSpace(n.Text) == strings.TrimSpace(text)
		}) {
			return
		}
		notes = append(notes, opening.Note{Path: path, Text: text})
	}
	for _, name := range noteNames {
		path := strings.TrimSuffix(name, "/")
		content, err := reader.File(ctx, at, path)
		switch {
		case errors.Is(err, repository.ErrNotFound):
			continue
		case errors.Is(err, repository.ErrNotAFile):
			if err := readNoteDirectory(ctx, reader, at, path, add); err != nil {
				return nil, err
			}
		case err != nil:
			return nil, fmt.Errorf("notes %s: %w", path, err)
		default:
			add(path, content)
		}
	}
	return notes, nil
}

func readNoteDirectory(ctx context.Context, reader repository.Reader, at review.Revision, dir string, add func(string, []byte)) error {
	entries, err := reader.List(ctx, at, dir)
	if err != nil {
		return fmt.Errorf("notes %s: %w", dir, err)
	}
	slices.Sort(entries)
	for _, entry := range entries {
		if strings.HasSuffix(entry, "/") {
			continue
		}
		content, err := reader.File(ctx, at, entry)
		if err != nil {
			return fmt.Errorf("notes %s: %w", entry, err)
		}
		add(entry, content)
	}
	return nil
}

// A Markdown README first, as the one a project most likely keeps current.
func readReadme(ctx context.Context, reader repository.Reader, at review.Revision, listing []string) (opening.Note, error) {
	var candidates []string
	for _, entry := range listing {
		name := strings.ToLower(entry)
		if name == "readme" || strings.HasPrefix(name, "readme.") {
			candidates = append(candidates, entry)
		}
	}
	if len(candidates) == 0 {
		return opening.Note{}, nil
	}
	slices.SortFunc(candidates, func(a, b string) int {
		aMarkdown, bMarkdown := strings.HasSuffix(strings.ToLower(a), ".md"), strings.HasSuffix(strings.ToLower(b), ".md")
		switch {
		case aMarkdown && !bMarkdown:
			return -1
		case bMarkdown && !aMarkdown:
			return 1
		}
		return strings.Compare(a, b)
	})
	content, err := reader.File(ctx, at, candidates[0])
	if err != nil {
		return opening.Note{}, fmt.Errorf("readme %s: %w", candidates[0], err)
	}
	return opening.Note{Path: candidates[0], Text: string(content)}, nil
}
