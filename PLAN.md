# Mailrail implementation plan

Build a keyboard-first terminal client. Linux and Windows are first-class targets for the whole application; macOS remains a planned target. **Mail** should cover the everyday Thunderbird workflow across work Gmail, personal Outlook, and Proton Mail. **Chat** should let the signed-in Google Workspace user read and reply in existing Google Chat conversations. The executable opens Google Workspace setup by default (`go run .`) with no runtime fixtures. A build provisioned with the application's Desktop OAuth configuration can authorize or reuse a Gmail session and request real inbox IDs and message metadata without asking the user for a JSON path. No live account has been verified.

## Feature checklist

### Accounts and navigation

- [ ] Add, switch, reconnect, and remove accounts. Show the active account and report connection errors without disabling other accounts.
- [ ] Open the Mail or Chat section and navigate lists, previews, and actions by keyboard. Include an in-app keybinding reference.
- [ ] Use browser-based OAuth for Google and Microsoft. Request permissions as features need them and store refresh tokens and Bridge credentials in the OS credential store, not project files.

### Mail

- [ ] Browse inbox, sent, drafts, and provider-specific folders or labels. Show unread state and load result pages on demand.
- [ ] Read messages and follow threads where the provider supports them. Prefer plain text; show a safe fallback for HTML-only mail without fetching remote images automatically.
- [ ] Search mail within the selected account. Preserve the provider's actual search behavior rather than claiming identical results across services.
- [ ] Download attachments on demand and attach local files when composing.
- [ ] Compose, save drafts, send, reply, reply all, and forward. Display the sending account before sending.
- [ ] Archive, move, and mark messages as read or unread. Expose unsupported actions explicitly rather than silently changing what they do.

### Google Chat

- [ ] List existing direct conversations and spaces visible to the signed-in Workspace user.
- [ ] Read paginated message history and refresh manually or periodically.
- [ ] Send text as the signed-in user, not as a bot. Keep permission and availability errors separate from Mail.

### Distribution and performance

- [ ] Verify the core terminal workflow and credential-store integration on both Linux and Windows, including operation without terminal graphics. Validate macOS separately. Publish binaries only for tested targets.
- [ ] For optional inline graphics, validate a compatible terminal on each of Linux and Windows. Record the terminal and version; a passing test on one platform does not validate the other.
- [ ] Document app compatibility separately from provider compatibility, especially Proton Bridge's OS and architecture requirements.
- [ ] Compare startup, idle memory, and navigation with Thunderbird using equivalent accounts and workloads. Include Proton Bridge in totals where applicable and show its contribution separately.

## Provider prerequisites

| Service | Integration | First check |
| --- | --- | --- |
| Work Gmail | [Gmail API with desktop OAuth](https://developers.google.com/identity/protocols/oauth2/native-app) | Confirm Workspace permits the OAuth client and read-only access. |
| Personal Outlook | [Microsoft Graph delegated permissions](https://learn.microsoft.com/en-us/graph/permissions-reference) | Register a client that accepts personal Microsoft accounts and list inbox messages with `Mail.Read`. |
| Proton Mail | [Proton Mail Bridge](https://proton.me/support/imap-smtp-and-pop3-setup), using local IMAP and SMTP | Confirm a paid plan, a supported [OS and architecture](https://proton.me/support/operating-systems-supported-bridge), and a running Bridge. |
| Google Chat | [Chat API with user authorization](https://developers.google.com/workspace/chat/authenticate-authorize) | Confirm Workspace permits listing spaces and reading history; validate permission to send text separately. |

## Implementation stages

### Stage 1 — Validate integrations (in progress)

1. **Verified offline:** the Google adapter lists Gmail inbox IDs, lists Google Chat spaces, and reads a page of Chat history. Tests use simulated HTTP responses. The adapter does not sign in or store credentials.
2. **Verified offline for Gmail:** browser OAuth requests Gmail read-only access and saves sessions in the operating system keyring. Outlook and Google Chat authorization and local IMAP for Proton Bridge are still pending.
3. Validate with authorized accounts. Start with Workspace permissions and check Bridge availability independently.

**Exit check:** Read one inbox page per mail provider and one history page in Chat. Record any blocked provider separately. This stage sends no emails or chat messages.

### Stage 2 — Ship a read-only TUI (Gmail setup verified with simulated services)

Runtime fixtures were removed. The TUI can configure and authorize Gmail or reuse a saved session, list up to 25 inbox IDs, and show Subject, From, and Date. Live and interactive verification, bodies, search, attachments, pagination, other mail providers, and Chat remain open.

**Exit check:** Verify keyboard navigation and confirm that switching accounts during a request never displays the previous account's results.

### Stage 3 — Complete everyday actions

Add drafts, compose, send, reply and forward, attachment upload, mailbox actions, and Google Chat text replies. Request additional provider permissions only when required.

**Exit check:** Verify changes in the corresponding provider client. Exercise expired sessions and network failures; don't blindly retry a send whose result is unknown.

### Stage 4 — Validate a Thunderbird replacement

Produce Linux, macOS, and Windows builds, document setup and provider limitations, and run a trial alongside Thunderbird.

**Exit check:** Run the daily workflow in a real terminal on each supported platform and publish comparative measurements.

## Architecture and scope

Use **Go, Bubble Tea, and Lip Gloss**. Follow Pulso's cancellable background work and stale-response protection, and SQLTerm's separation of credentials, tests, and distribution. Keep the TUI independent of Gmail, Graph, Chat, and IMAP/SMTP by defining small provider interfaces. Run UI tests with fake providers and adapter tests with simulated responses; keep live smoke tests separate and opt-in. Load message bodies and attachments on demand rather than mirroring entire accounts in the first release.

**Not in the first release:** calendar, contacts, extensions, unified inbox, full offline sync, or real-time Google Chat notifications and attachments. The goal is the daily mail workflow, not full Thunderbird or Google Chat parity.

**Next step:** run an interactive smoke test and finish Stage 1 access for each provider before connecting real accounts to the TUI.
