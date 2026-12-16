package repository

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/one-harsh/panel/internal/review"
)

const (
	nowhere      = "/dev/null"
	fileHeader   = "diff --git "
	oldHeader    = "--- "
	newHeader    = "+++ "
	hunkHeader   = "@@ "
	renameFrom   = "rename from "
	renameTo     = "rename to "
	copyTo       = "copy to "
	noNewlineTag = "\\"
)

type changedFile struct {
	oldPath string
	newPath string
	hunks   int
}

func (f changedFile) renamedFrom() string {
	if f.oldPath != "" && f.newPath != "" && f.oldPath != f.newPath {
		return f.oldPath
	}
	return ""
}

func (f changedFile) path() string {
	if f.newPath != "" {
		return f.newPath
	}
	return f.oldPath
}

type parsedDiff struct {
	hunks    []review.Hunk
	old, new []review.CodeRef
}

func parseHunks(diff string) ([]review.Hunk, error) {
	parsed, err := parseDiff(diff)
	return parsed.hunks, err
}

func parseDiff(diff string) (parsedDiff, error) {
	var (
		parsed           parsedDiff
		file             *changedFile
		oldLeft, newLeft int
	)
	finish := func() error {
		if file == nil || file.hunks > 0 {
			return nil
		}
		if file.path() == "" {
			return errors.New("a file changed and the diff does not say which")
		}
		// Nothing is silently lost: a file that changed without a changed
		// line — a binary, a pure rename, a mode change — still yields a hunk,
		// so every changed file is accounted for.
		parsed.hunks = append(parsed.hunks, review.Hunk{Path: file.path(), OldPath: file.renamedFrom()})
		return nil
	}

	for _, line := range strings.Split(diff, "\n") {
		// A hunk's own lines are counted off before anything is read as a
		// header: a removed line that begins "-- " prints as "--- ".
		if oldLeft > 0 || newLeft > 0 {
			switch {
			case strings.HasPrefix(line, noNewlineTag):
			case strings.HasPrefix(line, "-"):
				oldLeft--
			case strings.HasPrefix(line, "+"):
				newLeft--
			default:
				// An unchanged line counts on both sides. Git prints one when
				// its settings join neighbouring hunks, and may print a blank
				// one as an empty line.
				oldLeft--
				newLeft--
			}
			if oldLeft < 0 || newLeft < 0 {
				return parsedDiff{}, fmt.Errorf("a hunk in %s holds more lines than its header says", file.path())
			}
			continue
		}

		switch {
		case strings.HasPrefix(line, fileHeader):
			if err := finish(); err != nil {
				return parsedDiff{}, err
			}
			file = &changedFile{}
			// No later line names the file when it changed without a changed
			// line in place, so the path is taken from here while both sides
			// still agree on it.
			file.oldPath = samePathFrom(strings.TrimPrefix(line, fileHeader))

		case file == nil:
			continue

		case strings.HasPrefix(line, renameFrom):
			path, err := unquote(strings.TrimPrefix(line, renameFrom))
			if err != nil {
				return parsedDiff{}, err
			}
			file.oldPath = path

		case strings.HasPrefix(line, renameTo), strings.HasPrefix(line, copyTo):
			_, raw, _ := strings.Cut(line, " to ")
			path, err := unquote(raw)
			if err != nil {
				return parsedDiff{}, err
			}
			file.newPath = path

		case strings.HasPrefix(line, oldHeader):
			path, err := sidePath(strings.TrimPrefix(line, oldHeader), "a/")
			if err != nil {
				return parsedDiff{}, err
			}
			if path != "" {
				file.oldPath = path
			}

		case strings.HasPrefix(line, newHeader):
			path, err := sidePath(strings.TrimPrefix(line, newHeader), "b/")
			if err != nil {
				return parsedDiff{}, err
			}
			file.newPath = path

		case strings.HasPrefix(line, hunkHeader):
			hunk, err := parseHunkHeader(line)
			if err != nil {
				return parsedDiff{}, err
			}
			hunk.Path, hunk.OldPath = file.path(), file.renamedFrom()
			parsed.hunks = append(parsed.hunks, hunk)
			// A hunk's header spans every line it shows, unchanged ones
			// included, and a renamed file's old lines are under its old path.
			if hunk.OldLines > 0 {
				parsed.old = append(parsed.old, review.CodeRef{Path: file.oldPath, StartLine: hunk.OldStart, EndLine: hunk.OldStart + hunk.OldLines - 1})
			}
			if hunk.NewLines > 0 {
				parsed.new = append(parsed.new, review.CodeRef{Path: file.path(), StartLine: hunk.NewStart, EndLine: hunk.NewStart + hunk.NewLines - 1})
			}
			file.hunks++
			oldLeft, newLeft = hunk.OldLines, hunk.NewLines
		}
	}
	if oldLeft > 0 || newLeft > 0 {
		return parsedDiff{}, fmt.Errorf("the diff ends inside a hunk in %s", file.path())
	}
	if err := finish(); err != nil {
		return parsedDiff{}, err
	}
	return parsed, nil
}

func samePathFrom(sides string) string {
	if strings.HasPrefix(sides, `"`) {
		first, err := strconv.QuotedPrefix(sides)
		if err != nil {
			return ""
		}
		path, err := unquote(first)
		if err != nil {
			return ""
		}
		return strings.TrimPrefix(path, "a/")
	}
	length := (len(sides) - len("a/ b/")) / 2
	if length <= 0 || len(sides) != 2*length+len("a/ b/") {
		return ""
	}
	path := sides[len("a/") : len("a/")+length]
	if sides != "a/"+path+" b/"+path {
		return ""
	}
	return path
}

func sidePath(raw, prefix string) (string, error) {
	// Git ends the name with a tab when the path holds a space.
	path, err := unquote(strings.TrimSuffix(raw, "\t"))
	if err != nil {
		return "", err
	}
	if path == nowhere {
		return "", nil
	}
	return strings.TrimPrefix(path, prefix), nil
}

func unquote(path string) (string, error) {
	if !strings.HasPrefix(path, `"`) {
		return path, nil
	}
	unquoted, err := strconv.Unquote(path)
	if err != nil {
		return "", fmt.Errorf("unexpected quoted path %s: %w", path, err)
	}
	return unquoted, nil
}

func parseHunkHeader(line string) (review.Hunk, error) {
	fields := strings.Fields(line)
	if len(fields) < 3 || !strings.HasPrefix(fields[1], "-") || !strings.HasPrefix(fields[2], "+") {
		return review.Hunk{}, fmt.Errorf("unexpected hunk header %q", line)
	}
	oldStart, oldLines, err := parseRange(fields[1][1:])
	if err != nil {
		return review.Hunk{}, fmt.Errorf("unexpected hunk header %q: %w", line, err)
	}
	newStart, newLines, err := parseRange(fields[2][1:])
	if err != nil {
		return review.Hunk{}, fmt.Errorf("unexpected hunk header %q: %w", line, err)
	}
	return review.Hunk{OldStart: oldStart, OldLines: oldLines, NewStart: newStart, NewLines: newLines}, nil
}

func parseRange(span string) (start, lines int, err error) {
	first, count, counted := strings.Cut(span, ",")
	if start, err = strconv.Atoi(first); err != nil {
		return 0, 0, err
	}
	// Git leaves the count out when it is one.
	if !counted {
		return start, 1, nil
	}
	if lines, err = strconv.Atoi(count); err != nil {
		return 0, 0, err
	}
	return start, lines, nil
}
