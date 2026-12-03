package tui

import (
	"fmt"
	"mime"
	"net/mail"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"mailrail/internal/google"
)

type inboxLayout uint8

const (
	stacked inboxLayout = iota
	compact
	threePane
)

func (l inboxLayout) label() string {
	switch l {
	case compact:
		return "Layout 3: Compact"
	case threePane:
		return "Layout 1: Three panes"
	default:
		return "Layout 2: Stacked"
	}
}

type inboxEntry struct {
	id, from, name, address, subject, date, clock string
	unavailable                                   bool
}

func formatEntry(meta *google.MessageMetadata) inboxEntry {
	if meta == nil {
		return inboxEntry{unavailable: true}
	}
	subject := meta.Subject
	if decoded, err := (&mime.WordDecoder{}).DecodeHeader(subject); err == nil {
		subject = decoded
	}
	e := inboxEntry{id: meta.ID, from: terminalText(meta.From), subject: terminalText(subject), date: terminalText(meta.Date)}
	if from, err := mail.ParseAddress(meta.From); err == nil {
		e.name = strings.TrimSpace(terminalText(from.Name))
		e.address = terminalText(from.Address)
		e.from = "<" + e.address + ">"
		if e.name != "" {
			e.from = e.name + " " + e.from
		}
	}
	if e.from == "" {
		e.from = "Unknown sender"
	}
	if e.subject == "" {
		e.subject = "(No subject)"
	}
	if date, err := mail.ParseDate(meta.Date); err == nil {
		e.clock = date.Format("15:04")
	}
	return e
}

func (m *model) visibleLayout() inboxLayout {
	if (m.width > 0 && m.width < 55) || (m.height > 0 && m.height < 18) {
		return compact
	}
	return m.layout
}

func (m *model) inboxView() string {
	width, height := m.width, m.height
	if width == 0 {
		width = 100
	}
	if height == 0 {
		height = 24
	}
	width = max(0, width-1)
	layout := m.visibleLayout()
	rows := m.inboxHeading()
	footer := m.inboxFooter()
	for i, row := range rows {
		rows[i] = inboxBand(inboxBar, row, width)
	}
	main, preview, listRows, previewRows, rail := m.inboxDimensions()
	list := func(w, h int) []string {
		if h < 3 {
			return inboxSurface(m.messageList(w, h), w, h, inboxCanvas)
		}
		header, label := inboxBar, "Inbox"
		if m.pane == messagesPane {
			header, label = inboxActive, "▸ Inbox"
		}
		return inboxSurface(append([]string{inboxBand(header, label, w)}, m.messageList(w, h-1)...), w, h, inboxCanvas)
	}
	reader := func(w, h int) []string {
		content := m.messagePreview(w, h)
		if len(content) > 0 && m.pane == previewPane {
			content[0] = inboxBand(inboxActive, "▸ "+content[0], w)
		}
		return inboxSurface(content, w, h, inboxCanvas)
	}
	var body []string
	if m.pane == accountsPane && !rail {
		body = inboxSurface(m.accountRows(width), width, m.remainingWorkspaceRows(), inboxRail)
	} else {
		switch layout {
		case compact:
			if m.screen == detail {
				body = reader(main, previewRows)
			} else {
				body = list(main, listRows)
				if previewRows > 0 {
					body = append(body, inboxBand(inboxRule, strings.Repeat("─", main), main))
					body = append(body, reader(preview, previewRows)...)
				}
			}
		case stacked:
			body = append(list(main, listRows), inboxBand(inboxRule, strings.Repeat("─", main), main))
			body = append(body, reader(preview, previewRows)...)
		case threePane:
			body = joinInboxPanes(list(main, listRows), reader(preview, previewRows), main)
		}
	}
	if rail {
		railWidth := m.sidebarWidth(width)
		body = joinInboxPanes(inboxSurface(m.accountRows(railWidth), railWidth, len(body), inboxRail), body, railWidth)
	}
	rows = append(rows, body...)
	for _, row := range footer {
		style := inboxStatus
		if row == retrySyncButton {
			style = inboxActive
		}
		rows = append(rows, inboxBand(style, row, width))
	}
	if len(rows) > height {
		rows = append(rows[:max(0, height-1)], rows[len(rows)-1])
	}
	for i, row := range rows {
		rows[i] = clipInboxText(row, width)
	}
	return strings.Join(rows, "\n") + "\n"
}

func (m *model) inboxHeading() []string {
	title := "Mailrail"
	if m.account != "" {
		title += " │ " + m.account
	}
	rows := []string{title}
	if m.filterEditing || m.filter != "" {
		query := m.filter
		if m.filterEditing {
			query += "_"
		}
		rows = append(rows, "Filter: "+query)
	}
	return rows
}

const retrySyncButton = "[r] Retry sync"

