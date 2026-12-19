# Docker SDK migration

## Compatibility policy

Raise the minimum supported Docker Engine API to 1.40 and retain automatic version negotiation. Test Synology Docker Engine 24.0.2-1707 (API 1.43) and the existing API 1.55 hosts. Treat 1.40 as the compatibility floor and verify it before publishing that requirement. The controller-to-agent HTTP protocol, bearer authentication, and persisted configuration remain compatible during a rolling upgrade.

## Implementation

1. Select and pin compatible releases of the supported public modules `github.com/moby/moby/client` and `github.com/moby/moby/api`. Verify the selected client and the packaged Docker CLI and Compose plugin can connect to API 1.43. Review Go requirements and the dependency graph before removing the legacy module.
2. Migrate the Docker watcher, health checks, and Shell/Logs types and stream helpers. Preserve client connection options, API negotiation, cancellation, and Docker error handling. Report an incompatible daemon or invalid API override through existing health and error paths with a clear minimum-version message. Check the effect of Docker environment overrides on each client constructor.
3. Replace the API 1.39 success test with a rejection test. Verify negotiation at 1.40, 1.43, and 1.55 and cover an unreachable daemon independently. Confirm the legacy module is absent from the application dependency graph. Run the existing Go, frontend, vulnerability, and container checks.
4. On isolated Docker resources, exercise scan and health, pull and update, agent self-update, Shell/Logs, and all four Compose actions. Check both upgrade orders with a mixed-version controller and agent. Validate actual Docker Engine 24.0 or a test instance of the Synology package, including the packaged CLI and Compose plugin, and repeat the main workflows against a modern engine.

## Rollout and rollback

Release a dev build first. Verify one Synology test target and one API 1.55 test target before promoting. Record the new minimum, the removal of API 1.39 support, and affected Docker environment overrides in the changelog and installation documentation for the release that ships this change.

Keep the previous controller and agent image tags available. If negotiation, connection, updates, or Compose regress on a supported host, restore the previous image for the affected component and retain the existing configuration volume. Publish only after compatibility and security checks pass.
