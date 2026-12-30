# Changelog

## Unreleased

- Events: retain container update attempts for 30 days or up to 1,000 entries. In Updates → server details, use History to open a container's latest retained update.
- Updates: switch between Servers and a fleet-wide Queue with pending, held and skipped updates, recent outcomes, and stale scan observations.

## v1.4.0

### Bug fixes

- Servers: reject duplicate remote agent addresses, show existing duplicates in Servers, and skip their repeated scans.
- Servers: editing a name renames the existing server and keeps its saved stacks and agent token.
- Container views: switching servers cancels the previous server's list request so an offline server cannot hold up the new selection.
- Container stacks: New stack rejects exact duplicate names. A known offline agent can still have its saved files edited, and Compose actions are rejected before submission.

- Updates: report a container update as successful only after Docker confirms the expected image and running or stopped state.
- Updates: record local automatic update failures on the affected container, matching remote scans. A missing response to an ordinary remote update is reported as unconfirmed.

### Improvements

- Updates: show failed and unconfirmed attempts in the container details. Recent outcomes are available in the existing Events buffer.
- Discord: include failed manual updates and summarize failed or unconfirmed automatic updates when update-result notifications are enabled. Reports identify the server, container, and operation stage when known.
- Container stacks: show the current Compose stage in the editor and in notifications for actions started from the stack list. Redeploy distinguishes image pulling from service startup, and failures identify the last stage when available. Older agents continue to report the overall job state.
- Container stacks: remote jobs capture Compose and `.env` when submitted. Local actions protect their existing project files from concurrent saves until completion, preserving relative paths and service environment file references.
- Stack editor: frame each file editor and its save status together, provide direct icon buttons for line wrapping, version history, and loading the previous version, and put the two-step `.env` removal button in the file toolbar. Pending removal can be undone before Save.
- Container stacks: resume watching a background job after refreshing the same tab. If the controller no longer has the job, report the outcome as unconfirmed.
- Container stacks: recover an acknowledged remote job after a controller restart by checking the original agent job ID. A lost agent job is reported as unconfirmed.
- Container stacks: when the agent supports deduplication, retry a lost submission acknowledgement with the same job ID without running Compose twice. Older agents keep the existing submission path.
- Container stacks: defer agent self-updates while Compose actions are running and reject new actions while an agent self-update is underway.
- Container stacks: use the Compose project name to find containers and reject new stack names that map to an existing project on the selected server. Block actions on existing conflicting entries.
- Stack editor: recover an interrupted save after a controller restart. Compose actions use the restored pair of Compose and `.env` files.
- Stack editor: use one toolbar icon for split view and a width icon in each file header to focus that file or restore the split view.

### New features

- Updates: show a Failed section with affected containers and reasons in server details.
- Events: open the matching Stack history entry from Details in stack notifications.
- Events: add a Stack history filter with stack operation results and stages. Retain up to 1,000 operations for 30 days across controller restarts.

- Container stacks: opt in to keeping one previous saved version of Compose, `.env`, or both. The editor shows each file's save time and can load a previous version as an editable draft. Turn off a file's history and save to remove its retained copy.
- Stack editor: show an apply status icon beside each file name. A newer Compose or `.env` version saved during a remote job stays pending after that job succeeds.

## v1.3.6

### Bug fixes

- CI: align the Go toolchain used by the vulnerability check and image builder, resolving the dependency audit failures on Dependabot pull requests.

### Improvements

- Build tooling: update the GitHub Actions for Go setup, Node.js setup, and Docker registry login.
- Stack editor: update CodeMirror autocomplete, commands, lint, and view packages.

- Docker: migrate to the maintained Moby SDK. Docker Engine API 1.40 is now the minimum. API negotiation remains automatic for supported hosts, including the Docker Engine 24.0 API level (1.43).

### Security

