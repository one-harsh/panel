package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/one-harsh/panel/internal/logging"
	"github.com/one-harsh/panel/internal/review"
)

var (
	ErrNotFound    = errors.New("repository: no such path at that revision")
	ErrUnknownRef  = errors.New("repository: ref names no commit")
	ErrNotAFile    = errors.New("repository: path is not a file")
	ErrNoMergeBase = errors.New("repository: revisions share no ancestor")
	ErrTooShallow  = errors.New("repository: the clone is too shallow to find where the change forked")
)

const (
	emptyTreeSHA1   = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	emptyTreeSHA256 = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
)

// A revision that begins with a dash must never be read as an option.
const noMoreOptions = "--end-of-options"

const (
	noMatch       = 1
	treeEntryType = "tree"
	blobEntryType = "blob"
)

// Literal pathspecs keep a path that holds a glob character meaning itself,
// and unquoted paths keep non-ASCII names readable in git's output.
var everyCommand = []string{"--no-pager", "--literal-pathspecs", "-c", "core.quotePath=false"}

// A user's own diff configuration must not change what Panel parses.
var everyDiff = []string{
	"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--find-renames", "--src-prefix=a/", "--dst-prefix=b/",
	"--ignore-submodules=none", "--submodule=short",
}

type Git struct {
	dir    string
	runner Runner
	logger *logging.Logger
}

func NewGit(dir string, runner Runner, logger *logging.Logger) *Git {
	return &Git{dir: dir, runner: runner, logger: logger}
}

func (g *Git) run(ctx context.Context, log *logging.BoundLogger, args ...string) ([]byte, error) {
	return g.execute(ctx, log, everyCommand, args)
}

func (g *Git) runReadingAttributesAt(ctx context.Context, log *logging.BoundLogger, tree string, args ...string) ([]byte, error) {
	return g.execute(ctx, log, append(slices.Clone(everyCommand), "--attr-source="+tree), args)
}

func (g *Git) execute(ctx context.Context, log *logging.BoundLogger, global, args []string) ([]byte, error) {
	started := time.Now()
	out, err := g.runner.Run(ctx, g.dir, append(slices.Clone(global), args...)...)
	log.Debug("git read", logging.GitCommand(args[0]), logging.Duration(time.Since(started)))
	return out, err
}

func exitedWith(err error, code int) bool {
	var exit *ExitError
	return errors.As(err, &exit) && exit.Code == code
}

func (g *Git) Resolve(ctx context.Context, ref string) (review.Revision, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if exitedWith(err, noMatch) {
		return "", fmt.Errorf("%w: %q", ErrUnknownRef, ref)
	}
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", ref, err)
	}
	return review.Revision(strings.TrimSpace(string(out))), nil
}

func (g *Git) MergeBase(ctx context.Context, head, target review.Revision) (review.Revision, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "merge-base", noMoreOptions, string(head), string(target))
	if exitedWith(err, noMatch) {
		// A clone cut short has no common ancestor to find either, and git
		// answers the same way for both.
		shallow, err := g.run(ctx, log, "rev-parse", "--is-shallow-repository")
		if err != nil {
			return "", fmt.Errorf("merge base of %s and %s: %w", head, target, err)
		}
		if strings.TrimSpace(string(shallow)) == "true" {
			return "", fmt.Errorf("%w: %s and %s", ErrTooShallow, head, target)
		}
		return "", fmt.Errorf("%w: %s and %s", ErrNoMergeBase, head, target)
	}
	if err != nil {
		return "", fmt.Errorf("merge base of %s and %s: %w", head, target, err)
	}
	return review.Revision(strings.TrimSpace(string(out))), nil
}

func (g *Git) Hunks(ctx context.Context, from, to review.Revision) ([]review.Hunk, error) {
	log := g.logger.WithContext(ctx)
	// A change cannot rewrite the rules it is reviewed under: git's attributes
	// are read from the older side, so a change cannot mark its own files as
	// not to be shown.
	out, err := g.runReadingAttributesAt(ctx, log, string(from),
		append(slices.Clone(everyDiff), "--unified=0", "--inter-hunk-context=0", noMoreOptions, string(from), string(to), "--")...)
	if err != nil {
		return nil, fmt.Errorf("hunks of %s against %s: %w", to, from, err)
	}
	return parseHunks(string(out))
}

