# User guide

## Container policies

Set a container label to override the global policy:

- `contiwatch.policy=notify_only`: compares registry metadata with the local image digest and detects updates without recreating containers. Notifications depend on the Discord settings.
- `contiwatch.policy=update`: pulls the image and recreates the container with its existing configuration when an update is needed. A previously running container is started again.
- `contiwatch.policy=skip`: skips update checking for the container and records it as intentionally skipped.

The default global policy is `notify_only`. Controllers synchronize it to remote agents; labels still take precedence. Stopped containers are skipped for updates unless `update_stopped_containers` is enabled, in which case they are updated but remain stopped. Paused containers are skipped. The status summary includes a Skipped metric.

## Scans, servers, and events

Run a manual scan from Updates or enable the scheduler in settings. Automatic scans are disabled by default. Basic, Cron, and legacy interval schedules are described in [configuration](configuration.md#scheduler).

A full manual or scheduled batch has no shared wall-clock deadline. Individual remote scan, update, and restart-verification operations remain bounded. Stop a manual batch through the UI or `POST /api/scan/stop`.

Server maintenance mode pauses scans and updates per server. `Last scan` refers to the update-check scan; `Last checked` in server tooltips refers to a reachability check, not a scan. Events supports All, Info, Warn, and Error level filters. A Debug filter and debug configuration are still [proposed](events-debug-filter-plan.md), not available settings.

Settings → Menu visibility controls access to container management views and optional sidebar shortcuts. Views cover containers, stacks, images, networks, volumes, shell, logs, and resource metrics. Notification scenarios and their switches are described in [Discord notifications](discord-webhook.md).

Select **Update history** in the **Events** filter menu to review manual updates and updates triggered by scans, including scheduled scans. Each entry shows the time, server, container, trigger and outcome, with a stage or failure summary when available. In **Updates → Details**, select **History** next to **Info** to open the container's latest retained update. The controller keeps up to 1,000 attempts for 30 days across restarts. Clearing ordinary Events leaves this history intact.

In **Updates**, switch from **Servers** to **Queue** to see pending, held, skipped and recent update attempts across servers. Each item shows the image, available digests, the last scan time and the reason or outcome. **Details** opens the matching container card with its existing update action and history link. The queue reads scan results already held by the controller. An offline agent's last available observation is marked **Stale**.

## Stack editor and env

The stack editor stores `docker-compose.yml` and an optional `.env` independently. The `.env` file is passed to Docker Compose for `${VARIABLE}` interpolation and placed next to the Compose file for local and remote operations.

If the controller stops before a save completes, the next editor load, save, or Compose action restores the previous pair of files and any affected file history. An interrupted first save can be retried. Compose actions are blocked if recovery cannot finish.

Contiwatch uses the same Compose project name when running actions and counting the project's containers. New stack rejects an exact duplicate and aliases such as `Media` and `media` on the same configured server. If both entries already exist, Contiwatch shows a project conflict and blocks Compose actions for both. You can still open and edit their saved files. The same project name can be used on separate servers. Renaming a server in Servers keeps its saved stacks and their Docker project names.

The editor does not add or remove service-level `env_file` entries. Add `env_file: .env` to a service only when all values should also be injected into its container environment. It is not required for Compose interpolation. Removing `.env` is an explicit, confirmed editor action.

Validation evaluates the interpolated Compose model. Stack `.env` variables take precedence over same-named variables inherited from the Contiwatch process, preventing controller configuration from changing a managed stack accidentally.

In New stack and Edit stack, clicking outside the editor, Close, or Escape keeps the editor open when Name, Compose, or `.env` has unsaved changes. The warning lists the changed fields. Save validates and persists the configuration; Cancel discards unsaved edits and leaves the previously saved files intact. Saving with the toolbar icon keeps the editor open. Closing and editing are disabled while loading, saving, or running an editor action.

The editor's Compose up, Compose down, Redeploy, and Restart stack buttons all validate and save the current configuration first. If validation or saving fails, the operation does not start. Once saving succeeds, the configuration remains saved even if the subsequent operation fails; Cancel cannot undo that save. The corresponding buttons on the stacks list operate on the saved files directly.

- **Compose up** runs `docker compose up -d`, creating, starting, or recreating services as needed to apply the saved configuration.
- **Compose down** runs `docker compose down`, stopping and removing the stack's containers and networks without requesting volume deletion.
- **Remove stack** runs `docker compose rm -f -s` to stop and remove service containers, then deletes the files stored by Contiwatch if Compose succeeds. The Compose project network can remain.
- **Redeploy** runs `docker compose pull` followed by `docker compose up -d`; it does not force recreation of unchanged containers.
- **Restart stack** runs `docker compose restart` for existing containers. Restart does not apply changed service settings or environment variables to those containers; use Compose up or Redeploy to apply such changes.

Saved stack files are available to edit and save while a remote server is offline. Compose actions become available again when Contiwatch sees the agent online.

The stack editor opens with both file panels by default. Use the split icon in the toolbar to switch between both files and the last expanded file. The width icon in a file header expands that file or returns to the split view.

The icon beside each file name is green when its saved version was used by the last successful Compose up or Redeploy, orange when its saved changes are pending, and muted when the editor has an unsaved draft or has no deployment confirmation. Hover over the icon or focus it to read the status. A save during a remote job can leave a newer file pending after that job succeeds. The status is independent of whether services are currently running.

### Previous file versions

Each stack can retain one previous Compose file and one previous `.env` independently. Both options are off by default. Use the **Enable version history** or **Disable version history** icon for the relevant file, then click **Save**. The history icon beside it loads the previous version when one is available. A successful save updates the previous version only for an enabled file whose contents or presence changed. Disabling an option and saving removes that file's previous version from Contiwatch. Backups have their own retention.

The history icon loads that file into the editor as an unsaved change. If the draft has unsaved edits to that file, confirm before replacing them. If the previous version had no `.env` file, the history icon marks it for removal on Save. The same **Undo** action cancels both a history-based removal and a confirmed **Remove .env** action in the file toolbar. The trash icon becomes a checkmark for confirmation. Review it and click **Save** to store it, then use **Compose up** to apply it to the stack. The timestamps beside the controls show when each current file was written. An older `.env` can still contain previously used credentials, so enable its history only where that is intended.

### Background actions and timeouts

Stack actions run as background jobs polled by the UI. A second action for the same stack is rejected while one runs. Limits are 10 minutes for `up`/`pull`, 20 minutes for `redeploy`, and 3 minutes for other actions.

The editor and stack action notifications show the current Compose stage when available. Redeploy shows image pulling followed by service startup. If an action fails, the reported stage identifies the last Compose subcommand. Older agents may only report the overall job state.

A remote job captures the saved Compose and optional `.env` files at submission. A later save applies to subsequent remote jobs. A local action uses the existing project directory so relative paths and service-level `env_file` references retain their meaning. Saving the same local stack returns a conflict while the action is using its files. Once the action finishes, retry the save. An action that removes a stack also reserves its stored project until it finishes. These protections apply to changes made through Contiwatch.

Refreshing the same browser tab reconnects to stack jobs started in that tab and shows progress or the final outcome in notifications. Reconnecting requests job status without submitting the action again. If the controller has lost the job, for example after a restart, the result is reported as unconfirmed. Check the stack state before retrying.

With a current agent, the controller saves a job ID before submission. If the acknowledgement is lost, the controller can retry once with that ID and the original agent instance. The agent returns the same job if it already accepted it. If the agent restarted in the meantime, the result is unconfirmed. Older agents keep the existing submission path, and the controller can recover an older agent's background job once it has received the job ID.

After a controller restart it queries the original job using the configured agent credentials. If polling reaches the controller timeout, it checks the same job for up to 30 additional seconds. If the configured target changed or the agent no longer tracks the job, the result is unconfirmed. Finished job records are retained for 15 minutes.

About 90 seconds before the limit, a warning offers an Extend button that adds 10 minutes. Without extension, the action stops when its timeout expires. Remote extension requires agent version `1.3.4` or newer; older agents fall back to synchronous execution without extension. See the [stack API](api.md#stacks).

In **Events**, select **Stack history** in the filter menu to see stack operations on all configured targets. Each entry shows its time, server, stack, action, result, and last reported Compose stage. History survives controller restarts and retains the latest 1,000 operations within 30 days. Clear log applies to ordinary Events. Select **Details** in a stack notification to open its matching history entry.

## Duplicate agent addresses

Contiwatch rejects duplicate agent addresses when adding a remote server or changing its address. Existing duplicates remain visible in Servers along with their saved stacks. The first configured entry owns the scan and its maintenance setting. All-server and scheduled scans skip subsequent entries for that address.

## Server health check

The Servers view provides an on-demand health check for local Docker daemons and remote Contiwatch agents. It reports Docker Engine/API versions, OS/architecture, CPU and memory capacity, container state and health counts, and Docker disk usage for images, containers, volumes, and build cache. Storage results include potentially reclaimable amounts reported by Docker.

It does not report live host CPU/RAM percentages or host filesystem free space, which require host-level metrics beyond Docker socket access. Health data is collected only on request because disk usage calculation can be expensive.

## Updates and agent self-update

In **Updates**, open a server's **Details** and expand **Failed** between **Skipped** and **Scanned containers**. The section lists containers with an error in the current result. The card shows the reason and labels an unconfirmed update separately.


Update results include old, new, and applied image IDs for troubleshooting. Scan entries use `self=true` only for the container running the responding Contiwatch process. Controllers update that agent last and verify its post-restart status. Detection also uses Docker runtime metadata so a stale generated hostname does not route self-update through regular in-process recreation.

An agent with a Compose action in progress defers self-update and reports that the update can be retried after Compose finishes. Once the agent starts its self-update, new Compose actions are rejected until the agent restarts or the helper exits. Existing Compose job status remains available while the agent is online.

Legacy agents without the self marker are recognized conservatively by their Contiwatch image and agent-style container name. See [API update contracts](api.md#scan-and-update-contracts) for the helper endpoint and [installation](installation.md#published-images-and-upgrades) for deployment upgrades.
