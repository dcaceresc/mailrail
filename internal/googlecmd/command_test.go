package googlecmd

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

type fakeSession struct {
	calls string
	err   error
}

func (s *fakeSession) Login(_ context.Context, path string, prompt func(string) error) error {
	s.calls = "login:" + path
	if s.err != nil {
		return s.err
	}
	return prompt("https://accounts.google.com/o/oauth2/v2/auth")
}
func (s *fakeSession) Inbox(_ context.Context, path string) (int, error) {
	s.calls = "inbox:" + path
	return 2, s.err
}
func (s *fakeSession) Logout(path string) error {
	s.calls = "logout:" + path
	return s.err
}

func TestGoogleCommand(t *testing.T) {
	const usage = "Usage: mailrail google <login|inbox|logout> --client <path>\n"
	for _, tc := range []struct {
		name             string
		args             []string
		err              error
		code             int
		calls, out, errs string
	}{
		{name: "help", args: []string{"--help"}, out: usage},
		{name: "short help", args: []string{"-h"}, out: usage},
		{name: "missing command", code: 2, errs: usage},
		{name: "missing path", args: []string{"login", "--client"}, code: 2, errs: usage},
		{name: "unsupported command", args: []string{"chat", "--client", "desktop.json"}, code: 2, errs: usage},
		{name: "login fallback", args: []string{"login", "--client", "desktop.json"}, calls: "login:desktop.json", out: "Google sign-in saved.\n", errs: "Open this Google authorization URL in your browser:\nhttps://accounts.google.com/o/oauth2/v2/auth\n"},
		{name: "inbox", args: []string{"inbox", "--client", "desktop.json"}, calls: "inbox:desktop.json", out: "2\n"},
		{name: "inbox failure", args: []string{"inbox", "--client", "desktop.json"}, calls: "inbox:desktop.json", err: errors.New("no saved Google sign-in"), code: 1, errs: "no saved Google sign-in\n"},
		{name: "logout", args: []string{"logout", "--client", "desktop.json"}, calls: "logout:desktop.json", out: "Local Google sign-in removed.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			fake := &fakeSession{err: tc.err}
			code := run(context.Background(), tc.args, &out, &errs, fake)
			if code != tc.code || fake.calls != tc.calls || out.String() != tc.out || errs.String() != tc.errs {
				t.Fatalf("got code %d, calls %q, stdout %q, stderr %q", code, fake.calls, out.String(), errs.String())
			}
		})
	}
}
