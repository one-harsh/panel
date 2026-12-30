package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/one-harsh/panel/internal/companion/codex"
)

func main() {
	os.Exit(run(context.Background(), os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, in io.Reader, out, errOut io.Writer) int {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt)
	defer cancel()
	if err := codex.Serve(ctx, in, out); err != nil {
		fmt.Fprintln(errOut, "panel-codex:", err)
		return 1
	}
	return 0
}
