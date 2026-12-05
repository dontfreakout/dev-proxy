# Contributing

Thank you for helping. dev-proxy has many users, so every change must be backward compatible.
Read [docs/compatibility.md](docs/compatibility.md) first. It lists what must not break and which test covers it.

## Branch model

- `master` holds released code. Old copies of `start-proxy.sh` download `master`, so a merge to `master` publishes the script.
- `develop` is the integration branch. Pre-releases are tagged on `develop` or on the matching `release/X.Y.x`.
- `release/X.Y.x` maintains a released line X.Y (for example `release/1.3.x`). Create it from the newest `vX.Y.N` tag, and only for tags from `v1.3.0` on. Older commits have the old workflow. See "Cut a maintenance release".
- Work happens on feature branches. They reach `develop` through a pull request. Never commit to `develop` or `master` directly.

The pull request workflow (`.github/workflows/pr.yml`) runs on pull requests to `develop`, `master` and `release/**`: shellcheck, unit tests, Go tests (`gofmt`, `go vet`, `go test` on Linux and macOS), integration tests (Docker on amd64 and arm64, with default and high ports, and rootless Podman), and the differential test. For `master` it also checks that the version is a plain `X.Y.Z` (`ci/check-version.sh --stable`).

## Run the tests locally

```sh
make lint        # shellcheck 0.11.0 in a container (SHELLCHECK=shellcheck runs a local binary)
make test-unit   # unit tests, no container engine needed
make build       # build the test image dev-proxy:test
make test        # integration tests
make diff-test   # compare with dontfreakout/dev-proxy:1.2.12
```

The integration tests start a proxy on the ports 80 and 443 (or 8080 and 8443 for rootless Podman).
If another proxy already runs on your machine, use high ports and set the engine. For rootless Podman:

```sh
make lint ENGINE=podman
make build ENGINE=podman
DP_ENGINE=podman DP_HTTP_PORT=18080 DP_HTTPS_PORT=18443 make test
DP_ENGINE=podman DP_HTTP_PORT=18080 DP_HTTPS_PORT=18443 make diff-test
```

Do not run `make test` without the port variables when your own proxy holds those ports.
`make diff-test` without port variables runs twice, on the default ports and on 18080 and 18443.
The tests use fully qualified image names. They pull the test images (`traefik/whoami`, `php:8.4-fpm-alpine` and the reference image `dontfreakout/dev-proxy:1.2.12`) when the engine does not have them, so the first run needs internet access.
The test setup temporarily re-tags your local `docker.io/dontfreakout/dev-proxy:latest` and `ghcr.io/dontfreakout/dev-proxy:dev` to the test image, and restores them at the end (also after a run that crashed).

## Go launcher

`start-proxy.sh` is a small bash bootstrap. The proxy logic is a Go program (`cmd/dev-proxy`, packages in `internal/`).
The module needs the Go toolchain of `go.mod` (`go 1.27.0`, `toolchain go1.27.x`). If your local Go is older, let it download the toolchain:

```sh
export GOTOOLCHAIN=auto   # the Makefile sets this for its Go targets
make test-go              # go test ./... (no engine and no network)
make launcher             # builds build/dev-proxy for your host
```

`make test` builds its own test binary, so you do not need to run `make launcher` first.
Before a pull request, `gofmt -l .` must print nothing, and `go vet ./...` must pass.
The Go unit tests never reach a real engine or the network.

## Versions

The version is in two places, and they must be equal:

- `LABEL version="X.Y.Z"` in the `Dockerfile`
- the first `VERSION=` line in `start-proxy.sh`

`ci/check-version.sh` checks this. Old script copies read the version with `grep -m 1 "VERSION="`, so keep the first `VERSION=` line unchanged in form and add no earlier line with `VERSION=`.

