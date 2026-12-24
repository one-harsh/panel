// Command panel-gitlab is Panel's surface adapter for GitLab merge requests.
// It serves the surface protocol on standard input and output, and acts on
// GitLab as the user its access token belongs to.
package main

import (
	"context"
	"net/http"
	"os"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, http.DefaultTransport))
}
