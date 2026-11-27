package main

import (
	"fmt"
	"os"

	"github.com/arash/bc/internal/app"
)

func main() {
	if err := app.Execute(); err != nil {
		// The TUI has exited by now, so stderr is safe and visible to the user.
		fmt.Fprintln(os.Stderr, "bc:", err)
		os.Exit(1)
	}
}
