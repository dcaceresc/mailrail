// Package googlecmd implements the explicit Google commands without changing the TUI.
package googlecmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"mailrail/internal/credentials"
	"mailrail/internal/googleauth"
)

const usage = "Usage: mailrail google <login|inbox|logout> --client <path>\n"

type session interface {
	Login(context.Context, string, func(string) error) error
	Inbox(context.Context, string) (int, error)
	Logout(string) error
}

func Run(args []string, out, errs io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return run(ctx, args, out, errs, googleauth.Service{Store: credentials.System{}})
}

func run(ctx context.Context, args []string, out, errs io.Writer, svc session) int {
	if len(args) == 1 && isHelp(args[0]) ||
		len(args) == 2 && isCommand(args[0]) && isHelp(args[1]) {
		fmt.Fprint(out, usage)
		return 0
	}
	if len(args) != 3 || !isCommand(args[0]) || args[1] != "--client" || strings.TrimSpace(args[2]) == "" {
		fmt.Fprint(errs, usage)
		return 2
	}

	var err error
	path := args[2]
	switch args[0] {
	case "login":
		err = svc.Login(ctx, path, func(url string) error {
			_, err := fmt.Fprintln(errs, "Open this Google authorization URL in your browser:\n"+url)
			return err
		})
		if err == nil {
			fmt.Fprintln(out, "Google sign-in saved.")
		}
	case "inbox":
		var count int
		count, err = svc.Inbox(ctx, path)
		if err == nil {
			fmt.Fprintln(out, count)
		}
	case "logout":
		err = svc.Logout(path)
		if err == nil {
			fmt.Fprintln(out, "Local Google sign-in removed.")
		}
	}
	if err != nil {
		fmt.Fprintln(errs, err)
		return 1
	}
	return 0
}

func isHelp(s string) bool { return s == "--help" || s == "-h" }

func isCommand(s string) bool {
	return s == "login" || s == "inbox" || s == "logout"
}
