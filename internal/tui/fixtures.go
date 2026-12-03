package tui

import (
	"context"
	"embed"
	"io"
	"io/fs"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/credentials"
	"mailrail/internal/google"
	"mailrail/internal/googleauth"
	"mailrail/internal/mailprofile"
)

// Session supplies Google sign-in and read-only Gmail access to the terminal UI.
type Session interface {
	Login(context.Context, func(string) error) error
	InboxHeaders(context.Context) ([]*google.MessageMetadata, error)
}

//go:embed oauth/desktop-client.*
var embeddedOAuth embed.FS

const clientJSON = "oauth/desktop-client.json"

func packagedSession(files fs.FS) Session {
	body, err := fs.ReadFile(files, clientJSON)
	if err != nil {
		return nil
	}
	session, err := (googleauth.Service{Store: credentials.System{}}).FromDesktopJSON(body)
	if err != nil {
		return nil
	}
	return session
}

// Run launches interactive Google setup and a read-only Gmail Inbox.
func Run(in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	session := packagedSession(embeddedOAuth)
	if desktop, ok := session.(*googleauth.DesktopSession); ok {
		exe, exeErr := os.Executable()
		root := ""
		if exeErr == nil {
			if cwd, cwdErr := os.Getwd(); cwdErr == nil {
				root = mailprofile.RuntimePath(exe, os.TempDir(), cwd)
			}
		}
		session = desktop.WithMailProfile(root)
	}
	m := NewWithOutput(ctx, session, out)
	program := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out), tea.WithAltScreen())
	// El modelo usa el programa para pedir el modo de ratón del visor a
	// pantalla completa y apagarlo al cerrarlo.
	if tm, ok := m.(*model); ok {
		tm.program = program
	}
	_, err := program.Run()
	return err
}