- Build with Go 1.27.5, update OpenTelemetry to v1.47.0, and use Alpine 3.25.1 for the runtime image. The Moby SDK migration removes the legacy dependency on `golang.org/x/net` from the application module requirements.
- Server events: authenticate `/api/servers/stream` with the `X-Contiwatch-Pin-Session` header. Clients upgrading from `?pin_session=…` must send the header. The browser reconnects after network interruptions and closes the stream when the UI is locked.

### New features

—

## v1.3.5

### Bug fixes

- Container stacks: New/Edit stack no longer loses unsaved edits when clicking outside the window, Close, or Escape. A warning lists the changed Name, Compose, and `.env` fields and directs users to Save or Cancel; Cancel preserves the previously saved configuration.
- Container stacks: editing and closing are disabled while loading, saving, or running an editor action, and duplicate saves are prevented.
- Container stacks: saving an explicit `.env` deletion now clears the editor content so a later save does not recreate the deleted file unintentionally.

### Improvements

- CI: pin checks and release runners to Ubuntu 24.04 and update Trivy Action to v0.36.0 with Node.js 24-compatible cache dependencies, retaining commit pinning and existing vulnerability gates.
- Container stacks: editor action tooltips now explain that Compose up/down, Redeploy, and Restart stack save changes before running. The user guide documents each operation, including that Restart does not apply changed service settings or environment variables to existing containers.
- Tests: added stack editor regression coverage for unsaved changes, cancellation, saving, loading/save failures, and saving before stack operations.

### Security

- Images: upgrade inherited Alpine packages during runtime builds and bypass the runtime-stage cache in checks/releases, so pinned base images do not retain outdated OpenSSL libraries flagged by CVE-2026-14456.
- Config: GET and successful PUT responses redact nested agent tokens without modifying stored credentials or controller-to-agent bearer authentication.
- Shell/Logs: bound message sizes, active connections, and stalled writes; use standard WebSocket ping/pong and close session-bound streams on logout. SSE also ends on session revocation, with subscription broadcasts synchronized against closure.
- Agents: bound HTTP response bodies and reject HTTPS-to-HTTP redirects while retaining private-network HTTP, existing tokens, legacy stack endpoints, and long operation timeouts.
- Stacks: exclude Contiwatch credentials from inherited Compose environment, retain Docker/TLS/proxy/custom settings, cap diagnostic output without interrupting pulls, and confine stored stack-file access using filesystem roots.
- Builds: exclude local credential files, pin base-image digests and CI action revisions, and update the Go builder to 1.26.8. Release metadata now passes through validated environment values rather than shell interpolation.
- Verification: gate image publication on tests, static checks, dependency audits, vendor inventory checks, and runtime OS-package scanning. Add regression coverage for controller/agent compatibility, legacy Docker API negotiation, secret redaction, stream revocation/limits, and stack-file confinement.

## v1.3.4

### Bug fixes

- Container stacks: fixed Compose up/down/redeploy on slow hosts (e.g. Raspberry Pi Zero 2 W, slow SD cards or networks) failing with `context deadline exceeded (Client.Timeout exceeded while awaiting headers)` because the controller waited for the agent in a single HTTP request.
- Container stacks: remote agent errors now show the agent's message instead of a bare HTTP status code.
- Containers: fixed switching servers sometimes leaving the previous server's containers (or its filtered search results) on screen until the next auto-refresh; responses for a no-longer-selected server are now ignored and the view reloads for the new selection.
- Containers: the active search filter is now re-applied to newly rendered container rows.
- Containers: switching servers in the Networks and Volumes views now reloads their lists.

### Improvements

