// Command panel-gitlab is Panel's surface adapter for GitLab merge requests.
// It serves the surface protocol on standard input and output, and acts on
// GitLab as the user its access token belongs to. With --event it serves nothing:
// it prints the merge request a webhook's event asks to review, if any.
package main

import (
	"context"
	"net/http"
	"os"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, http.DefaultTransport))
}
