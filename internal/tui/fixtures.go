package tui

import (
	"context"
	"embed"
	"io"
	"io/fs"

	tea "github.com/charmbracelet/bubbletea"
	"mailrail/internal/credentials"
	"mailrail/internal/google"
	"mailrail/internal/googleauth"
)

// Session supplies Google sign-in and read-only Gmail access to the terminal UI.
type Session interface {
	Login(context.Context, func(string) error) error
	InboxPage(context.Context) ([]google.InboxMessage, error)
	MessageMetadata(context.Context, string) (google.MessageMetadata, error)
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
	_, err := tea.NewProgram(New(ctx, packagedSession(embeddedOAuth)), tea.WithInput(in), tea.WithOutput(out), tea.WithAltScreen()).Run()
	return err
}