func (g *Git) Diff(ctx context.Context, from, to review.Revision, paths []string, around DiffContext) (Patch, error) {
	log := g.logger.WithContext(ctx)
	// The context is always named, so a user's diff.context setting does not
	// change what is shown.
	args := append(slices.Clone(everyDiff), "--unified="+strconv.Itoa(around.Lines))
	if around.WholeFunction {
		args = append(args, "--function-context")
	}
	args = append(args, noMoreOptions, string(from), string(to), "--")
	out, err := g.runReadingAttributesAt(ctx, log, string(from), append(args, paths...)...)
	if err != nil {
		return Patch{}, fmt.Errorf("diff of %s against %s: %w", to, from, err)
	}
	parsed, err := parseDiff(string(out))
	if err != nil {
		return Patch{}, fmt.Errorf("diff of %s against %s: %w", to, from, err)
	}
	return Patch{Text: string(out), Old: parsed.old, New: parsed.new, Hunks: parsed.hunks}, nil
}

func (g *Git) File(ctx context.Context, at review.Revision, path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: the repository's root", ErrNotAFile)
	}
	// Asked for a directory with its slash, git lists what is inside, and a
	// directory holding one file would be read as that file.
	if strings.HasSuffix(path, "/") {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotAFile, path, at)
	}
	log := g.logger.WithContext(ctx)

	// Whether the path exists is asked first and answered by empty output, so
	// a path that is not there is never confused with a read that failed.
	listed, err := g.run(ctx, log, "ls-tree", "-z", "--full-tree", noMoreOptions, string(at), "--", path)
	if err != nil {
		return nil, fmt.Errorf("file %s at %s: %w", path, at, err)
	}
	entries, err := parseTree(string(listed))
	if err != nil {
		return nil, fmt.Errorf("file %s at %s: %w", path, at, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotFound, path, at)
	}
	if len(entries) != 1 || entries[0].kind != blobEntryType {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotAFile, path, at)
	}

	content, err := g.run(ctx, log, "cat-file", blobEntryType, entries[0].object)
	if err != nil {
		return nil, fmt.Errorf("file %s at %s: %w", path, at, err)
	}
	return content, nil
}

func (g *Git) List(ctx context.Context, at review.Revision, dir string) ([]string, error) {
	log := g.logger.WithContext(ctx)
	args := []string{"ls-tree", "-z", "--full-tree", noMoreOptions, string(at)}
	if dir != "" {
		args = append(args, "--", strings.TrimSuffix(dir, "/")+"/")
	}
	listed, err := g.run(ctx, log, args...)
	if err != nil {
		return nil, fmt.Errorf("list %q at %s: %w", dir, at, err)
	}
	entries, err := parseTree(string(listed))
	if err != nil {
		return nil, fmt.Errorf("list %q at %s: %w", dir, at, err)
	}
	// Git keeps no empty directories, so nothing listed under a named
	// directory means the directory is not there.
	if len(entries) == 0 && dir != "" {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotFound, dir, at)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.kind == treeEntryType {
			entry.path += "/"
		}
		names = append(names, entry.path)
	}
	return names, nil
}

// A submodule is another repository, not one of this one's files, so it is
// left out.
func (g *Git) Files(ctx context.Context, at review.Revision) ([]string, error) {
	entries, err := g.wholeTree(ctx, at)
	if err != nil {
		return nil, fmt.Errorf("files at %s: %w", at, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.kind == blobEntryType {
			names = append(names, entry.path)
		}
	}
	return names, nil
}

func (g *Git) Fingerprints(ctx context.Context, at review.Revision) (map[string]string, error) {
	entries, err := g.wholeTree(ctx, at)
	if err != nil {
		return nil, fmt.Errorf("fingerprints at %s: %w", at, err)
	}
	fingerprints := make(map[string]string, len(entries))
	for _, entry := range entries {
		fingerprints[entry.path] = entry.mode + " " + entry.object
	}
	return fingerprints, nil
}

func (g *Git) wholeTree(ctx context.Context, at review.Revision) ([]treeEntry, error) {
	listed, err := g.run(ctx, g.logger.WithContext(ctx), "ls-tree", "-r", "-z", "--full-tree", noMoreOptions, string(at))
	if err != nil {
		return nil, err
	}
	return parseTree(string(listed))
}

func (g *Git) Search(ctx context.Context, at review.Revision, pattern string) ([]Match, error) {
	log := g.logger.WithContext(ctx)
	// A search has no older side to take attributes from, so it takes none:
	// whether a file is searched depends on its content, never on a mark the
	// change could add.
	out, err := g.runReadingAttributesAt(ctx, log, emptyTree(at),
		"grep", "--no-color", "-n", "-I", "-z", "-E", "-e", pattern, noMoreOptions, string(at), "--")
	if exitedWith(err, noMatch) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("search %q at %s: %w", pattern, at, err)
	}

	var matches []Match
	for rest := string(out); rest != ""; {
		// A path may hold a newline, so a match is read field by field up to
		// each NUL, and only its text runs to the end of the line.
		name, afterName, named := strings.Cut(rest, "\x00")
		line, afterLine, numbered := strings.Cut(afterName, "\x00")
		if !named || !numbered {
			return nil, fmt.Errorf("search %q at %s: unexpected line %q", pattern, at, rest)
		}
		number, err := strconv.Atoi(line)
		if err != nil {
			return nil, fmt.Errorf("search %q at %s: unexpected line number %q", pattern, at, line)
		}
		var text string
		text, rest, _ = strings.Cut(afterLine, "\n")
		matches = append(matches, Match{
			Path: strings.TrimPrefix(name, string(at)+":"),
			Line: number,
			Text: text,
		})
	}
	return matches, nil
}

