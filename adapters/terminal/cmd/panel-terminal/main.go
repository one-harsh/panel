// Command panel-terminal is Panel's built-in surface adapter: it serves the
// surface protocol on its standard input and output for a review run at a
// terminal.
package main

import (
	"context"
	"os"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
