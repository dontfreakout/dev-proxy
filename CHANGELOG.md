# Changelog

## 1.4.0-dev.2
Pre-release. The image is on GHCR only (`ghcr.io/dontfreakout/dev-proxy:1.4.0-dev.2`). There is also a GitHub pre-release with the launcher binaries. See [CONTRIBUTING.md](CONTRIBUTING.md).
### Enhancements
- New vhost page with two views: project cards (the first view) and a list. An icon in the top bar switches them, and the page remembers the choice. In the cards, each project has its own color. The rows show the service name first, and have a button that copies the URL.
- The vhost page has a search field for services, projects and hosts, and works with the keyboard: `/`, the arrow keys, `Enter`, `Ctrl+Enter` and `Esc`.
- The vhost page uses a small CSS file and not the Tailwind script (419 KB) any more. It needs a browser version from 2024 or later (Chrome 123, Firefox 120, Safari 17.5).
- The vhost page groups hosts by Compose project (the container label `com.docker.compose.project`). A host without this label stays in the group of its base domain, as before. Before, all hosts of one domain were in one group, also when they came from different projects.
- `/vhosts.json` and `show-vhosts.sh --json` have the optional keys `project` and `service` for containers with the Compose labels. `name` and `url` do not change.
### Bug fixes
- The vhost page finds the icon also for names such as `api-myapp.example.com`. It uses the first label of the host name, then the Compose service, then the first word of each. `vite` has the frontend icon.
- When the proxy does not answer, the vhost page keeps the last list and says so. Before, it said "No virtual hosts found".

## 1.4.0-dev.1
Pre-release. The image is on GHCR only (`ghcr.io/dontfreakout/dev-proxy:1.4.0-dev.1`). There is also a GitHub pre-release with the launcher binaries. See [CONTRIBUTING.md](CONTRIBUTING.md).
### Enhancements
- `start-proxy.sh` is now a small bootstrap, and the proxy logic is a Go launcher. On the first run, the script downloads the launcher binary of its version from the GitHub release, checks its SHA-256 against the value in the script, test-runs it and keeps it in `${XDG_DATA_HOME:-~/.local/share}/dev-proxy/bin/`. The download URL, the commands and the options of the script stay as they are. The launcher needs macOS 13 or later, or Linux. Older systems use the script of version 1.3.0: `https://raw.githubusercontent.com/dontfreakout/dev-proxy/v1.3.0/start-proxy.sh`.
- Every command, option, default and exit code of 1.3.0 keeps working, except the accepted differences below. The `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` variables apply to the update checks.
- New command `status`: exit code 0 when the proxy runs, 3 when it does not run, 1 on an error.
- New command `cert-install`: installs the proxy root CA in the system trust store. `--dry-run` only shows the steps.
- New command `self-update`: updates the script and the launcher, but not the container. A launcher binary is accepted only with a valid signature and a matching checksum.
- New option `--engine podman|docker`. Without it, the launcher tries Podman first, by the sockets that it can reach, then Docker.
- New config file `${XDG_CONFIG_HOME:-~/.config}/dev-proxy/config.yaml` with the keys `engine`, `host`, `http_port` and `https_port`. Options win over the file. A container that exists keeps its ports, and the launcher prints a note when they differ. `update` applies the file. The launcher imports the ports of a container that an older script made.
- First setup questions: on the first setup, in a terminal, when no port option or config file gives the ports, the launcher asks for the ports.
- The proxy container has the restart policy `unless-stopped`. A proxy that you stopped stays stopped after a reboot.
- Slow engines: a rootless Podman that starts on demand has 10 seconds to answer. An engine that accepts the connection but does not answer stops `start` and `update` when no engine has the proxy container, with a hint to use `--engine`. An engine that is absent does not stop them.
- An engine that cannot be checked (also a slow one) stops the commands, as long as no other engine has the container and no engine is chosen. A pinned `host` in the config file is honored.
- `cert-install` skips an NSS database only when it already holds the same root (it compares the fingerprint).
- The bootstrap prints a manual-install line and clearer messages for an unsupported platform and for a failed test run. The `PATH` lookup of the bootstrap is fixed.
- A launcher binary is accepted only when its signature verifies with the release keys built into the launcher. The release workflow checks this too, and `ci/check-release-assets.sh` checks the published binaries against the `SHA256_` lines.
- Release assets on GitHub: four binaries (`dev-proxy-linux-amd64`, `dev-proxy-linux-arm64`, `dev-proxy-darwin-amd64`, `dev-proxy-darwin-arm64`) with `.sig` files, `SHA256SUMS` and `start-proxy.sh`.
### Accepted differences
- A failed `stop` exits with code 1.
- The `list` footer shows the real ports of the container.
- The launcher prints no engine output lines (container ID, network ID). It has its own messages.
- `update` pulls the image before it removes the old container, so "Pulling image" comes first.
- `update` and `self-update` print `Script is up to date (version <v>).` when nothing is newer.
- Colors and styles appear only in a terminal.

