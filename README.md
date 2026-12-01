# Mailrail

Mailrail is a read-only terminal client for Gmail. It does not read Thunderbird data or send email. Google Chat, Outlook, and Proton Mail are not available.

## Platform support

Linux and Windows are first-class targets for Mailrail, not just for the renderer experiments. The core terminal workflow must work on both without requiring graphics support. Optional inline graphics depend on the terminal's capabilities; the reader remains usable in text mode without them. See the [implementation plan](PLAN.md) for platform validation and the macOS target.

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

1. Mailrail restores a usable saved Gmail session at launch without showing the connection dialog or opening a browser. If no session can be restored, the workspace shows **Connect to Mailrail**. Press **Enter** on **Connect Gmail** and finish Google's read-only consent in your browser. The dialog closes as soon as authorization succeeds; the Inbox then loads in the workspace.
2. If automatic browser launch fails, Mailrail shows the authorization URL. Use **←/→** or **Page Up/Page Down** to see all pages. Join the lines and pages in order without spaces, then open the full URL in a browser on the same machine so Google can return to Mailrail's loopback listener. Resizing returns to the first page.
3. Mailrail loads Gmail Inbox headers in the background, one page at a time. The bottom status shows how many messages are loaded. You can browse while it keeps loading; archived messages outside the Inbox aren't included. Each row shows `Name <address>` and the time (in the message's Date-header timezone) above its subject, which ends in `...` if truncated.
4. Use **↑/↓** to select a message. Its body loads automatically without marking it as read. Use **Page Up/Page Down** to scroll the preview or **Enter** to focus it, then **2** to return to list navigation. Mailrail renders headings, emphasis, supported colors, lists and basic table columns. Complex CSS and images are not rendered. It does not run scripts, open links, or load remote content; messages without readable HTML fall back to plain text. Attachments, search, and further pages are not available.

The default layout is **2: Stacked** (preview below the list). Press **l** to cycle through **3: Compact**, **1: Three panes**, and back to **2: Stacked**. In compact view the preview appears beneath the list; focus the reader to give it the full window. The inbox uses the canvas palette on color-capable terminals; limited-color terminals may approximate the colors. Small windows use compact view temporarily. The selected layout lasts for the current run.

The top bar shows **Mailrail** beside the active address; the sidebar groups **Gmail → account → Inbox**. Press **?** to open the shortcut guide or **Esc** to close it. **Tab** and **Shift+Tab** cycle focus. Jump directly with **1** (Accounts, also **a**), **2** (Messages), or **3** (Preview). In Accounts, **Space** (or **←/→**) toggles the Inbox branch and **Enter** returns to its messages.

Press **/** to filter loaded messages by sender or subject; incoming headers join the results as they load. **Enter** keeps the filter and **Esc** cancels editing. To clear a filter, press **/** and submit the empty field with **Enter**. **Esc** does not navigate or open the account dialog in the workspace. Press **c** to open the connection dialog. **Use saved session** reuses the current Inbox and recent previews if the program is still running. Each Google account keeps its own saved session and its own encrypted profile; connecting another account adds it instead of replacing the previous one. The Accounts pane (**1**) groups saved mailboxes by provider as a collapsible tree: **Gmail** starts open, each account has its own branch with **Inbox**, **Sent**, **Spam** and **Trash**, and **Outlook** and **Proton** appear collapsed as not available yet. Use **↑/↓** to move, **Space** to fold or unfold, and **Enter** on another Gmail account to switch to it. Only Inbox is implemented. **r** checks Gmail for Inbox changes without discarding the disk profile or leaving the workspace. If synchronization stops or some bodies are missing after it finishes, **[r] Retry sync** appears in the footer. Press **r** from any pane to sync again without returning to the connection dialog; an already-running sync is not restarted. Mailrail spaces out Gmail reads and retries temporary provider failures (HTTP 429 and 5xx), so a brief quota spike does not cut the sync short. The footer message count is how many messages are loaded so far, not a fixed limit, and **Mail loaded successfully** appears once the sync finishes with nothing pending. If Gmail cannot confirm which account is connected during a sync, the footer reports **Account not verified**, keeps the visible mail and pauses preview reads until identity is confirmed or you connect again with **c**. A failed sync never signs you out; your saved Gmail session stays in the OS credential store. Use **Ctrl+C** to quit; completed disk writes are preserved.

Run `go run . --help` for usage or `bash check.sh` (Git Bash on Windows) to check the public launch options.

## Local mail profile

Mailrail creates `profile/` next to the installed executable; with `go run .` it uses `profile/` in the working directory. The executable directory must be writable for disk synchronization. The repository ignores `profile/`; do not add it to Git or share it.

After verifying the Gmail account, Mailrail restores its saved Inbox and checks the current message IDs. After the first full sync, Mailrail asks Gmail only for Inbox messages added or removed since the saved history, so unchanged mail is not listed or downloaded again. It fetches headers and bodies only when missing and saves supported text and HTML bodies before moving to the next page. Opening a message re-checks just that message, not the whole Inbox. If you quit while syncing, previously saved headers and bodies are reused on restart. The bottom status distinguishes headers restored from disk from the number of bodies saved for pages checked so far. Attachments and mail outside the Inbox are not downloaded. Mailrail currently needs Gmail to identify the account at startup; offline startup is not supported.

Each account has an encrypted `profile.gcm`, `inbox.gcm`, and body files under `profile/v1/`. The encryption key and OAuth session stay in the OS credential store. If the keyring or profile is unavailable, Mailrail does not write plaintext. Messages removed from Inbox stop appearing after reconciliation; their encrypted body copies may remain locally. Signing out does not delete the profile.

## Google commands

The same client file and saved session also work with the CLI:

```sh
go run . google login  --client /path/to/desktop-client.json
go run . google inbox  --client /path/to/desktop-client.json
go run . google logout --client /path/to/desktop-client.json
```

Both sign-in routes request only Gmail read-only access and save the session after Gmail accepts it. The CLI prints the authorization URL if browser launch fails. CLI `inbox` prints the number of messages on the first page, not the mailbox total.

Reading does not write to the keyring: after access-token expiry, each read refreshes in memory. If Google rotates the refresh token and invalidates the saved one, authorize again. CLI `logout` removes the local session. An in-progress read may finish but cannot restore the session. Revoke access in your Google account to remove Google's grant.
