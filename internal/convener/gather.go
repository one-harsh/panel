package convener

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/internal/persona/opening"
	"github.com/one-harsh/panel/internal/repository"
	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

// The names tools give a project's notes for agents, in the order they are
// shown. A name ending in a slash is a directory of notes. A review's own,
// REVIEW.md, is guidance, which personas follow rather than evaluate.
var noteNames = []string{
	"AGENTS.md",
	"CLAUDE.md",
	"GEMINI.md",
	".github/copilot-instructions.md",
	".cursorrules",
	".cursor/rules/",
	".windsurfrules",
	".clinerules",
}

const guidanceName = "REVIEW.md"

// Every persona pays for the guidance again on every turn, so the
// repository's is held to a cap; the operator's is the operator's own cost.
const maxGuidanceBytes = 20 << 10

type gathered struct {
	guidance   []opening.Note
	notApplied []review.RuleNotApplied
	notes      []opening.Note
	listing    []string
	readme     opening.Note
}

// The guidance and notes act as rules, so they are read at the base revision,
// which the change cannot choose, as it could choose its merge base by
// branching from before a rule; the listing and README describe the code the
// change is against, so they are read at the merge base.
func gather(ctx context.Context, reader repository.Reader, trees tools.Trees, examined []string) (gathered, error) {
	guidance, notApplied, err := readGuidance(ctx, reader, trees.Base, examined)
	if err != nil {
		return gathered{}, err
	}
	listing, err := reader.List(ctx, trees.MergeBase, "")
	if err != nil {
		return gathered{}, err
	}
	notes, err := readNotes(ctx, reader, trees.Base, examined)
	if err != nil {
		return gathered{}, err
	}
	readme, err := readReadme(ctx, reader, trees.MergeBase, listing)
	if err != nil {
		return gathered{}, err
	}
	return gathered{guidance: guidance, notApplied: notApplied, notes: notes, listing: listing, readme: readme}, nil
}

// Guidance is read at the root and in each directory above a file the
// review examines, since a REVIEW.md is for the files under it and no other
// can apply. A file that cannot be read fails the review rather than letting
// it run as though the repository gave no guidance.
func readGuidance(ctx context.Context, reader repository.Reader, at review.Revision, examined []string) ([]opening.Note, []review.RuleNotApplied, error) {
	var found []opening.Note
	total := 0
	for _, dir := range above(examined) {
		file := path.Join(dir, guidanceName)
		content, err := reader.File(ctx, at, file)
		switch {
		case errors.Is(err, repository.ErrNotFound), errors.Is(err, repository.ErrNotAFile):
			continue
		case err != nil:
			return nil, nil, fmt.Errorf("guidance %s: %w", file, err)
		}
		if strings.TrimSpace(string(content)) == "" {
			continue
		}
		found = append(found, opening.Note{Path: file, Text: string(content)})
		total += len(content)
	}

	// A file is followed whole or not at all, since half of one can say the
	// opposite of all of it; and a level of directories is followed whole or
	// not at all, from the deepest up, so what was left out is said in one
	// line. Nothing is silently lost: each file left is said in the review.
	kept := len(found)
	for size := total; size > maxGuidanceBytes; {
		level := depth(path.Dir(found[kept-1].Path))
		for kept > 0 && depth(path.Dir(found[kept-1].Path)) == level {
			kept--
			size -= len(found[kept].Text)
		}
	}
	var notApplied []review.RuleNotApplied
	for _, file := range found[kept:] {
		from := depth(path.Dir(found[kept].Path))
		remedy := "move guidance up to where it applies more broadly, or shorten it"
		if from == 0 {
			remedy = "shorten it"
		}
		notApplied = append(notApplied, review.RuleNotApplied{
			File: file.Path,
			Rule: "its guidance",
			Reason: fmt.Sprintf("not followed from %s, as the guidance for this change holds %d KiB and a review follows at most %d KiB; %s",
				deep(from), (total+1023)>>10, maxGuidanceBytes>>10, remedy),
		})
	}
	return found[:kept], notApplied, nil
}

// From the root down, so what is said for every file comes before what is
// said for a few.
func above(examined []string) []string {
	dirs := map[string]bool{".": true}
	for _, file := range examined {
		for dir := path.Dir(file); !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	return slices.SortedFunc(maps.Keys(dirs), func(a, b string) int {
		return cmp.Or(cmp.Compare(depth(a), depth(b)), strings.Compare(a, b))
	})
}

func depth(dir string) int {
	if dir == "." {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

func deep(levels int) string {
	switch levels {
	case 0:
		return "the root down"
	case 1:
		return "1 directory deep"
	}
	return strconv.Itoa(levels) + " directories deep"
}

// One tool's notes are often another's copied over, so a file whose content
// repeats one already gathered is shown once.
func readNotes(ctx context.Context, reader repository.Reader, at review.Revision, examined []string) ([]opening.Note, error) {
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
	for _, dir := range above(examined) {
		for _, name := range noteNames {
			file := path.Join(dir, strings.TrimSuffix(name, "/"))
			content, err := reader.File(ctx, at, file)
			switch {
			case errors.Is(err, repository.ErrNotFound):
				continue
			case errors.Is(err, repository.ErrNotAFile):
				if err := readNoteDirectory(ctx, reader, at, file, add); err != nil {
					return nil, err
				}
			case err != nil:
				return nil, fmt.Errorf("notes %s: %w", file, err)
			default:
				add(file, content)
			}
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
