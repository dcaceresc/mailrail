package tui

import "strings"

func (m *model) connectWorkspaceView() string {
	base := *m
	if base.width == 0 {
		base.width = 100
	}
	if base.height == 0 {
		base.height = 24
	}
	base.screen, base.pane, base.cacheReady = inbox, messagesPane, false
	base.items, base.page, base.cursor = nil, nil, 0
	base.account, base.filter, base.filterEditing, base.accountCollapsed = "", "", false, false
	base.streamsInbox, base.loadingInbox, base.loadIncomplete = false, false, false
	rows := strings.Split(strings.TrimSuffix(base.inboxView(), "\n"), "\n")
	title := "Connect to Mailrail"
	if m.switchAccount {
		title = "Connect another account"
	}
	var lines []string
	switch {
	case m.session == nil:
		title = "Build not configured"
		lines = []string{"Get a Gmail-enabled build.", "Ask your admin or distributor."}
	case m.screen == connecting:
		if m.signingIn {
			lines = []string{"Waiting for Google sign-in…", "Finish in your browser."}
		} else {
			lines = []string{"Opening your saved session…", "No browser needed."}
		}
	default:
		connect, saved := "> ", "  "
		if m.useSaved {
			connect, saved = saved, connect
		}
		status, hint := "Connect opens your browser.", ""
		if m.status != "" {
			status, hint, _ = strings.Cut(m.status, "\n")
		}
		lines = []string{connect + "Connect Gmail", saved + "Use saved session", status, hint}
	}
	for i := max(1, len(rows)-len(base.inboxFooter())); i < len(rows)-1; i++ {
		rows[i] = inboxBand(inboxCanvas, "", base.width-1)
	}
	rows[len(rows)-1] = inboxBand(inboxStatus, helpBadge, base.width-1)
	return composeConnectOverlay(rows, base.width, base.height, title, lines)
}
