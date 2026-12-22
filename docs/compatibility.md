# Compatibility contract

Thousands of people use dev-proxy, and copies of `start-proxy.sh` stay on their disks for years.
Every change must therefore be backward compatible. This page lists what clients depend on, and which test checks each item.

Clients:

- **Public users** run only `start-proxy.sh` (Linux and macOS, Docker or Podman). A copy of the script, from version 1.1.1 on, checks the raw `master` URL and offers `update`, which replaces the script with whatever `master` serves. From version 1.4.0 on, `master` serves a small bootstrap that downloads and runs the Go launcher.
- **Other launchers** may start the image without the script: through the engine API, with the same parameters as `start-proxy.sh`. They may run `/app/show-vhosts.sh --list` through exec without a TTY.
- Clients run `dontfreakout/dev-proxy:latest` unless they choose another image.

## Image contract

The container run command has been the same since script 1.0.11. Old scripts and other launchers use it:

```sh
$RUNNER run -d --name "$CONTAINER_NAME" --net "$NETWORK_NAME" --security-opt label=disable \
  -p "${INSECURE_PORT}:${INSECURE_PORT}" -p "${SECURE_PORT}:${SECURE_PORT}" \
  -e HTTP_PORT="${INSECURE_PORT}" -e HTTPS_PORT="${SECURE_PORT}" -e AUTOCERT=shared \
  -v "${SOCKET}:/tmp/docker.sock:ro" -v "${CONFIG_DIR}/certs:/etc/nginx/certs:z" $IMAGE_NAME
```

The image must keep the following:

| Item | Contract |
|---|---|
| `HTTP_PORT`, `HTTPS_PORT` | nginx listens on these ports **inside** the container (container port = host port). Values such as `080` or `8443` work. Unset means 80 and 443. |
| `AUTOCERT=shared` | At start, and on every container change, the image creates `shared.crt` and `shared.key`, signed by the root CA, with all vhost names as SANs (plus `localhost` and IP `127.0.0.1`). Every vhost uses this certificate, even when the container sets `CERT_NAME`. |
| Root CA files | `RootCa.pem`, `RootCa.crt` and `RootCa.key` in `/etc/nginx/certs`. Existing files are reused and never replaced: this includes roots made by older images and foreign roots made outside dev-proxy. The `ROOTCA` environment variable renames the files. |
| Docker socket | `/tmp/docker.sock`, mounted read-only. Docker and Podman (rootful and rootless). |
| `/bin/bash`, `/app/show-vhosts.sh` | `start-proxy.sh list` runs `/app/show-vhosts.sh` through `exec`. Other launchers may run `/app/show-vhosts.sh --list` without a TTY. The flags `--list` and `--json` and their output formats stay. With no vhosts, `--list` prints `No server names found in the nginx configuration.` on stdout and exits with code 1, as in 1.2.12; `--json` prints `[]` and exits with code 0. |
| `LABEL version` | Old scripts read it with `inspect --format {{.Config.Labels.version}}`. |
| Default entrypoint and command | Clients do not override them. A container restart (`unless-stopped`) works. |
| `http(s)://localhost[:port]/` | Shows the vhost page. `/vhosts.json` is a JSON array, `[{"name": "...", "url": "..."}]`, and `[]` when there are no vhosts. An entry also has `project` and `service` when the container of the host has the Compose labels `com.docker.compose.project` and `com.docker.compose.service`. More optional keys can follow, so clients must ignore unknown keys. |
| `/certs/RootCa.crt` | Downloadable from the vhost page, with the no-cache headers of the vhost page (`Cache-Control: no-store, no-cache, must-revalidate, proxy-revalidate, max-age=0` and `Pragma: no-cache`), so a browser gets a renewed root. It is the only file served under `/certs/`. Every other path under `/certs/` returns 404. |
| Unknown host | HTTP 301 to `https://localhost[:HTTPS_PORT]` when the shared certificate exists, else to `http://localhost:<HTTP_PORT>`. Over HTTP and HTTPS. |
| Upstream variables | `VIRTUAL_HOST` (comma list), `VIRTUAL_PORT` and `VIRTUAL_PROTO` keep their meaning. `VIRTUAL_PROTO` accepts `http`, `https`, `uwsgi`, `fastcgi` and `grpc`. |
| Headers to apps | The request headers that apps receive (`Host`, `X-Forwarded-*`, `X-Real-IP`, `X-Original-URI`) stay as in nginx-proxy 1.2.2, on default and custom ports. Response buffering is off and upstream keepalive is off by default (a container label can turn it on). |
| Docker Hub tags | Only plain `X.Y.Z` tags and `latest`. Pre-releases go to GHCR only. |

### Rule for upstream changes