## 1.3.0
### Upgrade
- Script 1.1.1 to 1.2.x: run `./start-proxy.sh update`. It updates the script and the image.
  This first `update` still runs the old script. That script starts the new container on its default ports, or on the ports of `-s`/`-i` and `SECURE_PORT`/`INSECURE_PORT`. If you use other ports, give them to this `update` again, for example `./start-proxy.sh -s 9443 -i 9080 update`. From 1.3.0 on, `update` keeps the ports of the old container.
- Script older than 1.1.1: it does not update itself. Download the script again (see [Installation](README.md#installation)), then run `./start-proxy.sh update`.
### Enhancements
- Base image updated to nginx-proxy 1.11.8 (Debian 13, nginx 1.31.10, docker-gen 0.18.0). The upstream template is kept, with a dev-proxy override (`/app/dev-proxy.tmpl`) and three checked one-line edits. The build fails when an edit does not apply.
- New `DEV_PROXY_IMAGE` environment variable for `start-proxy.sh`: runs another image, for example `DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev ./start-proxy.sh`
- New root CAs are valid for 10 years (was 1024 days)
- Expiring and expired root CAs are reported: in the container log, and by `start-proxy.sh` at start. An external root (for example a company CA) is reported as managed elsewhere. The warnings name the root's real file name when `ROOTCA` renames it. The README has the renewal steps.
- Added tests (`tests/`, `make test`, `make diff-test`), CI guard scripts (`ci/`) and pull request and release workflows. Pre-releases go to GHCR only. Docker Hub receives only `X.Y.Z` and `latest`.
- Added `docs/compatibility.md` and `CONTRIBUTING.md`
- `update` keeps the ports of the old container (`HTTP_PORT` and `HTTPS_PORT` of its environment). Before, `update` started the new container on the default ports. A port given with `-s`/`-i` or `SECURE_PORT`/`INSECURE_PORT` wins.
- `update` downloads the new script first. When it is a newer version, the old script lets the new one do the update (`--prepare-update`, `DEV_PROXY_HANDOVER=1`). Nothing is removed before. When the new script cannot prepare, the update goes on with the old one. The contract is in [CONTRIBUTING.md](CONTRIBUTING.md).
- Release branches `release/X.Y.x` for maintenance releases. Tags are allowed on `develop` or on the matching release branch. `latest` goes only to the highest stable version, and GHCR `:dev` only to the highest version of all tags.
### Bug fixes
Image:
- `/certs/` serves only the root certificate (`RootCa.crt`). `.key`, `.pem`, `.srl`, other files and missing paths return 404. Before, a key could be downloaded when its file mode allowed it, and a missing path returned the vhost page.
- nginx reloads when the last app stops, and `/vhosts.json` is `[]` when there are no vhosts (before, `show-vhosts.sh --json` printed `{}` and exited with code 1)
- On a start with no apps, the vhost page answers at once. In 1.2.12 the notify script failed with zero vhosts, so nginx kept its start configuration (port 80 only) until the first app started.
- Fixed a stale shared certificate after containers start in quick succession. `shared.crt` and `shared.key` are now replaced by new files, runs of the notify script are serialized, and `ssl_object_cache_inheritable off` is set. The files are owned by root, with mode 0644 and 0600, when the container writes them. Owner and mode changes made on the host are lost when the certificate is made again.
- A failed openssl step keeps the old certificate pair. When the new certificate cannot replace the old one, the old key comes back, so the live key and certificate always match.
- A failed write of `/vhosts.json` is reported: the notify script still reloads nginx and exits with code 1.
- The vhost page works offline: it uses the local Tailwind file instead of the CDN
- `/app/show-vhosts.sh --json` no longer runs `{}` as a command

`start-proxy.sh`:
- A command after the options works (`./start-proxy.sh -s 8443 stop` started the proxy instead of stopping it)
- `--network` and `--container` take a value
- No GNU `getopt` needed: the script works with the bash 3.2 and BSD tools of macOS. The forms `-sV` and `--secure=V` work. A lone `--` is accepted, as before.
- Rootful Podman gets ports 80 and 443
- The Docker default HTTP port is 80 (was `080`)
- The certs folder is created on the first start
- No silent exit on the first start (when no container exists)
- `uninstall` no longer creates the network first
- `stop` (also in `uninstall` and `update`) shows the error of the engine when the container cannot be stopped, and exits with the engine's exit code. Before, it exited without a message.
- `list` works without a TTY and with zero vhosts
- Help text has colors only on a terminal (no literal `\033[1m`)
- An unknown command word still starts the proxy, now with a warning
- Update checks no longer ping google.com and no longer run at random. They print a note and never pull an image. Each request waits at most 1 second for a connection. When the script request fails (offline), the Docker Hub request is skipped.
- Images are pulled only on the first start and on `update`
- Self-update accepts only a valid stable script (checked with `bash -n` and its first `VERSION=` line) and replaces the file atomically. A pre-release script is told about the matching stable release.
- Docker Hub tags are read with `page_size=100`. Pre-release tags are ignored.
- Removed the `_migrate` function (no released version needed it)
### Compatibility notes
Restored from nginx-proxy 1.2.2, where 1.11.8 behaves differently:
- request headers to apps, including `X-Forwarded-Host` with the port
- `proxy_buffering off`
- upstream keepalive is off by default (the label `com.github.nginx-proxy.nginx-proxy.keepalive` can turn it on)
- a `ca.crt` file in the certs folder does not turn on client certificate checks for all vhosts
- `TRUST_DOWNSTREAM_PROXY=true` is set in the image

Accepted differences and known limitations:
- Vhosts with `VIRTUAL_PROTO=grpc` get `grpc_set_header X-Real-IP` (1.2.2 did not set it)
- The dev-proxy server for `localhost` and unknown hosts does not include these upstream opt-ins: QUIC `reuseport` with `ENABLE_HTTP3`, `ENABLE_PROXY_PROTOCOL` and the ACME location for unknown hosts
- `X-Forwarded-Host` always trusts the incoming header (`TRUST_DOWNSTREAM_PROXY=false` does not change it)
- GNU `getopt` extras that the old script accepted now exit with code 1: bundled flags such as `-hv`, abbreviated long options such as `--sec` and `--net`, `--` and `-`
- The self-update through a symlink in `PATH` replaces the symlink with a regular file

## 1.2.12
### Bug fixes
- Made the shared certificate acceptable to Safari and iOS ([#4](https://github.com/dontfreakout/dev-proxy/pull/4)):
  - certificate validity is now 825 days (Apple limit) instead of 1024 days
  - added the `serverAuth` extended key usage
  - `127.0.0.1` is now an IP SAN entry instead of a DNS entry
- Fixed the image build: Debian 11 (bullseye) is end-of-life, so `apt` now uses `archive.debian.org`

## 1.2.11
### Enhancements
- Added SSL certificate download functionality from the vhost page (see help button)
- Improved mobile responsiveness
- Updated DevProxy logo

## 1.2.10
### Enhancements
    - Add database icon support and expand frontend-related icon mappings on the vhost page

## 1.2.9
### Enhancements
 - Added a default [localhost](https://localhost) page showing all available vhosts when accessing the root URL
 - Added `--json` option to `show-vhosts.sh` command to output vhosts in JSON format
 - Added `--list` option to `show-vhosts.sh` command to list vhosts without formatting

## 1.2.2
### Enhancements
 - Replace tput with ANSI escape codes for better compatibility

## 1.2.1
### Enhancements
 - Improved `_check_image_version` function in `start-proxy.sh` to use `perl` instead of `grep` for better compatibility on MacOS

### Bug fixes
 - Fixed the issue with the `list` command not working immediately after proxy start
 - Fixed HTTPS port hadling in `list` command
 - Fixed the `_start function` in `start-proxy.sh` to ensure the network always exists before starting the container (resolves [#3](https://github.com/dontfreakout/dev-proxy/issues/3), thanks [@DominikVisek](https://github.com/DominikVisek) for reporting)

## 1.2.0
### Enhancements
- Improved `_check_image_version` function in `start-proxy.sh` to use `grep` instead of `jq` _(**fewer dependencies**)_.
- Enhanced `list` command - retry fetching server names with configurable retry interval and max attempts.
- Updated `Makefile` to support multi-platform Docker builds and push Docker manifests.
- Added `CONTAINER_TAGS_URL` variable to get rid of hardcoded url in the script.
### Bug fixes
- Updated README.md with correct repository links and additional MacOS certificate path.

## 1.1.2
### Bug fixes
 - Fix check for running container on first run

## 1.1.1
### New features
 - enable check for script updates

## 1.1.0
### New features
 - The updated script now uses awk to better sort and list out domains. The output now includes better-segregated and colored results to enhance readability.

## 1.0.17
### Bug fixes
- Fix nginx configuration for unlimited content size

## 1.0.16
### New features
- Allow unlimited content size in requests

## 1.0.14
### New features
- Better automatic update of the proxy container

## 1.0.12
### Bug fixes
- Remove 60s proxy read and send timeout

## 1.0.11
### New features
- Command to list available vhost urls `./dev-proxy.sh list`
- Automatically check if docker image is up-to-date with the latest version and pull it if not

## 1.0.6
 - Initial release