- Container stacks: stack actions run as background jobs that the UI polls, so slow image pulls and container processing are no longer bound to one HTTP request.
- Container stacks: shortly before an action times out, a disappearing warning offers to extend the timeout by 10 minutes; without an extension the action times out as before. Extension is forwarded end-to-end to remote agents.
- Container stacks: a second action for the same stack is rejected while one is still running.
- Containers: the list is cleared with a loading placeholder immediately after picking another server.
- Containers: added a Containers button to the header toolbar; every header button now selects its view directly instead of toggling back to Containers when clicked again.
- Container stacks: added Restart stack to the New/Edit stack window, next to Redeploy.
- Settings: sections are now tabs (General, Notifications, Menu visibility, About) instead of a grid of uneven cards; the selected tab is remembered.
- Settings: renamed “Experimental features” to “Menu visibility”, since these switches control which sections appear in the menus. The `experimental_features` config key is unchanged.

## v1.3.3

### Bug fixes

- Updates: removed the two-minute whole-batch deadline that cancelled servers waiting behind slow remote image pulls.
- Updates: remote image pulls now use a long per-operation timeout while manual stop remains available for cancelling the batch.
- Updates: fixed remote Contiwatch containers being mistaken for the running agent solely because of their image name.
- Updates: agent self-updates are now processed last and confirmed from the refreshed agent snapshot after restart.
- Updates: protected the agent self-update endpoint from targeting a container other than the running agent.
- Updates: fixed repeated self-updates after Docker assigned a new container ID but the recreated agent retained its previous generated hostname.
- Updates: added a compatibility route for centrally upgrading pre-`0.5.34` agents that do not expose the `self` marker, including containers whose untagged image is reported only by image ID.
- Updates UI: fixed premature “finished” feedback while remote scans were still running.
- Updates UI: `Latest` no longer includes updated or failed containers, and a separate `Failed` counter makes operation errors visible.
- Discord: scan notifications now distinguish detected updates, successfully updated containers, and containers that remain outdated.

### Improvements

- Updates UI: the final batch notification reports updated, remaining, failed, and cancelled totals.
- Updates: live scan results now carry their terminal state before being broadcast to the UI.

## v1.3.2

### Bug fixes

- Mobile UI: fixed Servers and Events filter dropdowns being clipped by their single-row toolbars.
- Containers: fixed CPU/RAM columns staying empty or showing only previously selected resource cards when the resource cache contained a partial snapshot.
- Containers: resource metrics are now fetched in bounded batches and merged without discarding the last valid values after a transient error.
- Container stacks: fixed authenticated inline validation being reported as `Line 1: Validation failed: pin_required`.
- Container stacks: fixed remote operations with `env_file: .env` by placing the environment file next to the temporary Compose file.
- Container stacks: stack `.env` values can no longer be shadowed by same-named variables inherited from the Contiwatch process.
- Container stacks: validation now checks the interpolated Compose model instead of disabling interpolation.

### New features

- Servers: added an on-demand Health check with Docker Engine details, container health counts, host capacity, and Docker storage/reclaimable summaries for local and remote servers.

### Improvements

- Mobile UI: moved search into the header grid to prevent overlap, kept Servers and Events controls on one row, and prevented iOS focus zoom on form fields.
- Mobile navigation: moved contextual Containers shortcuts into the primary swipeable navigation with visible edge indicators and automatic active-item reveal.
- Mobile Servers: new installations now default to the card layout while preserving an existing saved preference.
- UI/Servers: reduced table row height and action icon size in table and card layouts.
- UI/Stacks: Compose up/down/redeploy now show in-modal progress, completion or failure and prevent duplicate actions while running.
- UI/Stacks: decoupled `.env` editing from service-level `env_file`, removed automatic Compose rewrites, and added explicit `.env` deletion.
- UI/Stacks: expanded the editor workspace with Split/Compose/.env layouts, independent scrolling, optional line wrapping, and a mobile single-editor view.

## v1.3.1

### Bug fixes

