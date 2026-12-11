// Command panel starts reviews from the command line. Everything it does is
// the command-line front end's; it only hands over its arguments.
package main

import (
	"io"
	"os"

	"github.com/one-harsh/panel/internal/frontend/cli"
)

var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	return cli.Run(version, args, stdout, stderr)
}