func (m *model) inboxFooter() []string {
	rows := []string{helpBadge}
	if m.viewerNotice != "" {
		rows = append(rows, m.viewerNotice)
	}
	if m.canRetryInbox() {
		rows = append(rows, retrySyncButton)
	}
	if m.pane == accountsPane && m.screen != detail {
		rows = append(rows, "↑/↓ Account · Enter use")
	}
	if m.filterEditing || m.filter != "" {
		rows = append(rows, m.filterMatchLabel())
	}
	if m.streamsInbox || m.loadingInbox {
		rows = append(rows, m.inboxProgress())
	}
	return rows
}

func (m *model) filterMatchLabel() string {
	if len(m.items) == 1 {
		return "1 match"
	}
	return fmt.Sprintf("%d matches", len(m.items))
}

func (m *model) inboxDimensions() (listWidth, previewWidth, listRows, previewRows int, rail bool) {
	width := m.width
	if width == 0 {
		width = 100
	}
	width = max(0, width-1)
	remaining := m.remainingWorkspaceRows()
	layout := m.visibleLayout()
	rail = width >= 75 && layout != compact
	if rail {
		width -= m.sidebarWidth(width) + 3
	}
	switch layout {
	case stacked:
		listRows = max(2, (remaining-1)/2)
		return width, width, listRows, max(0, remaining-listRows-1), rail
	case threePane:
		left := (width - 3) / 2
		return left, width - left - 3, remaining, remaining, rail
	default:
		if m.screen == inbox {
			if m.hasLivePreview() && len(m.items) > 0 && remaining >= 4 {
				listRows = max(2, (remaining-1)/2)
				return width, width, listRows, remaining - listRows - 1, false
			}
			return width, width, remaining, 0, false
		}
		return width, width, remaining, remaining, false
	}
}

func (m *model) messageList(width, height int) []string {
	if len(m.items) == 0 {
		if m.loadingInbox {
			return []string{"Loading Inbox…"}
		}
		if m.filter != "" {
			return []string{"No messages match this filter."}
		}
		return []string{"No messages."}
	}
	stride := 2
	if height >= 5 {
		stride = 3
	}
	visible := min(len(m.items), max(1, (height+stride-2)/stride))
	start := max(0, m.cursor-visible+1)
	rows := make([]string, 0, stride*visible)
	for i := start; i < start+visible; i++ {
		if i > start && stride == 3 {
			rows = append(rows, inboxBand(inboxRule, strings.Repeat("─", width), width))
		}
		entry := m.items[i]
		prefix := "  "
		style := inboxCanvas
		if i == m.cursor {
			prefix = "> "
			style = inboxActive
		}
		if entry.unavailable {
			rows = append(rows, inboxBand(style, prefix+"Headers unavailable", width), inboxBand(style, "  Refresh to try again", width))
			continue
		}
		senderWidth := width
		showClock := entry.clock != "" && width >= 12
		if showClock {
			senderWidth -= len(entry.clock) + 1
		}
		sender := prefix + entry.senderText(senderWidth-len(prefix))
		if showClock {
			sender = padInboxText(sender, senderWidth) + " " + entry.clock
		}
		rows = append(rows, inboxBand(style, sender, width), inboxBand(style, "  "+entry.subject, width))
	}
	return rows
}

func (e inboxEntry) senderText(width int) string {
	if e.address == "" || lipgloss.Width(e.from) <= width || width < 3 {
		return clipInboxText(e.from, width)
	}
	addressWidth := lipgloss.Width(e.address) + 2
	if e.name == "" || width < 8 {
		return "<" + clipInboxText(e.address, width-2) + ">"
	}
	nameWidth := min(lipgloss.Width(e.name), max(min(6, width-5), width-min(addressWidth, 15)-1))
	address := "<" + clipInboxText(e.address, width-nameWidth-3) + ">"
	return clipInboxText(e.name, nameWidth) + " " + address
}

func (m *model) messageHeaders() []string {
	rows := []string{"Message headers"}
	if len(m.items) == 0 {
		return append(rows, "No message selected.")
	}
	entry := m.items[m.cursor]
	if entry.unavailable {
		return append(rows, "Headers unavailable.", "Refresh to try again.")
	}
	return append(rows, "Subject: "+entry.subject, "From: "+entry.from, "Date: "+entry.date)
}

func joinInboxPanes(left, right []string, width int) []string {
	rows := make([]string, max(len(left), len(right)))
	for i := range rows {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		rows[i] = padInboxText(l, width) + inboxRule.Render(" │ ") + r
	}
	return rows
}

func padInboxText(text string, width int) string {
	text = clipInboxText(text, width)
	return text + strings.Repeat(" ", max(0, width-lipgloss.Width(text)))
}

func clipInboxText(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if width < 3 {
		return ansi.Truncate(text, width, "")
	}
	return ansi.Truncate(text, width, "...")
}