- Security: fixed PIN lockout bypass through spoofed `X-Forwarded-For`; forwarded addresses are now accepted only from explicitly configured trusted proxies.
- Security: bounded PIN attempt tracking, added a global attempt limiter, and limited request bodies, headers, and HTTP connection lifetimes to reduce memory and slow-client exhaustion risks.
- Security: browser Shell/Logs WebSockets now use short-lived, single-use tickets instead of exposing the long-lived PIN session token in the URL.
- Security: fixed theme initialization being blocked by CSP by moving the startup script to a same-origin asset; tightened WebSocket origin matching and response caching policy.
- Security: prevented Discord transport errors from leaking webhook URLs and enforced private, atomic writes for controller config and stack files.

### New features

- UI/Containers: added compact mobile container pickers for Logs, Shell, and Resources.
- UI/Containers: added a mobile focus mode that expands Logs, Shell, or Resources to nearly the full viewport and can be exited from the workspace or with Escape.
- Security: added `CONTIWATCH_TRUSTED_PROXIES` for explicit reverse-proxy IP/CIDR trust configuration.

### Improvements

- UI/Mobile: compressed the Containers top bar, added horizontal action scrolling, safe-area and visual-viewport handling, compact resource cards, and 44 px minimum touch targets.
- Security: agent tokens are compared in constant time; short legacy tokens and existing HTTP agent URLs stay compatible but now emit actionable security warnings.
- Dependencies: upgraded Go, Alpine, Docker client, WebSocket, OpenTelemetry, and frontend dependencies; added a reproducible npm lockfile and read-only Go module build.
- Build: removed committed Go/npm caches and the generated CodeMirror bundle; added Git and Docker ignore rules so reproducible builds do not retain local artifacts.
- CI: upgraded Docker GitHub Actions to their native Node.js 24 releases and removed the temporary forced-runtime compatibility flag.
- Compatibility: preserved the existing controller-to-agent bearer-token API and WebSocket proxy protocol while adding controller-side hardening.

## v1.3.0

### Bug fixes

- Security: fixed unsecured-by-default controller startup by requiring PIN in controller mode (`APP_PIN`).
- Security: fixed secrets exposure in read APIs (`GET /api/config`, `GET /api/servers`) by hiding sensitive values and exposing only `*_configured` flags.
- Security: fixed permissive WebSocket origin policy (`container shell/logs`) by validating origin.
- Security: fixed unrestricted webhook test target by enforcing Discord webhook URL validation.
- Security: fixed weak config file permission by storing `/data/config.json` with `0600`.
- Security: fixed missing UI/API lock layer by adding PIN session enforcement for protected controller API endpoints.
- Security: fixed insecure setup examples by removing predictable default PIN values from shipped controller examples.

### New features

- Security: added HTTP response hardening headers (CSP, `X-Frame-Options`, `nosniff`, `Referrer-Policy`, `Permissions-Policy`).
- API: added safe secret update semantics using sentinels for webhook (`__keep__`, `__clear__`) and token-preserve on empty value for existing remote servers.
- Security: added PIN guard (`APP_PIN`) with secure server-side PIN verification, per-window session token flow, lockout/backoff protection, and `/api/pin/*` endpoints.

### Improvements

- UI/Settings: Discord webhook value is now treated as hidden server-side secret (UI shows configured state instead of full value).
- UI/Servers: remote token handling updated for hidden tokens (`token_configured`) with safe “leave empty to keep” behavior.
- Security: removed controller HTTP Basic Auth path in favor of required PIN gate in controller mode.
- Docs: updated README/compose examples for required `APP_PIN` in controller mode and token-only agent mode.
- UI/Security: added startup PIN unlock overlay, stable inline PIN error area, topbar lock action, theme restore hardening, and per-window PIN session behavior without TTL timeout.
- UI/Security: fixed lock screen theme restore so new windows respect the saved light/dark mode before PIN unlock, without temporary dark-mode flash in light theme.
- Security: added stale server-side PIN session cleanup after prolonged inactivity so abandoned PIN tokens do not remain valid indefinitely in memory.

## v1.2.5

