# Mailrail

Mailrail is a read-only terminal client for Gmail. It does not read Thunderbird data or send email. Google Chat, Outlook, and Proton Mail are not available.

## Google Workspace prerequisites

1. In a Cloud project approved by your organization, enable the Gmail API and [configure Google Auth Platform](https://developers.google.com/workspace/guides/configure-oauth-consent). Use the **Internal** audience if only your Workspace organization's users need access. Check that your administrator allows the OAuth client and Gmail read-only scope.
2. Use an available, unlocked system credential store (on Linux, a running Secret Service keyring). Mailrail stores one session per OAuth client ID in the OS keyring under `mailrail`; it has no plaintext fallback.

## Provision a Gmail-enabled build

1. In Google Cloud, create an organization-approved **Desktop app** OAuth client and download its JSON.
2. In a private release workspace, place the JSON at `internal/tui/oauth/desktop-client.json`. This exact input is Git-ignored. Keep other `desktop-client.*` files (such as backups) out of that directory. Never stage the JSON (including with `git add -f`), or commit OAuth JSON or session tokens.
3. Build with Go 1.26 or later using `go build .`. Go embeds the JSON at build time; the executable needs no config file at runtime. The Desktop client configuration is extractable from the binary, so distribute that build only as approved by your organization. Keep session tokens out of release inputs and artifacts.

A build with missing or invalid provisioning shows **Build not configured** and cannot connect or use a saved session from the TUI. Use a Gmail-enabled build from your distributor or administrator. The explicit CLI commands below still accept a Desktop client file.

## Set up Gmail in the terminal

Run the provisioned Mailrail executable with no arguments (or `go run .` from a provisioned source tree) in an interactive terminal.

1. Press **Enter** on **Connect Gmail** and finish Google's read-only consent in your browser. Mailrail cannot send or change mail. To resume without opening a browser, select **Use saved session** with **Tab** or **↑/↓**, then press **Enter**.
2. If automatic browser launch fails, Mailrail shows the authorization URL. Use **←/→** or **Page Up/Page Down** to see all pages. Join the lines and pages in order without spaces, then open the full URL in a browser on the same machine so Google can return to Mailrail's loopback listener. Resizing returns to the first page.
3. Mailrail shows the first Gmail Inbox page (up to 25 messages) by message ID. Use **↑/↓** to select and **Enter** to view its Subject, From, and Date headers. This does not mark it as read. Message bodies, attachments, search, and further pages are not available.

Use **r** in the Inbox to refresh the first page, **Esc** to go back or cancel the current operation, and **Ctrl+C** to quit.

Run `go run . --help` for usage or `bash check.sh` (Git Bash on Windows) to check the public launch options.

## Google commands

The same client file and saved session also work with the CLI:

```sh
go run . google login  --client /path/to/desktop-client.json
go run . google inbox  --client /path/to/desktop-client.json
go run . google logout --client /path/to/desktop-client.json
```

Both sign-in routes request only Gmail read-only access and save the session after Gmail accepts it. The CLI prints the authorization URL if browser launch fails. CLI `inbox` prints the number of messages on the first page, not the mailbox total.

Reading does not write to the keyring: after access-token expiry, each read refreshes in memory. If Google rotates the refresh token and invalidates the saved one, authorize again. CLI `logout` removes the local session. An in-progress read may finish but cannot restore the session. Revoke access in your Google account to remove Google's grant.