The four `SHA256_<os>_<arch>=` lines right after the `VERSION=` line hold the SHA-256 of the four release binaries.
The release commit writes them: run `make release-checksums` after the version change of a release or pre-release. Run it again only to repair the sums of a release commit.
Between releases the sums are stale by design: a change to Go code or to `go.mod` does not update them.
`make release-checksums` builds the four binaries (`make release-binaries`: `-trimpath`, `-buildvcs=false`, the exact `toolchain` of `go.mod`, `CGO_ENABLED=0`) into `build/release` and writes the sums.
`ci/check-version.sh --bootstrap` checks the lines. The pull request workflow builds the binaries on every pull request, and compares the sums only when the pull request changes the `VERSION=` line or a `SHA256_` line (`ci/check-checksums.sh --if-changed`).
The release workflow builds the binaries again with the same make target and fails when one sum differs (`ci/check-checksums.sh`).

## Which commits to tag

Tag only commits on `develop` or on the matching `release/X.Y.x` branch. The release workflow checks this with `ci/check-branch.sh`: the tagged commit must be an ancestor of `origin/develop`, or of `origin/release/X.Y.x` for the X.Y of the tag.
Never push a `v*` tag before `develop` contains the release workflow (`.github/workflows/release.yml`).
A tag push runs the workflows of the tagged commit. Until the 1.3.0 release, `master` and the older commits have the old workflow `build-deploy.yml`.
A `v*` tag on such a commit runs that old workflow. It pushes the tag and `latest` to Docker Hub, also for a pre-release.

## Cut a pre-release

A pre-release goes to GHCR only (`ghcr.io/dontfreakout/dev-proxy:X.Y.Z-dev.N`). It never goes to Docker Hub and never gets `latest`. GHCR `:dev` moves only when the version is the highest of all tags.

1. On `develop` (or on the matching `release/X.Y.x`), through a pull request:
   - set both versions to `X.Y.Z-dev.N`,
   - run `make release-checksums` (the `binaries` job fails when a sum of `start-proxy.sh` differs from the built binary),
   - add a `## X.Y.Z-dev.N` section to `CHANGELOG.md` (the `guard` job fails without it, and the section is the release notes).
2. Tag that commit on `develop` or on `release/X.Y.x` and push the tag:
   ```sh
   git tag vX.Y.Z-dev.N
   git push origin vX.Y.Z-dev.N
   ```
3. The release workflow checks the versions, the checksum lines and the tag, runs the tests, builds and signs the launcher binaries, builds amd64 and arm64 images, checks the tag policy (`ci/check-tags.sh`) and pushes to GHCR.
   It then creates a GitHub pre-release with the binaries (see "Release assets").

When the `binaries` job fails at the checksum check, nothing is published yet. Delete the tag locally and on `origin`, fix the checksums through a pull request, and tag again.
When `gh release create` fails after the images are pushed, delete the partial GitHub release, then run the `publish` job again. The image push is safe to repeat.

Testers of the highest version use `DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev ./start-proxy.sh`.
Testers of another line pin the tag, for example `DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:X.Y.Z-dev.N ./start-proxy.sh`.

Push one release tag at a time. Wait until its workflow has finished before you push the next tag. The release workflow has no concurrency group, so two tags in a row never cancel each other.

## Cut a release

Keep this order. The images and the GitHub release with the four binaries must exist before the script reaches `master`.

1. Make the release commit: plain `X.Y.Z` in both versions, `make release-checksums`, and the CHANGELOG entry (`## X.Y.Z`). It reaches `develop` through a pull request.
2. Tag the release commit and push the tag:
   ```sh
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```
3. Wait for the release workflow. It pushes `X.Y.Z` to Docker Hub and GHCR, and then creates the GitHub release with the launcher binaries. `latest` (Docker Hub and GHCR) goes only to the highest stable version, and GHCR `:dev` goes only to the highest version of all tags, stable or pre-release (`ci/tag-flags.sh` computes both).
4. Check the published binaries. The script downloads the four binaries of the GitHub release and compares them with the `SHA256_` lines of `start-proxy.sh` at the tag:
   ```sh
   git fetch --tags
   ci/check-release-assets.sh vX.Y.Z
   ```
   Go on only when it prints `check-release-assets: ok`.