### Bug fixes

- UI: mobile and responsive view improvements, among other things:
    - horizontal scrolling now works properly on mobile
    - a bit more space for Logs, Shell and Resources content
- Container Networks: fixing Connect/Disconnect action where using ```name``` of network was causing ```null``` exception. Now action is buffered with fallback to ```id``` when ```name``` is empty.
- IP columns: correcting IP sorting - now it compares each of the 4 octets as numbers, so ```10.0.0.2``` correctly sorts before ```10.0.0.100```
- Update notifier: UI update check and notification was in "no update loop" due to logic misconfiguration - now fixed
- Webhook notification: correcting starting notification to reflect correct scheduler plan: basic, advanced (cron) and legacy

### New features

- Containers: added Remove action (docker rm) - now possible to remove stopped container directly from UI.
- Containers: added Volumes view (list, details modal, safe remove with blockers, and prune unused).
- Containers: added Networks view (list, details, safe remove, prune, connect/disconnect).
- Scheduler: new Basic and Advanced options to schedule update/update check. Basic: simple day and hour picker, Advanced: cron expression syntax

### Improvements

- UI: Container Networks - improving UI ergonomy
- UI: Settings - improving menu ergonomy
- Webhook notification: unifying notification content and merging them to avoid frequent and detailed notification "spam"

## v1.2.4

### Bug fixes

- UI: fix tooltip positioning near the bottom edge of the screen (no longer rendered outside viewport).

### New features

- Stacks: added Redeploy action (docker compose pull + docker compose up -d) in the stacks table and stack editor.
- UI: toast notifications are now overlay stack (bottom-right) with queueing, auto-dismiss, and per-type styling.

### Improvements

- UI: topbar Search input gently pulses when a filter is active, so it’s easier to notice that results are filtered.
- Images: correcting UI to have consistent fonts and icons size
- UI: removed browser `alert()` dialogs in favor of in-app feedback (toast/inline modal error).
- UI: added success/warning/error notifications for key actions (Containers/Stacks/Images/Servers), so users get clear feedback after operations.
- UI: scan/refresh flows now show completion notifications; selective scan skips offline servers (marked as cancelled).
- Settings/About: simplify fields (remove Repo/Release tag) and fix release link tag format (no leading `v`).
- UI: toast appearance changeg to more consistent and Contiwatch style alike


## v1.2.3

### Bug fixes

- Images: fixed remote agent mode requests (no longer incorrectly passing server=<remote name> which could cause local server not found).

### New features

- UI: Update notification in UI - sidebar's footer can show an update badge when a newer release is available.
- Settings: added About card with current version, update status and few more details like channel, repo, release tag.

### Improvements

- Containers: IP/Port columns now populate immediately on first load (no need to wait for /api/containers/resources).
- Containers: CPU/RAM now load in a 2-step way (server-side cache returned immediately when available, then refreshed in background).
- Containers: adjusted table column order + narrower RAM column (999 MB max) to free space for wider Uptime.

## v1.2.2

### Improvements

- Container Stacks: UI adjustment, space using optimisation.
- Container Stacks: New/Edit stack modal now includes quick actions (Save, Compose up/down) in the header row.
- UI: Improving user experience by icon-action increase (without changing button size).
- Containers Resources: new experimental Resources view with multi-select cards, pins, and 5s resource refresh.
- Containers Resources: faster initial loading (parallel fetch), list scroll no longer jumps on refresh, IPv4-only port bindings, and a more compact card layout.
- Servers: Remote/Local server modal now includes optional `public_ip` field for opening container services.
- Containers Resources: UI adjustment, space using optimisation, introducing icons
- Containers Resources: hyperlink on ports - link to open container services.
- Containers Resources: added Cards/Table view toggle with a Containers-style table (sortable columns, pinned rows section, default Name asc).
- Containers: table view now includes CPU/RAM/IP/Port columns (sortable).
- Images: repository grouping now only shows a group header when a repository has 2+ images.
- UI: moved the global search field from the sidebar to the topbar (centered).
- UI: added collapsible sidebar (icon-only mode with banner swapped to logo).
- Servers: Add/Edit server modal redesigned with Connection type selector (Remote agent vs Local Unix socket) plus inline help and consistent layout.

