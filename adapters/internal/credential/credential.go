package credential

import (
	"fmt"
	"os"
)

// The guide has a credential's file read once and then deleted, so no later
// program running as the same user finds it.
func Take(path string) ([]byte, error) {
	held, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil {
		clear(held)
		return nil, fmt.Errorf("deleting it once read: %w", err)
	}
	return held, nil
}
