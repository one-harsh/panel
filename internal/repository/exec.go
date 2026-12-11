package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

var _ Runner = (*Exec)(nil)

type Runner interface {
	Run(ctx context.Context, dir string, args ...string) ([]byte, error)
	// Extra variables, set after the inherited ones are cleaned, so a caller
	// can point one command at a copy of the index.
	RunWith(ctx context.Context, dir string, env []string, args ...string) ([]byte, error)
}

type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("git exited %d: %s", e.Code, strings.TrimSpace(e.Stderr))
}

var elsewhere = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX",
}

type Exec struct{}

func (e Exec) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return e.RunWith(ctx, dir, nil, args...)
}

func (Exec) RunWith(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = dir
	// Git started from inside a hook inherits variables that point it at the
	// surrounding repository. Without them it reads only the one it was given.
	environment := slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return slices.Contains(elsewhere, name)
	})
	// Reads run in parallel, and an optional lock taken by one makes another
	// fail. A fixed locale keeps git's output the same on every machine.
	command.Env = append(append(environment, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"), env...)
	var stderr bytes.Buffer
	command.Stderr = &stderr

	out, err := command.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out, &ExitError{Code: exit.ExitCode(), Stderr: stderr.String()}
	}
	return out, err
}