## v1.2.1

### Bug fixes

- Container stacks: `docker compose` actions no longer fail when stack name contains uppercase letters (project name is normalized to lowercase).
- Container stacks: validation markers now point to the offending line more reliably (includes `Line N` in the tooltip; best-effort mapping for Compose config errors).

### New features

- Container stacks: Compose/.env editor migrated to CodeMirror 6 (bundled in the image; no CDN).
- Container stacks: inline validation while editing (Compose via `/api/stacks/validate`, `.env` via local lint rules).
- Container stacks: destructive actions (Remove/Kill) now use an inline confirm click (no browser `confirm()` popup).
- Container stacks: optimistic per-action status labels while an operation is in progress (Deploying/Teardown/Restarting/Killing/Removing).
- Container images: new images view with repository grouping, manual refresh, pull, prune (unused/dangling), and remove-by-image-id.

### Improvements

- Container stacks: removed row expand/collapse (container list under a stack) to simplify the table UX (API `/api/stacks/containers` removed as well).
- Editor UX: YAML-friendly defaults (2-space indent, word wrap, folding, indent guides) plus basic autocomplete for common Compose keys/values.
- Dark mode: improved editor theming (gutter/cursor/tooltips/autocomplete are theme-aware).
- Containers UI: Shell/Logs/Stacks topbar title now reflects the current view.
- Containers UI: consistent typography for container lists (table vs shell/logs list), including header styling.
- Containers UI: name-leading icons added plus spacing tweaks.
- Logs UI: sidebar label updated to “Events” (container logs remain unchanged).
- Settings: optional sidebar shortcuts for container subviews (Shell/Logs/Stacks/Images) via “Container features in side bar”.

## v1.2.0

### New features

- UI ergonomy improvements
- Containers feature (experimental):
    - settings: Experimental features toggle section (Containers + Container shell/logs/stacks/images)
    - new view with server picker and container table (Name, Image, State, Uptime, Stack) plus actions (start/stop/restart/pause/kill).
    - per-column sort icons for Name and State; inline confirmation for Kill.
    - shell view (top bar button) with selectable container list and embedded terminal.
    - logs view (top bar button) with selectable container list, live stream, pause/resume, and optional timestamps.
- Container stacks (experimental):
    - stacks table with status, container counts, and per-stack actions.
    - create/edit stack compose files without deploying.
    - stack containers expansion with downed containers highlighted.

### Improvements

- Containers feature:
    - auto-refresh every 5s with in-place row updates (no list reset), manual refresh, and sort by name/state
    - action buttons use colored icons with hover backgrounds; state column uses badge-style labels
    - logs: default tail reduced to 100 lines for faster initial load.
- Container stacks:
    - stored in `/data/stacks/<server>/<stack>/` with `docker-compose.yml` and optional `.env`.
    - compose actions available: up/down/start/stop/restart/kill/rm.
- Server reachability: checking state no longer overrides online/offline once known.
- Remote shell/logs proxy: improved WebSocket close handling when switching sessions.

### Bug fixes

- Settings: Containers-dependent experimental toggles are disabled when Containers is off.
- Servers/Updates: fixed cases where remote servers could remain stuck in Checking in the UI.

## v1.1.2

### Improvements

- Mobile and responsive view: improvements and adjustments. Now mobile view is usable.
- UI: further icons implementations and UI ergonomy fixes.

## v1.1.1

### New features

- Update API now returns `old_image_id`, `new_image_id`, and `applied_image_id` for troubleshooting.

### Improvements