func (g *Git) Messages(ctx context.Context, from, to review.Revision) ([]string, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "log", "-z", "--no-color", "--no-merges", "--reverse", "--format=%B", noMoreOptions, string(from)+".."+string(to), "--")
	if err != nil {
		return nil, fmt.Errorf("messages of %s..%s: %w", from, to, err)
	}
	var messages []string
	for _, message := range strings.Split(string(out), "\x00") {
		if message = strings.TrimSpace(message); message != "" {
			messages = append(messages, message)
		}
	}
	return messages, nil
}

func (g *Git) History(ctx context.Context, at review.Revision, path string, limit int) ([]Commit, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "log", "-z", "--no-color", "--format=%H%x00%aI%x00%an%x00%s",
		"--max-count="+strconv.Itoa(limit), noMoreOptions, string(at), "--", path)
	if err != nil {
		return nil, fmt.Errorf("history of %q at %s: %w", path, at, err)
	}
	if len(out) == 0 {
		return nil, nil
	}

	// A subject may be empty, so fields are counted rather than skipped.
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(fields)%4 != 0 {
		return nil, fmt.Errorf("history of %q at %s: unexpected output %q", path, at, out)
	}
	commits := make([]Commit, 0, len(fields)/4)
	for i := 0; i < len(fields); i += 4 {
		commits = append(commits, Commit{
			Revision: review.Revision(fields[i]),
			Date:     fields[i+1],
			Author:   fields[i+2],
			Subject:  fields[i+3],
		})
	}
	return commits, nil
}

// The lines asked for must be in the file: git refuses a start past its end.
func (g *Git) Blame(ctx context.Context, at review.Revision, path string, start, end int) ([]BlamedLine, error) {
	// Blame takes a revision after --end-of-options as an option all the
	// same, so one that could be read as an option is refused here.
	if strings.HasPrefix(string(at), "-") {
		return nil, fmt.Errorf("blame of %s at %s: a revision cannot begin with a dash", path, at)
	}
	log := g.logger.WithContext(ctx)
	// A user's revisions to ignore must not change whom a line is put to.
	out, err := g.run(ctx, log, "blame", "--line-porcelain", "--no-textconv", "--ignore-revs-file=",
		"-L", fmt.Sprintf("%d,%d", start, end), string(at), "--", path)
	if err != nil {
		return nil, fmt.Errorf("blame of %s at %s: %w", path, at, err)
	}
	lines, err := parseBlame(string(out))
	if err != nil {
		return nil, fmt.Errorf("blame of %s at %s: %w", path, at, err)
	}
	return lines, nil
}

// Blame over from..to puts every line it follows back to from on from itself,
// with its place there. -M follows lines moved within a file, and -C those
// moved from another file the same commit changed.
func (g *Git) Trace(ctx context.Context, from, to review.Revision, path string) ([]BlamedLine, error) {
	if strings.HasPrefix(string(from), "-") || strings.HasPrefix(string(to), "-") {
		return nil, fmt.Errorf("trace of %s from %s to %s: a revision cannot begin with a dash", path, from, to)
	}
	log := g.logger.WithContext(ctx)
	listed, err := g.run(ctx, log, "ls-tree", "--full-tree", noMoreOptions, string(to), "--", path)
	if err != nil {
		return nil, fmt.Errorf("trace of %s from %s to %s: %w", path, from, to, err)
	}
	if len(listed) == 0 {
		return nil, fmt.Errorf("%w: %s at %s", ErrNotFound, path, to)
	}
	out, err := g.run(ctx, log, "blame", "--line-porcelain", "--no-textconv", "--ignore-revs-file=", "-M", "-C",
		string(from)+".."+string(to), "--", path)
	if err != nil {
		return nil, fmt.Errorf("trace of %s from %s to %s: %w", path, from, to, err)
	}
	lines, err := parseBlame(string(out))
	if err != nil {
		return nil, fmt.Errorf("trace of %s from %s to %s: %w", path, from, to, err)
	}
	return slices.DeleteFunc(lines, func(line BlamedLine) bool { return line.Commit.Revision != from }), nil
}

