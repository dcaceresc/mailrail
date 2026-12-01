package main

import (
	"fmt"
	"io"
	"os"

	"mailrail/internal/googlecmd"
	"mailrail/internal/tui"
)

const usage = `Usage: mailrail [--help]
       mailrail google <login|inbox|logout> --client <path>

With no arguments, open Gmail setup using the build's OAuth configuration.
  --help, -h  Show this help.
`

func launch(args []string, out, errs io.Writer, startUI func() error) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(out, usage)
		return 0
	}
	if len(args) > 0 && args[0] == "google" {
		return googlecmd.Run(args[1:], out, errs)
	}
	if len(args) != 0 {
		fmt.Fprintln(errs, "Unexpected arguments. Run mailrail --help.")
		return 2
	}
	if err := startUI(); err != nil {
		fmt.Fprintln(errs, "Could not run the terminal UI:", err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(launch(os.Args[1:], os.Stdout, os.Stderr, func() error {
		return tui.Run(os.Stdin, os.Stdout)
	}))
}