- Status cards: Details action now uses an icon button.
- Settings: Renamed “Global policy” to “Global update policy”.
- Update logs now include the old/new/applied image IDs.
- Servers: Server actions now use icon buttons (Edit, Maintenance/End Maintenance, Remove/Confirm remove).
- Servers: Status filter reset icon is disabled when the filter is set to All and shows “Clear filter” tooltip.
- Servers (table view): Column sizing improved (Address narrower, Status wider) and row content vertically centered.
- Status: Update checks no longer pull images; they compare registry vs local digest and keep pulls for updates only.
- Logs: Scan now reports “digest unknown”/registry digest issues in API logs for easier troubleshooting.

### Bug fixes

- Update action now verifies the recreated container uses the pulled image and retries once using the resolved image ID if needed.
- Servers: Remove flow no longer changes Edit into Cancel; clicking outside Confirm now cancels the remove confirmation.
- Status: Selective scan mode now auto-clears after a scan completes or after “Check connection”.
- Status: When updating a stopped container with “Update stopped containers (keep them stopped)” disabled, UI now shows a clear message explaining how to enable updates.
- Status: Unknown digest checks are marked as skipped with a short explanation in Details → Info.

## v1.1.0

### New features

- Live server status updates via server stream (SSE) with on-demand reachability checks.
- New CHECKING state for servers awaiting reachability confirmation.
- Maintenance mode for local/remote servers, reflected in status and scan targeting.
- New add/edit modals for local and remote servers, including token + compose copy for agents.

### Improvements

- Servers view rebuilt with table/cards layout, active/maintenance filters, and view toggle.
- Sidebar search now filters the Servers list.
- Server list renders immediately; health/status updates arrive asynchronously.
- Server name rows now use consistent status/type icons.
- Status, Settings, Servers and Logs headers/actions moved into the top bar.
- Servers filter controls consolidated into a dropdown (All/Active/Maintenance/Offline) with a one-click reset icon.
- Add server flow unified into a single modal with Local/Remote tabs.
- Servers view toggle consolidated into a single icon switch (table/cards).
- Manual refresh buttons for Servers and Status (reachability checks are on-demand).
- Reachability checks now use `/api/version`; `Last checked` reflects connection checks, not scan time.
- Added `POST /api/status/refresh` to repopulate remote scan snapshots after controller restarts.
- Added `POST /api/self-update` for safe agent self-updates.

### Bug fixes

- Offline servers no longer block the initial Servers view render.
- Newly added offline servers appear immediately while status checks run.
- Remove-confirm state no longer resets on background refresh.
- Fixed status races where stale reachability snapshots could keep a server stuck in CHECKING.
- Fixed agent self-update flow: controller now refreshes status after agent restarts and outdated counts clear correctly.

## v1.0.1

- Global policy is now synced from the controller to remote agents.
- Scheduled scans now run scan-only first, then perform updates with an explicit updating phase (local + remote).
- Status cards show an Updating badge and an Updated metric for recent updates.
- Status summary now includes a Skipped metric.

## v1.0.0

### :fire: First main release after initial development phase

### New features

- Status view redesigned with server cards, inline actions, and richer scan state badges.
- Details modal rebuilt with collapsible groups and container cards for updates and scanned items.
- Persistent local scan state across restarts.
- New notification toggles in Settings for update events.
- Remote agent support improvements: clearer server list indicators and diagnostics.

### Improvements

- Unified icon system across sidebar, status, servers list, and settings.
- Custom tooltips with better positioning and theme-aware styling.
- Theme toggle simplified to light/dark with icon indicators.
- Status summary metrics updated with clearer labels and icons.
- Global scheduler indicators added to status and server cards.

### Bug fixes

- Scan state handling corrected (pending/scanning visibility and cleanup).
- Local/remote status handling refined during scan cancel and restart.
- Self-update flow stabilized and helper logs surfaced for troubleshooting.