// A commit is its own ancestor.
func (g *Git) IsAncestor(ctx context.Context, ancestor, of review.Revision) (bool, error) {
	log := g.logger.WithContext(ctx)
	_, err := g.run(ctx, log, "merge-base", "--is-ancestor", noMoreOptions, string(ancestor), string(of))
	if exitedWith(err, noMatch) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("whether %s is an ancestor of %s: %w", ancestor, of, err)
	}
	return true, nil
}

func (g *Git) Attribute(ctx context.Context, at review.Revision, name string, paths []string) (map[string]string, error) {
	// check-attr takes no end of options before the attribute's name.
	if name == "" || strings.HasPrefix(name, "-") {
		return nil, fmt.Errorf("%q is not an attribute's name", name)
	}
	values := map[string]string{}
	if len(paths) == 0 {
		return values, nil
	}
	log := g.logger.WithContext(ctx)
	out, err := g.runReadingAttributesAt(ctx, log, string(at), append([]string{"check-attr", "-z", name, "--"}, paths...)...)
	if err != nil {
		return nil, fmt.Errorf("attribute %s at %s: %w", name, at, err)
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if len(fields)%3 != 0 {
		return nil, fmt.Errorf("attribute %s at %s: unexpected output from git check-attr", name, at)
	}
	for i := 0; i < len(fields); i += 3 {
		if value := fields[i+2]; value != "unspecified" {
			values[fields[i]] = value
		}
	}
	return values, nil
}

func (g *Git) Show(ctx context.Context, commit review.Revision, paths []string, around DiffContext) (ShownCommit, error) {
	log := g.logger.WithContext(ctx)
	out, err := g.run(ctx, log, "log", "--max-count=1", "--no-color", "--format=%H%x00%P%x00%aI%x00%an%x00%B", noMoreOptions, string(commit))
	if err != nil {
		return ShownCommit{}, fmt.Errorf("commit %s: %w", commit, err)
	}
	fields := strings.SplitN(string(out), "\x00", 5)
	if len(fields) != 5 || fields[0] == "" {
		return ShownCommit{}, fmt.Errorf("commit %s: unexpected output %q", commit, out)
	}
	message := strings.TrimRight(fields[4], "\n")
	subject, _, _ := strings.Cut(message, "\n")
	shown := ShownCommit{
		Commit:  Commit{Revision: review.Revision(fields[0]), Date: fields[2], Author: fields[3], Subject: subject},
		Message: message,
	}
	for _, parent := range strings.Fields(fields[1]) {
		shown.Parents = append(shown.Parents, review.Revision(parent))
	}

	// A merge is shown against its first parent, the line it was merged
	// into, so its diff is what the merge brought in.
	from := review.Revision(emptyTree(shown.Commit.Revision))
	if len(shown.Parents) > 0 {
		from = shown.Parents[0]
	}
	shown.Patch, err = g.Diff(ctx, from, shown.Commit.Revision, paths, around)
	if err != nil {
		return ShownCommit{}, fmt.Errorf("commit %s: %w", commit, err)
	}
	return shown, nil
}

func emptyTree(in review.Revision) string {
	if len(in) == len(emptyTreeSHA256) {
		return emptyTreeSHA256
	}
	return emptyTreeSHA1
}

type treeEntry struct {
	mode   string
	kind   string
	object string
	path   string
}

func parseTree(listed string) ([]treeEntry, error) {
	var entries []treeEntry
	for _, record := range strings.Split(listed, "\x00") {
		if record == "" {
			continue
		}
		meta, path, found := strings.Cut(record, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 3 {
			return nil, fmt.Errorf("unexpected tree entry %q", record)
		}
		entries = append(entries, treeEntry{mode: fields[0], kind: fields[1], object: fields[2], path: path})
	}
	return entries, nil
}
