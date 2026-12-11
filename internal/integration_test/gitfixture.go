package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type Repository struct {
	t   *testing.T
	Dir string
}

func NewRepository(t *testing.T) *Repository {
	t.Helper()
	repository := &Repository{t: t, Dir: t.TempDir()}
	repository.Git("init", "--quiet")
	return repository
}

func (r *Repository) Git(args ...string) string {
	r.t.Helper()
	out, err := r.Attempt(args...)
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// For a command whose failure is the state under test, such as a merge that
// stops on a conflict.
func (r *Repository) Attempt(args ...string) (string, error) {
	// Git fixtures never sign, and they take nothing from the machine's own
	// git configuration: every invocation carries its identity and settings.
	settings := []string{
		"-c", "user.name=Panel",
		"-c", "user.email=panel@example.invalid",
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgsign=false",
		"-c", "init.defaultBranch=main",
		"-c", "core.autocrlf=false",
	}
	command := exec.Command("git", append(settings, args...)...)
	command.Dir = r.Dir
	// A fixture started from inside a git hook would otherwise act on the
	// surrounding repository, so nothing git-related is inherited.
	inherited := slices.DeleteFunc(os.Environ(), func(variable string) bool {
		return strings.HasPrefix(variable, "GIT_")
	})
	command.Env = append(inherited,
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
		"GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
	)
	out, err := command.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *Repository) Write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.Dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *Repository) Commit(message string) string {
	r.t.Helper()
	r.Git("add", "--all")
	r.Git("commit", "--quiet", "--allow-empty", "-m", message)
	return r.Git("rev-parse", "HEAD")
}
