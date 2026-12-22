// Command panel-github is Panel's surface adapter for pull requests on
// GitHub: it serves the surface protocol on its standard input and output,
// acting on GitHub as a GitHub App.
package main

import (
	"context"
	"net/http"
	"os"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, http.DefaultTransport))
}
