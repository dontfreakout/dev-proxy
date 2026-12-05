# Contributing

Thank you for helping. dev-proxy has many users, so every change must be backward compatible.
Read [docs/compatibility.md](docs/compatibility.md) first. It lists what must not break and which test covers it.

## Branch model

- `master` holds released code. Old copies of `start-proxy.sh` download `master`, so a merge to `master` publishes the script.
- `develop` is the integration branch. Pre-releases are tagged on `develop`.
- Work happens on feature branches. They reach `develop` through a pull request. Never commit to `develop` or `master` directly.

The pull request workflow (`.github/workflows/pr.yml`) runs on pull requests to `develop` and `master`: shellcheck, unit tests, integration tests (Docker on amd64 and arm64, with default and high ports, and rootless Podman), and the differential test. For `master` it also checks that the version is a plain `X.Y.Z` (`ci/check-version.sh --stable`).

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

## Versions

The version is in two places, and they must be equal:

- `LABEL version="X.Y.Z"` in the `Dockerfile`
- the first `VERSION=` line in `start-proxy.sh`

`ci/check-version.sh` checks this. Old script copies read the version with `grep -m 1 "VERSION="`, so keep the first `VERSION=` line unchanged in form and add no earlier line with `VERSION=`.

## Which commits to tag

Tag only commits on `develop`. Never push a `v*` tag before `develop` contains the release workflow (`.github/workflows/release.yml`).
A tag push runs the workflows of the tagged commit. Until the 1.3.0 release, `master` and the older commits have the old workflow `build-deploy.yml`.
A `v*` tag on such a commit runs that old workflow. It pushes the tag and `latest` to Docker Hub, also for a pre-release.

## Cut a pre-release

A pre-release goes to GHCR only (`ghcr.io/dontfreakout/dev-proxy:X.Y.Z-dev.N` and `:dev`). It never goes to Docker Hub and never gets `latest`.

1. On `develop`, set both versions to `X.Y.Z-dev.N` (through a pull request).
2. Tag that commit on `develop` and push the tag:
   ```sh
   git tag vX.Y.Z-dev.N
   git push origin vX.Y.Z-dev.N
   ```
3. The release workflow checks the versions and the tag, runs the tests, builds amd64 and arm64 images, checks the tag policy (`ci/check-tags.sh`) and pushes to GHCR.

Testers use the image with `DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev ./start-proxy.sh`.

## Cut a release

Keep this order. The images must exist before the script reaches `master`.

1. Make the release commit: plain `X.Y.Z` in both versions, and the CHANGELOG entry. It reaches `develop` through a pull request.
2. Tag the release commit and push the tag:
   ```sh
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```
3. Wait for the release workflow. It pushes `X.Y.Z` and `latest` to Docker Hub and GHCR, and moves GHCR `:dev` to the same build.
4. Only then publish the script, as a fast-forward of `master` to the tagged commit (`^{commit}` makes this work for an annotated tag too):
   ```sh
   git push origin 'vX.Y.Z^{commit}:refs/heads/master'
   ```

Never merge to `master` before the images exist. Never push to `master` in any way other than a fast-forward.
Never tag an older stable version after a newer one: the `latest` logic of the metadata action would then move Docker Hub `latest` (and GHCR `dev`) backwards.

### Promotion rule

Release only when CI is green and a pre-release has run on `:dev` for at least one week without regressions.
Testers, and the maintainer on rootless Podman, run it during this time.

## Commit messages

Start with a prefix: `[FTR]`, `[FIX]`, `[REF]`, `[TST]`, `[DOC]` or `[CI]`.