5. Only then publish the script, as a fast-forward of `master` to the tagged commit. Do this only for the highest stable version (`^{commit}` makes this work for an annotated tag too):
   ```sh
   git push origin 'vX.Y.Z^{commit}:refs/heads/master'
   ```

Never merge to `master` before the images and the GitHub release with the four binaries exist. Never push to `master` in any way other than a fast-forward.

### First stable release of the launcher (1.4.0)

Stable 1.4.0 replaces the bash script on `master` with the bootstrap. Before step 5 of "Cut a release", also do these checks:

1. Wait window: stable 1.3.0 (the bridge) must be on `master` for at least the agreed time before stable 1.4.0. The spec proposes 4 weeks.
   During this time, scripts from 1.1.1 on show "Script is out of date", and `update` installs 1.3.0. The longer the window, the more users take the bridge path.
2. Manual check on macOS, with the system bash 3.2 and a proxy that stable 1.3.0 started:
   - The hand-over from 1.3.0 to the launcher with `sh`. `master` still serves 1.3.0, so make a test copy of the 1.3.0 script that reads the tag instead of `master`, and run `update` with it:
     ```sh
     sed 's#/master/start-proxy.sh#/vX.Y.Z/start-proxy.sh#' start-proxy.sh > start-proxy-check.sh
     sh start-proxy-check.sh update
     ```
     The update must hand over to the launcher: `start-proxy-check.sh` is now the bootstrap, and the proxy runs on the same ports.
   - The bootstrap from stdin: `curl -fsSL https://raw.githubusercontent.com/dontfreakout/dev-proxy/vX.Y.Z/start-proxy.sh | bash -s -- status` must download the launcher and show the status (exit code 0).

### Release assets

The release workflow (`.github/workflows/release.yml`) has these jobs: `guard`, `tests`, `binaries` and `publish`.
`binaries` builds the four launcher binaries, compares their SHA-256 with the lines of `start-proxy.sh`, signs each one (`go run ./tools/sign -key-env RELEASE_SIGNING_KEY`) and writes `SHA256SUMS`.
Then it checks each signature with the public keys of `internal/update/keys.go` of the tagged commit (`go run ./tools/sign -verify`), as the launcher's `self-update` does. A wrong secret, placeholder keys or a mistake in a key rotation fails the job before anything is published.
`publish` pushes the images and then runs `gh release create`. A tag with `-` makes a pre-release. The notes come from the `## X.Y.Z` section of `CHANGELOG.md` (`ci/changelog-notes.sh`), so the section must exist.
The assets are `dev-proxy-linux-amd64`, `dev-proxy-linux-arm64`, `dev-proxy-darwin-amd64`, `dev-proxy-darwin-arm64`, a `.sig` file for each, `SHA256SUMS` and `start-proxy.sh`.
Only `publish` has `contents: write`.

### Signing keys

The launcher's `self-update` accepts a binary only with a valid ED25519 signature. The public keys are in `internal/update/keys.go`: a primary key and a backup key.

- The private primary key is the GitHub secret `RELEASE_SIGNING_KEY`. The release fails when the secret is empty, or when its signatures do not verify with the public keys in `keys.go` (also while `keys.go` has the placeholder keys).
- The private backup key stays offline (not on GitHub, not on a build machine).

Create a key pair with `go run ./tools/keygen`. It prints the private key (base64) and the public key. Run it twice, once for each key.
Put the private primary key in the secret, store the private backup key offline, and put both public keys in `keys.go`.
Never commit a private key. Never print it in a CI log.

Rule: `primaryKeyHex` in `keys.go` is always the key whose private part is in the secret `RELEASE_SIGNING_KEY`. `backupKeyHex` is the key that is kept offline.

Recovery when the primary key is lost or leaked:

1. Put the private backup key in the secret `RELEASE_SIGNING_KEY`. The old backup is now the primary key. Launchers accept it, because they hold both public keys.
2. Make one new key pair with `go run ./tools/keygen`. Its public key replaces the lost key in `keys.go`. Its private key goes offline as the new backup.
3. In `keys.go`, swap the constants, so that `primaryKeyHex` is the key in the secret and `backupKeyHex` is the new offline key.
4. Release a version with the new `keys.go`, signed with the key in the secret.

When the backup key leaks: make one new pair, replace the backup key in `keys.go` with its public key, store its private key offline, and release this in the next release, signed by the primary key.

Launchers that have not updated still trust a leaked key. But `self-update` also needs the SHA-256 from `master` (the checksum lines of `start-proxy.sh`), so the key alone cannot install a binary.
When both keys are lost, `self-update` cannot work. Users then download `start-proxy.sh` again (see the README, "Recovery").
The release builds never set the test-only key `extraKeyHex`.

### Promotion rule

Release only when CI is green and a pre-release has run on `:dev` or on its pinned tag `:X.Y.Z-dev.N` for at least one week without regressions.
Testers, and the maintainer on rootless Podman, run it during this time.

## Cut a maintenance release

Use a `release/X.Y.x` branch to fix an older line X.Y while `develop` has moved on.

1. Fetch the tags, create the branch from the newest tag of the line, and push it:
   ```sh
   git fetch --tags
   git switch -c release/X.Y.x vX.Y.N
   git push -u origin release/X.Y.x
   ```
   A line that has no stable release yet branches from the last `develop` commit of that line, before `develop` moves on.
2. Fix pull requests target `release/X.Y.x`.
3. Make the same fix in its own pull request to `develop`, unless the fix does not apply there.
4. Bump the versions and tag on the branch, as in "Cut a release". The promotion rule applies.
5. A stable release can move `master`. After such a release, merge `release/X.Y.x` back into `develop` through a pull request. On conflicts, keep the versions and files of `develop`.
   Use a real merge commit: no squash and no rebase. Else `master` stays outside the history of `develop`, and the guard fails at the next release.
   Without this merge, the next release from `develop` cannot fast-forward `master`. The release guard checks it.
   When the guard fails after the tag push (`master is not an ancestor of vX.Y.Z: merge release/X.Y.x into develop first`), merge back first. Then delete the tag (locally and on `origin`) and tag a commit after the merge.

## Bootstrap contract of `start-proxy.sh`

`master` must always serve a bash file that passes `bash -n` and has a plain `X.Y.Z` in its first `VERSION=` line.
The launcher and old scripts read the file in a fixed way. Therefore every `start-proxy.sh` on `master` must keep this contract.
It never changes:

- The first line that has the text `VERSION=` is the version line. The four lines `SHA256_linux_amd64=`, `SHA256_linux_arm64=`, `SHA256_darwin_amd64=` and `SHA256_darwin_arm64=` follow it at once, in this order, with 64 lowercase hex characters each.
  `ci/check-version.sh --bootstrap` checks this.

The `update` command downloads the script from `master` first. When the download is a newer version, the old script hands the update over to it (the hand-over):

- It accepts the option `--prepare-update` as its first argument. The original arguments of the user follow it (for example `--prepare-update update -c name`). The script handles `--prepare-update` before it acts on any other argument, so the arguments after it never cause a usage error. It prepares itself for the hand-over, and exits with code 0 when it is ready. Any other exit code stops the hand-over.
- The prepare run starts from a temporary file next to the script (`.start-proxy.XXXXXX`, mode 0600). Therefore `$0` is not the path of the user's script. The prepare run may read the arguments. It never changes containers, networks or the script.
- It honors the environment variable `DEV_PROXY_HANDOVER=1`. With it, `update` skips its own download, because the old script has downloaded the script already.

The old script runs `bash <new file> --prepare-update <original arguments>`, renames the new file over itself and starts it again with the same arguments and `DEV_PROXY_HANDOVER=1`. It removes nothing before this.

## Commit messages

Start with a prefix: `[FTR]`, `[FIX]`, `[REF]`, `[TST]`, `[DOC]` or `[CI]`.
