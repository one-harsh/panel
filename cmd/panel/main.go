// Command panel is the terminal front end: it identifies a change from local
// revisions and starts a review. It knows nothing about how a change is
// reviewed.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("panel", flag.ContinueOnError)
	flags.SetOutput(stderr)
	showVersion := flags.Bool("version", false, "print the version and exit")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "panel %s\n", version)
		return 0
	}
	fmt.Fprintln(stderr, "panel: no command given")
	flags.Usage()
	return 2
}