Where the current base image (nginx-proxy 1.11.8) behaves differently from 1.2.2 for an existing setup, restore the 1.2.2 behavior.
Accept a change only when the 1.2.2 behavior was a bug for dev-proxy users. List each accepted change in the CHANGELOG.

Restored with the base image update: request headers (including `X-Forwarded-Host` with the port), `proxy_buffering off`, no upstream keepalive by default, no global client-certificate check when `ca.crt` exists in the certs folder, and the `TRUST_DOWNSTREAM_PROXY=true` default.

Known differences that are accepted or not covered (also in the CHANGELOG):

- Vhosts with `VIRTUAL_PROTO=grpc` get `grpc_set_header X-Real-IP`. nginx-proxy 1.2.2 did not set it.
- The dev-proxy server for `localhost` and unknown hosts does not include these upstream opt-ins: QUIC `reuseport` with `ENABLE_HTTP3`, `ENABLE_PROXY_PROTOCOL` and the ACME location for unknown hosts.
- `X-Forwarded-Host` always trusts the incoming header. `TRUST_DOWNSTREAM_PROXY=false` does not change it.
- A 1.2.12 bug that is fixed: on an engine with no container that has `VIRTUAL_HOST`, 1.2.12 never reloads nginx (its notify script fails with zero vhosts), so its vhost page does not answer on HTTPS until the first app starts. The new image answers at once. The tests that start a 1.2.12 proxy start an app first.

### Behavior that stays as it is

- FastCGI (`VIRTUAL_PROTO=fastcgi`) behaves as in 1.2.12. Neither image ships `/etc/nginx/fastcgi.conf`, so only `fastcgi_params` is included and `SCRIPT_FILENAME` is not set. A PHP-FPM app answers "File not found." unless it sets its own parameters.
- The image's docker-gen sees every container on the engine. On a shared engine, the vhost list contains the hosts of other projects.

## Script contract (`start-proxy.sh`)

- The raw URL `https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh` stays valid and always serves a valid stable script. From version 1.4.0 on, it is the bootstrap: a bash file that downloads the Go launcher of its version, checks the SHA-256, test-runs it, caches it and runs it. It must pass `bash -n` and, on bash 3.2, `bash --posix -n`.
- The first `VERSION=` line holds the version. Old copies read it with `grep -m 1 "VERSION="`. On `master` it is a plain `X.Y.Z`. The four `SHA256_<os>_<arch>=` lines follow it at once, in the order `linux_amd64`, `linux_arm64`, `darwin_amd64`, `darwin_arm64`.
- The Go launcher keeps every command and option of bash 1.3.0: `list`, `stop`, `update` and `uninstall`, and `-s/--secure`, `-i/--insecure`, `-n/--network`, `-c/--container`, `-h/--help` and `-v/--version`, with their parse rules, defaults, messages and exit codes. `SECURE_PORT` and `INSECURE_PORT` in the environment count as given ports. New commands (`status`, `self-update`, `cert-install`) and options (`--engine`, `--dry-run`) were added.
- The config folder `${XDG_CONFIG_HOME:-$HOME/.config}/dev-proxy/certs` stays. The launcher's settings file is `${XDG_CONFIG_HOME:-$HOME/.config}/dev-proxy/config.yaml`.
- Default ports: 80 and 443 for Docker and rootful Podman, 8080 and 8443 for rootless Podman.
- Engine choice: the launcher tries Podman first, by the sockets that it can reach (rootless and rootful Podman, then Docker, with the Docker context of the user). `--engine` and the `engine` key of the config file choose another engine.
- The bootstrap runs on bash 3.2 and BSD userland (macOS). It needs no GNU `getopt`, `perl` or `jq`. The launcher binary needs macOS 13 or later, or Linux. Older systems use the bash script of version 1.3.0.
- The container run command keeps the exact argument order shown above, plus the restart policy `unless-stopped`. A stopped proxy stays stopped.
- `update` keeps the ports of the old container (`HTTP_PORT` and `HTTPS_PORT` of its environment), unless `-s`/`-i` or `SECURE_PORT`/`INSECURE_PORT` is given, or the config file says otherwise.
- Hand-over contract: `update` downloads the script from `master` first. When it is a newer version, the old script runs `bash <new file> --prepare-update <original arguments>`, renames the new file over itself and starts it again with the same arguments and `DEV_PROXY_HANDOVER=1`. Therefore every `start-proxy.sh` on `master` must accept `--prepare-update` as the first argument, followed by the user's original arguments (it is handled before any other argument, so they never cause a usage error). The prepare run starts from a temporary file next to the script (`.start-proxy.XXXXXX`, mode 0600), so `$0` is not the user's script path. It may read the arguments, it never changes containers, networks or the script, and it exits with code 0 when ready. Every such script must also honor `DEV_PROXY_HANDOVER=1` (`update` skips its own download). A failed prepare prints `Could not prepare version <new>: kept version <own>.` and the update goes on with the old script.
- The new script works with 1.2.x images that users already have. `DEV_PROXY_IMAGE` selects another image.

