// Copyright (C) 2026 Arash Izadi
//
// This program is free software: you can redistribute it and/or modify it under the terms
// of the GNU General Public License as published by the Free Software Foundation, either
// version 3 of the License, or (at your option) any later version. It comes WITHOUT ANY
// WARRANTY. See the LICENSE file or <https://www.gnu.org/licenses/>.
//
// SPDX-License-Identifier: GPL-3.0-or-later

// Command bc is Bold Commander, a multi-pane file manager for the terminal.
package main

import (
	"fmt"
	"os"

	"github.com/arashizadi/bc/internal/app"
)

func main() {
	if err := app.Execute(); err != nil {
		// The TUI has exited by now, so stderr is safe and visible to the user.
		fmt.Fprintln(os.Stderr, "bc:", err)
		os.Exit(1)
	}
}
