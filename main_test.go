package main

import (
	"bytes"
	"errors"
	"testing"
)

func TestLaunch(t *testing.T) {
	const help = "Usage: mailrail [--help]\n       mailrail google <login|inbox|logout> --client <path>\n\nWith no arguments, open Gmail setup using the build's OAuth configuration.\n  --help, -h  Show this help.\n"
	for _, tc := range []struct {
		name           string
		args           []string
		launchErr      error
		code, calls    int
		stdout, stderr string
	}{
		{name: "default TUI", calls: 1},
		{name: "launch failure", launchErr: errors.New("terminal unavailable"), code: 1, calls: 1, stderr: "Could not run the terminal UI: terminal unavailable\n"},
		{name: "help", args: []string{"--help"}, stdout: help},
		{name: "short help", args: []string{"-h"}, stdout: help},
		{name: "google help", args: []string{"google", "--help"}, stdout: "Usage: mailrail google <login|inbox|logout> --client <path>\n"},
		{name: "removed flag", args: []string{"--tui"}, code: 2, stderr: "Unexpected arguments. Run mailrail --help.\n"},
		{name: "no browser mode", args: []string{"--web"}, code: 2, stderr: "Unexpected arguments. Run mailrail --help.\n"},
		{name: "no command demo fallback", args: []string{"inbox"}, code: 2, stderr: "Unexpected arguments. Run mailrail --help.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			calls := 0
			code := launch(tc.args, &out, &errOut, func() error {
				calls++
				return tc.launchErr
			})
			if code != tc.code || calls != tc.calls || out.String() != tc.stdout || errOut.String() != tc.stderr {
				t.Fatalf("got code %d, calls %d, stdout %q, stderr %q", code, calls, out.String(), errOut.String())
			}
		})
	}
}
