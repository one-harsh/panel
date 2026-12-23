package opening

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/one-harsh/panel/internal/review"
	"github.com/one-harsh/panel/internal/tools"
)

const (
	// The most a Scout is given of a map and the files left out beside it: a
	// map past it would leave the Scout little budget to plan with.
	maxMapBytes = 192 << 10

	// A file of more blocks, such as a lockfile, keeps only its own line.
	maxMappedBlocks = 50
)

func describeMap(blocks tools.Blocks, hunks map[string][]review.Hunk, diffBytes int) string {
	var lines []string
	files, added, removed := 0, 0, 0
	for rest := blocks; len(rest) > 0; {
		first, end := rest[0], len(rest)
		// A file replaced by one of another kind, such as a link, is one path
		// under two headers, deleted and added.
		if next := slices.IndexFunc(rest, func(b tools.Block) bool { return b.Path != first.Path || b.Header != first.Header }); next > 0 {
			end = next
		}
		var each []string
		plus, minus := 0, 0
		for _, block := range rest[:end] {
			in, out := 0, 0
			for _, hunk := range hunks[block.Number] {
				in, out = in+hunk.NewLines, out+hunk.OldLines
			}
			plus, minus = plus+in, minus+out
			if place, _, _ := strings.Cut(block.Text, "\n"); strings.HasPrefix(place, "@@ ") {
				each = append(each, fmt.Sprintf("  [%s] %s +%d -%d", block.Number, place, in, out))
			}
		}
		lines = append(lines, fmt.Sprintf("[%s] %s%s +%d -%d, blocks: %d", rest[:end].Span(), first.Path, mark(first), plus, minus, end))
		if end <= maxMappedBlocks {
			lines = append(lines, each...)
		}
		files, added, removed = files+1, added+plus, removed+minus
		rest = rest[end:]
	}
	return fmt.Sprintf("files: %d, blocks: %d, lines added: %d, lines removed: %d, KiB of diff: %d\n", files, len(blocks), added, removed, diffBytes>>10) +
		strings.Join(lines, "\n")
}

func mark(first tools.Block) string {
	for line := range strings.Lines(first.Header + first.Text) {
		switch {
		case strings.HasPrefix(line, "new file "):
			return " (added)"
		case strings.HasPrefix(line, "deleted file "):
			return " (deleted)"
		case strings.HasPrefix(line, "rename from "):
			return " (" + strings.TrimSuffix(line, "\n") + ")"
		case strings.HasPrefix(line, "Binary files "):
			return " (binary)"
		case strings.HasPrefix(line, "@@ "):
			return ""
		}
	}
	return ""
}

func mapLines(blocks tools.Blocks) string {
	said := fmt.Sprintf("This change is too large to read whole, so you are given a map of it in place of its diff: every file and "+
		"every block, with the number, the place and the lines added and removed of each. A file of more than %d blocks has only "+
		"its own line. Read with read_blocks what you need to see to plan: what the change is made of, and what it decides. "+
		"Place the rest with their file, by path and size, without reading them, and never say of a block you did not read what it holds. "+
		"Blocks may be placed by range, such as h12-h19.\nA partition holds at most %d KiB of diff, all a Specialist is given at once.",
		maxMappedBlocks, tools.MaxPartitionBytes>>10)
	var oversized []string
	for _, block := range blocks {
		if len(tools.Blocks{block}.Show()) > tools.MaxPartitionBytes {
			oversized = append(oversized, block.Number)
		}
	}
	if len(oversized) > 0 {
		said += " These are each larger than that: " + strings.Join(oversized, ", ") +
			". Place each alone in a partition of its own; it is listed as not examined."
	}
	return said
}

// A vendored tree would otherwise fill the room the map and the plan need.
func excludedByDirectory(excluded []review.Exclusion) []string {
	type group struct{ dir, reason string }
	type file struct {
		group
		path string
	}
	var order []group
	files, counted := map[group][]string{}, map[file]bool{}
	for _, exclusion := range excluded {
		of := group{path.Dir(exclusion.Hunk.Path), exclusion.Reason}
		if len(files[of]) == 0 {
			order = append(order, of)
		}
		if this := (file{of, exclusion.Hunk.Path}); !counted[this] {
			counted[this] = true
			files[of] = append(files[of], exclusion.Hunk.Path)
		}
	}
	lines := make([]string, len(order))
	for i, of := range order {
		named := files[of]
		lines[i] = named[0] + ": " + of.reason
		if len(named) > 1 {
			lines[i] = fmt.Sprintf("%s/ (%d files): %s", of.dir, len(named), of.reason)
		}
	}
	return lines
}
