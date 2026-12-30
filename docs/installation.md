# Installation and operation

Contiwatch needs a Docker Engine with API 1.40 or newer and access to its Docker socket. This applies to every engine managed by a controller or agent. Run `docker version --format '{{.Server.APIVersion}}'` on each host to check the server API. Docker Engine 24.0 reports API 1.43. Leave `DOCKER_API_VERSION` unset for automatic negotiation, or use a version supported by both the client and the engine. Docker Compose is required for the Compose installation below; source image builds also need Docker BuildKit. The published images support `linux/amd64`, `linux/arm/v7`, and `linux/arm64`.

## Controller with Docker Compose

From a repository checkout, edit [docker-compose.yml](../docker-compose.yml) and replace the `APP_PIN` placeholder with a unique, non-trivial PIN containing 4–8 digits. The controller refuses to start without a valid PIN. Keep the `/data` volume: it stores configuration and managed stack files.

The supplied Compose file publishes port 8080 on the host. Restrict access to a trusted private network or configure HTTPS through a reverse proxy. Docker socket access allows Contiwatch to manage containers on the host; give access only to trusted administrators. See [security](security.md).

```bash
docker compose up -d
```

Open `http://localhost:8080` and unlock the UI with your PIN. The Compose file uses the published image; it has no local `build` section.

To stop the controller while retaining the named data volume:

```bash
docker compose down
```

## Build and run a local image

From the repository root, set `APP_PIN` in your shell or supply an env file stored outside the checkout with `docker compose --env-file /path/to/contiwatch-local.env -f docker-compose-local.yml up -d --build`. Use a unique 4–8 digit PIN.

Local `.env` files, runtime `config.json`, credential files and common build caches are ignored by Git. The Docker build context accepts the required source and build inputs and excludes those local files, including below the source directories. Git permits `.env.example` and `.env.sample` for placeholder-only examples.

```bash
docker compose -f docker-compose-local.yml up -d --build
```

[docker-compose-local.yml](../docker-compose-local.yml) builds `contiwatch-local:dev` from the current checkout and uses its own Compose project and data volume. Open `http://127.0.0.1:8081` on the development host. Use `CONTIWATCH_LOCAL_PORT` to change the host port, or `CONTIWATCH_LOCAL_BIND` to bind to a different address on a trusted network. For a remote development host, an SSH port forward can reach the default loopback listener without publishing it on the network.

After editing the source, run the same command with `--build`. To start again using the image already built, omit `--build`. To follow logs, run `docker compose -f docker-compose-local.yml logs -f`.

To run a local build directly with Docker instead, use the commands below from the repository root. Replace the PIN placeholder before starting the container and apply the same network restrictions.

```bash
docker build -t contiwatch .
docker run -d \
  --name contiwatch \
  -p 8080:8080 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v contiwatch-data:/data \
  -e APP_PIN="SET_A_UNIQUE_4_TO_8_DIGIT_PIN" \
  contiwatch
```

The Dockerfile builds the CodeMirror bundle and Go binary, then includes Docker CLI and Compose in the runtime image. For local development prerequisites and checks, see [testing](testing.md).

## Remote agent

On the remote Docker host, edit [compose_agent.yml](../compose_agent.yml). Set `CONTIWATCH_AGENT=true` and replace `CONTIWATCH_AGENT_TOKEN` with a unique token of at least 32 random characters. Do not configure `APP_PIN` on agents. Use HTTPS or restrict the agent endpoint to a trusted private network.

```bash
docker compose -f compose_agent.yml up -d
```

Alternatively, run the published image directly, after replacing the token placeholder:

```bash
docker run -d \
  --name contiwatch-agent \
  -p 8080:8080 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v contiwatch-agent-data:/data \
  -e CONTIWATCH_AGENT=true \
  -e CONTIWATCH_AGENT_TOKEN="PUT_LONG_RANDOM_TOKEN_HERE" \
  ghcr.io/pbuzdygan/contiwatch:latest
```

Add the agent's name, URL, and matching token in the controller's Servers view. Agents expose an authenticated API rather than the interactive UI. See [configuration](configuration.md#servers) and [API authentication](api.md#authentication-and-agent-availability).

## Published images and upgrades

Stable images:

```bash
docker pull ghcr.io/pbuzdygan/contiwatch:latest
```

Development images:

```bash
docker pull ghcr.io/pbuzdygan/contiwatch:dev_latest
```

For a fixed version, use the exact release tag for stable images or `dev_<release-tag>` for development images. See [release checks and image tagging](release-check.md) for the mapping.

Before upgrading, back up configuration and stack files, and read the [changelog](../CHANGELOG.md). For the Compose controller, retain its volume and configured PIN, then run:

```bash
docker compose pull
docker compose up -d
```

For an agent, use the same commands with `-f compose_agent.yml`. Keep its token unchanged unless intentionally rotating it. Remote stack timeout extension needs agents running `1.3.4` or newer; older agents retain the synchronous compatibility path.

## Permissions and troubleshooting

The image entrypoint defaults to `PUID=1000` and `PGID=1000`, adjusts `/data` ownership, and runs the application as that user. If configuration writes fail, set these variables to your host user IDs, obtained with `id`:

```yaml
environment:
  PUID: "${PUID}"
  PGID: "${PGID}"
```

Define the interpolation values in your shell or deployment `.env` before using this example.

If Docker access fails with `permission denied while trying to connect to the Docker daemon socket at unix:///var/run/docker.sock`, check that the socket is mounted and the application user belongs to its group. Contiwatch detects the socket group automatically; set `DOCKER_GID` explicitly when needed, using the host socket group ID from `stat -c '%g' /var/run/docker.sock`.

For a controller startup failure, check that `APP_PIN` contains 4–8 digits rather than the example placeholder. An agent requires both its mode flag and a non-empty token. See the [environment reference](configuration.md#environment-variables) for defaults and compatibility aliases.