### Accepted differences from bash 1.3.0

These changes are intended:

- A failed `stop` exits with code 1 (bash 1.3.0 exited with the engine's exit code).
- The `list` footer shows the real ports of the container.
- The launcher prints its own messages instead of the engine output lines (container ID, network ID).
- `update` pulls the image before it removes the old container, so "Pulling image" comes first.
- `update` and `self-update` print `Script is up to date (version <v>).` when nothing is newer.
- Colors and styles appear only in a terminal.

## How old scripts react to a new image

Checked in the git history of `start-proxy.sh`:

| Script versions | Behavior |
|---|---|
| 1.0.5 | Passes no `HTTP_PORT` or `HTTPS_PORT`. Maps 80 and 443. |
| 1.0.11, 1.0.12 | On every run, when the container's `version` label differs from the script's `VERSION`, the script removes the container, pulls `latest` and recreates it. A new `latest` reaches these users at once. |
| 1.0.14 | Exits without a message when the newest non-`latest` tag on the first Docker Hub tags page differs from the local label (about 50% of runs after a release, until the user runs `update`). A pre-release tag on Docker Hub would make this permanent. |
| 1.0.15 to 1.1.0 | Pull `latest` only on first start, after `uninstall`, or on `update`. They never update themselves. |
| 1.1.1 and later | As above, plus the self-update from `master`. |
| up to 1.2.1 | Call `tput` under `set -e` (CI needs `TERM` for them). |

Further findings:

- Old scripts exit silently on the **first** start, when no container exists yet: `VAR=$($RUNNER inspect <missing>)` fails under `set -e`. This happens with 1.0.11 and 1.1.0 always, and with 1.0.14 and 1.2.9 on about half of the runs. A second run works. The new script does not have this bug.
- The `list` command of script 1.0.11 recreates the container and never lists the vhosts, because its update check runs before the command.

Consequences:

- A merge to `master` publishes the script. It reaches users before any new image, unless the release order prevents it (see [CONTRIBUTING.md](../CONTRIBUTING.md)).
- A push of `latest` publishes the image.
- Docker Hub must carry only plain `X.Y.Z` tags and `latest`.

## How it is tested

Run the tests with `make test` (integration), `make test-unit`, `make diff-test` and `make lint`. See [CONTRIBUTING.md](../CONTRIBUTING.md).
Go tests run with `make test-go` (`go test ./...`). Integration cases are in `tests/cases/`. `tests/run.sh` builds the launcher and runs `start_and_route` once for each script in `DP_SCRIPTS` (1.0.11, 1.0.14, 1.1.0, 1.2.9 and the new script, taken from git history) and every other case once.

| Contract item | Test |
|---|---|
| Run command, ports, `AUTOCERT`, SAN list, redirects, unknown host, `/vhosts.json`, `/certs/RootCa.crt`, `show-vhosts.sh --list` and `--json`, old scripts and the new script | `tests/cases/start_and_route.sh` |
| Start without the script (the contract run command through the engine), restart policy, `show-vhosts.sh --list` without a TTY, restart of the container | `tests/cases/direct_start.sh` |
| Apps without `VIRTUAL_PORT`, several names in `VIRTUAL_HOST`, restart with the default command, root kept | `tests/cases/upstream_basics.sh` |
| FastCGI, no keepalive, no buffering, `X-Forwarded-Host` with port (this assertion runs only when the HTTPS port is not 443), websocket, `ca.crt` does not enable client certificates | `tests/cases/compat_upstream.sh` |
| Apps that start at the same moment get one shared certificate | `tests/cases/concurrent_start.sh` |
| Only `RootCa.crt` is served under `/certs/`, with no-cache headers, no key and no fallback page, also for a foreign root with a `0644` key | `tests/cases/certs_exposure.sh` |
| Vhost page without internet: styles and scripts come from the image only | `tests/cases/offline_page.sh` |
| `project` and `service` in `/vhosts.json` and `show-vhosts.sh --json`, also for one host in two projects and for special characters in a label | `tests/cases/compose_projects.sh` |
| Groups, icons, search and keyboard rules of the vhost page (`src/html/js/hosts.js`; needs Node.js, skipped without it, but not in CI) | `tests/unit/test_vhost_page.sh` |
| Zero vhosts: `[]`, the `--list` answer of 1.2.12, exit codes, the last line of `start-proxy.sh list`, nginx reload after the last app stops | `tests/cases/zero_vhosts.sh` |
| Root CA reuse, 10-year roots, warnings in the log and in the script, no replacement of roots, a failed openssl step keeps the old certificate | `tests/cases/root_ca.sh` |
| A failed replacement of the shared certificate restores the old key; a failed write of `/vhosts.json` still reloads nginx and fails the notify script | `tests/cases/publish_failures.sh` |
| New script with a 1.2.12 image and `DEV_PROXY_IMAGE`, no Docker Hub check for a custom image | `tests/cases/new_script_old_image.sh` |
| Upgrade path: script 1.2.9 runs `update` while `master` serves the new script; a newer `master` script whose `--prepare-update` fails is not installed; a `9.9.9` `master` script gets the successful hand-over (prepare runs, the file is replaced, the `DEV_PROXY_HANDOVER=1` re-exec runs, one image pull) | `tests/cases/update_path.sh` |
| `update` without `-s`/`-i` keeps the ports of the old container, and the proxy works on them; also in the hand-over to a newer `master` script (`9.9.9`), where `master` is requested once | `tests/cases/update_keeps_ports.sh` |
| Headers to apps, status codes and redirects compared with the 1.2.12 image, on the same requests | `tests/diff/run.sh` (requests in `tests/diff/requests.txt`, accepted differences in `tests/diff/accepted.txt`, empty today) |
| `ROOTCA` rename (a root named `MyCa`: created, served, key not served, checked) | `tests/cases/certs_exposure.sh`, `tests/cases/root_ca.sh` (part 5) |
| `LABEL version` | Only indirectly: `start_and_route` runs old scripts that read it, and `new_script_old_image.sh` checks the label of a 1.2.12 image. No test reads the label of the new image directly. |
| Default entrypoint and command | `tests/cases/upstream_basics.sh` (checks that PID 1 runs `forego start -r`) |
| Option parsing and command dispatch (bash 1.3.0 rules), ports and setup questions, config file, engine discovery and choice, container run spec, update checks, port keeping of `update`, `status`, `cert-install`, `--prepare-update`, hand-over and `DEV_PROXY_HANDOVER`, `self-update` with checksums and signatures, the signature check of the release (`tools/sign -verify`) | Go packages: `internal/cli`, `internal/config`, `internal/setup`, `internal/engine`, `internal/proxy`, `internal/app`, `internal/update`, `internal/versions`, `internal/certinstall`, `internal/buildinfo` and `tools/sign`, `tools/keygen` (`go test ./...`). The fake engine is `internal/engine/enginetest`. |
| Bootstrap: platform and checksum checks, cache, download errors (with the manual steps) and signals, no unverified run, test-run errors, `--prepare-update`, `DEV_PROXY_HANDOVER`, a run through `PATH` and in POSIX mode | `tests/unit/test_bootstrap.sh` |
| Launcher commands: `status` exit codes, `cert-install --dry-run`, `self-update` when nothing is newer | `tests/cases/launcher_commands.sh` |
| First setup: no question without a terminal, port questions in a terminal, answers in the config file | `tests/cases/setup_questions.sh` |
| A container made by another launcher (restart policy `unless-stopped`) is imported into the config file; other port options keep it and print a note | `tests/cases/config_import.sh` |
| Direct upgrade from 1.2.9 (no bridge): the old script writes the bootstrap over itself, the next run downloads the launcher and imports the container | `tests/cases/direct_from_1_2_9.sh` |
| Hand-over from bash 1.3.0 to the launcher: prepare, checksum check, same ports, restart policy; a wrong checksum keeps the old script | `tests/cases/handover_from_1_3_0.sh` |
| Build-time edits to the upstream template fail loudly | `tests/unit/test_edit_template.sh` |
| Version guard (`ci/check-version.sh`, also `--bootstrap`), tag guard (`ci/check-tags.sh`), release-branch guard (`ci/check-branch.sh`), release flags (`ci/tag-flags.sh`), checksum writer (`ci/write-checksums.sh`), checksum check of the release binaries (`ci/check-checksums.sh`, also `--if-changed`), check of the published release binaries (`ci/check-release-assets.sh`) and release notes (`ci/changelog-notes.sh`) | `tests/unit/test_ci_checks.sh` |
| The unit test runner itself | `tests/unit/test_run.sh` |

The integration tests replace the engine, `curl` and `ping` with shims (`tests/shims/`), so no test touches the real Docker Hub or `master`. The Go tests use a fake engine and local servers.
Not covered by a test: the first-start silent exit and the `list` behavior of old scripts (documented above), and the Docker-engine path and the ports 80 and 443 (these run in CI only).
