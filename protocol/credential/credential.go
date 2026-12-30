// Package credential reads a credential from where its operator says it is, for
// Panel and for the adapters built with it.
package credential

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Reference struct{ variable, file string }

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Parse never quotes what it refuses, because that may be the credential itself.
func Parse(text string) (Reference, error) {
	inside, closed := strings.CutSuffix(text, "]")
	if name, ok := strings.CutPrefix(inside, "[env:"); closed && ok && variableName.MatchString(name) {
		return Reference{variable: name}, nil
	}
	if path, ok := strings.CutPrefix(inside, "[file:"); closed && ok && filepath.IsAbs(path) {
		return Reference{file: path}, nil
	}
	return Reference{}, errors.New(`it must be "[env:NAME]" or "[file:/absolute/path]", never the credential itself`)
}

// Variable is empty for a credential in a file.
func (r Reference) Variable() string { return r.variable }

// Take deletes a file once it has read it, so that no credential is left on disk.
func (r Reference) Take() (string, error) {
	if r.variable != "" {
		held := strings.TrimSpace(os.Getenv(r.variable))
		if held == "" {
			return "", fmt.Errorf("the environment variable %s is not set, or is empty", r.variable)
		}
		return held, nil
	}
	read, err := os.ReadFile(r.file)
	if err != nil {
		return "", err
	}
	defer clear(read)
	if err := os.Remove(r.file); err != nil {
		return "", fmt.Errorf("deleting it once read: %w", err)
	}
	held := string(bytes.TrimSpace(read))
	if held == "" {
		return "", fmt.Errorf("the file %s is empty", r.file)
	}
	return held, nil
}
