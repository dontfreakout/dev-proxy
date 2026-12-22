<a name="readme-top"></a>

<br />
<div align="center">
<h3 align="center">Local Docker Reverse Proxy</h3>

  <p align="center">
    Reverse proxy for local development with Docker or Podman
    <br />
    <a href="https://github.com/dontfreakout/dev-proxy"><strong>Explore the docs »</strong></a>
    <br />
    <br />
    <a href="https://github.com/dontfreakout/dev-proxy/issues">Report Bug</a>
    ·
    <a href="https://github.com/dontfreakout/dev-proxy/issues">Request Feature</a>
  </p>
</div>

<!-- TABLE OF CONTENTS -->
<details>
  <summary>Table of Contents</summary>
  <ol>
    <li>
      <a href="#getting-started">Getting Started</a>
      <ul>
        <li><a href="#prerequisites">Prerequisites</a></li>
        <li><a href="#installation">Installation</a></li>
        <li><a href="#what-the-script-does">What the script does</a></li>
        <li><a href="#manual-install-of-the-launcher">Manual install of the launcher</a></li>
        <li><a href="#recovery">Recovery</a></li>
      </ul>
    </li>
    <li>
      <a href="#usage">Usage</a>
      <ul>
        <li><a href="#engine-choice">Engine choice</a></li>
        <li><a href="#configuration-file">Configuration file</a></li>
        <li><a href="#ssl-certificate">SSL certificate</a></li>
        <li><a href="#root-ca-expired">Root CA expired</a></li>
        <li><a href="#testing-pre-releases">Testing pre-releases</a></li>
      </ul>
    </li>
    <li><a href="#roadmap">Roadmap</a></li>
    <li><a href="#contributing">Contributing</a></li>
    <li><a href="#license">License</a></li>
    <li><a href="#acknowledgments">Acknowledgments</a></li>
  </ol>
</details>

## Getting Started

### Prerequisites
To use this project you need to have Docker or Podman installed. No other dependencies are required.
The script runs with the system bash on macOS (bash 3.2). GNU `getopt` is not needed.
The launcher that the script downloads needs macOS 13 or later, or Linux.
For an older system, see [What the script does](#what-the-script-does).

### Installation
You can download the script and run it from there. Alternatively you can clone the repository and run the script from there

#### Download the script
```sh
curl -O https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh
```

#### Change permission
```sh
chmod +x start-proxy.sh
```

#### Optional: move the script to a directory in your PATH
for example:
```sh
mv start-proxy.sh ~/.local/bin/dev-proxy
```
Keep the script as a real file in your `PATH`, not as a symlink. The `update` command replaces the script file.
If you use a symlink, `update` replaces the symlink with a regular file.

### What the script does
Since version 1.4.0, `start-proxy.sh` is a small bootstrap. The proxy logic is in a launcher binary (written in Go).
On the first run, the script does these steps:

1. It downloads the launcher binary for its own version, your system and your CPU from the GitHub release.
2. It checks the SHA-256 of the binary against a value that is written in the script.
3. It test-runs the binary.
4. It keeps the binary in `${XDG_DATA_HOME:-~/.local/share}/dev-proxy/bin/` and runs it.

Later runs use the kept binary at once, with no download. The script does not change your commands: it passes all arguments to the launcher.
The launcher honors the `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY` variables for its update checks.

The launcher needs macOS 13 or later, or Linux. A system that is older cannot run it.
Use the last bash script instead:
```sh
curl -O https://raw.githubusercontent.com/dontfreakout/dev-proxy/v1.3.0/start-proxy.sh
```

#### First setup
On the first setup, the launcher asks which ports the proxy must use. It asks only when all of these are true:

- the proxy container does not exist yet,
- the command runs in a terminal,
- no port option (`-s`, `-i`) and no config file gives the ports.

The launcher writes your answers to the [configuration file](#configuration-file). It never asks again.
Without a terminal (for example in a script), it asks nothing and uses the default ports.

### Manual install of the launcher
Use this when the script cannot download the binary (for example behind a firewall).

1. Open the release page of your version on GitHub: `https://github.com/dontfreakout/dev-proxy/releases`.
2. Download `dev-proxy-<os>-<arch>` and `dev-proxy-<os>-<arch>.sig`. The `<os>` is `linux` or `darwin`. The `<arch>` is `amd64` or `arm64`.
   On macOS, download with `curl -fLO <url>`. macOS blocks a file that a browser downloaded. Else run `xattr -d com.apple.quarantine <file>`.
3. Check the file yourself. Compare the output of `sha256sum <file>` (macOS: `shasum -a 256 <file>`) with the `SHA256_<os>_<arch>=` line of your `start-proxy.sh`. The two values must be equal.
4. Make the folder and put the binary in it. The `<version>` is the `VERSION=` value of your `start-proxy.sh`:
   ```sh
   mkdir -p "${XDG_DATA_HOME:-$HOME/.local/share}/dev-proxy/bin"
   mv <file> "${XDG_DATA_HOME:-$HOME/.local/share}/dev-proxy/bin/dev-proxy-<version>-<os>-<arch>"
   ```
5. Make it executable: `chmod +x "${XDG_DATA_HOME:-$HOME/.local/share}/dev-proxy/bin/dev-proxy-<version>-<os>-<arch>"`.

The script runs a kept binary that exists and is executable. It does not check the file again. Therefore step 3 is your own check.
The `.sig` file is for your own checks and for `self-update`.

### Recovery
When `self-update` cannot work (for example the kept binary is broken), download `start-proxy.sh` again:
```sh
curl -fLO https://raw.githubusercontent.com/dontfreakout/dev-proxy/master/start-proxy.sh
chmod +x start-proxy.sh
```
When `master` has the same version as your old script, the script would run the same kept binary. Remove the kept binaries first:
```sh
rm -f "${XDG_DATA_HOME:-$HOME/.local/share}"/dev-proxy/bin/dev-proxy-*
```
The script then downloads a new, checked binary on the next run.
Your proxy container, the configuration file and the certificates stay as they are.

## Usage

### Configure containers you want to  proxy
You have to configure the containers you want to proxy in the `docker-compose.yml` file. 
You need to add the hostname, port and protocol to the environment variables of the container.
Also, you need to add the container and the service to the proxy network.


Example configuration:
```yaml
services:
  my-service:
    networks:
      proxy:
    environment:
      VIRTUAL_HOST: example.localhost
      VIRTUAL_PORT: 80 # port of the service
      VIRTUAL_PROTO: http # (valid options are https or http) if using https, you probably want to use VIRTUAL_PORT: 443

networks:
  proxy:
    name: proxy_network # name of the proxy network needs to be the same as in the script
```

### Configure domains
If you want to use multiple domains on one service you can separate them with a comma.
```yaml
VIRTUAL_HOST: example.localhost,example2.localhost
```


### Run the script
You can run the script using the following command. 
This will download docker image and start the proxy with default settings.

```sh
./start-proxy.sh
```

### Open the proxy localhost page
After starting the proxy, you can open the [localhost](https://localhost) page in your browser to see all available vhosts.
The page groups the vhosts by Docker Compose project. A vhost without a Compose project is in the group of its domain.

The icons in the top bar switch between project cards and a list. The page needs a browser version from 2024 or later. You can use it with the keyboard:

| Key | Action |
|---|---|
| `/` | Go to the search field |
| `↑` `↓` | Move through the services, or through the search results |
| `←` `→` in the cards | Go to the project beside |
| `→` in the list | Open the project, go to the next column, or go to the next project |
| `←` in the list | Go to the column before, or close the project |
| `Enter`, `Ctrl+Enter` (macOS: `Cmd+Enter`) | Open the service, here or in a new tab |
| `Esc` | Clear the search, or go back to the search field |

(Note: If you are using a different port for the proxy, you need to change the URL accordingly, e.g. `https://localhost:8443`)

### Command line options
**Usage:** `./start-proxy.sh [options] [command]`

#### Commands:
| Command     | Description                            |
|-------------|----------------------------------------|
| `list`      | List currently available vhost urls    |
| `stop`      | Stop the proxy                         |
| `status`    | Show whether the proxy runs. Exit code 0: runs. Exit code 3: does not run. Exit code 1: error. |
| `update`    | Update the script and the proxy container |
| `self-update` | Update the script and the launcher, but not the container |
| `cert-install` | Install the proxy root CA in the system trust store. `--dry-run` only shows the steps. |
| `uninstall` | Remove the proxy container and network |

`update` keeps the ports of the current proxy, unless you give `-s` or `-i`.
When the ports are in the [configuration file](#configuration-file), `update` applies the file.
`update` pulls the new image first. A failed pull (for example when you are offline) is only a warning: `update` then removes the old container and creates the new one with the image that your engine has already.
`update` and `self-update` print `Script is up to date (version <v>).` when nothing is newer.

#### Exposed ports:
The proxy is by default available to local machine on port 80 and 443. You can change this with parameters.
```sh
./start-proxy.sh -s 8443 -i 8080
```

#### All options:
| Option              | Description                 | Default value                            |
|---------------------|-----------------------------|------------------------------------------|
| `-s`, `--secure`    | Port for https              | 443 for docker and rootful podman, 8443 for rootless podman |
| `-i`, `--insecure`  | Port for http               | 80 for docker and rootful podman, 8080 for rootless podman |
| `-n`, `--network`   | Name of the proxy network   | proxy_network                            |
| `-c`, `--container` | Name of the proxy container | dev-proxy                                |
| `--engine`          | Container engine: `podman` or `docker` | See [Engine choice](#engine-choice) |
| `--dry-run`         | With `cert-install`: show the steps, change nothing | |
| `-h`, `--help`      | Show help                   |                                          |
| `-v`, `--version`   | Show version                |                                          |

#### Environment variables:
| Variable          | Description                                                        | Default value                    |
|-------------------|--------------------------------------------------------------------|----------------------------------|
| `DEV_PROXY_IMAGE` | Image that the script starts (see [Testing pre-releases](#testing-pre-releases)) | `dontfreakout/dev-proxy:latest` |

The script pulls the image only on the first start and on `update`. It does not update the image by itself.
At start and after `list`, the script checks for a newer stable script and image, and prints a note when one exists.
The image check is skipped when `DEV_PROXY_IMAGE` is set.

#### Engine choice
The launcher chooses the engine in this order:

1. `--engine podman|docker`, else the `engine` or the `host` of the [configuration file](#configuration-file). The launcher then uses only that engine.
   When it does not answer, `start` and `update` in a terminal ask which engine to use. Else the launcher stops with an error.
2. Else the engine that has the proxy container already. When more than one engine has it: Podman.
3. Else the engines that answer. When only one answers, the launcher uses it.
   When more than one answers on the first setup in a terminal, the launcher asks which one to use and saves the answer in the configuration file.
   Without a terminal, it uses Podman (the rootless socket when it exists).

When the launcher cannot check an engine for the container, and no other engine has the container, the launcher stops with an error.
This happens when an engine answers but the check fails (for example, its API is too old).
It also happens when the engine socket accepts the connection but the engine does not answer in time (for example, a rootless Podman that starts slowly), also when only one other engine answers.
An engine that is absent (no socket, connection refused, no permission) is not an engine that cannot be checked.
That engine can hold your proxy. Choose the engine with `--engine`, or set `engine` in the configuration file.

#### Restart policy
The proxy container has the restart policy `unless-stopped`. A proxy that you stopped with `stop` stays stopped until you start it again.

- Docker starts the container again after a crash, and after a reboot when the Docker engine starts (Docker Desktop: when you start Docker Desktop).
- Podman starts the container again after a crash. After a reboot, Podman starts it only when the `podman-restart.service` unit is enabled.
  For rootless Podman, run `systemctl --user enable podman-restart.service`. To start the proxy at boot, before you log in, also run `loginctl enable-linger "$USER"`.
  For rootful Podman, run `sudo systemctl enable podman-restart.service`.
  Use a recent Podman: in older versions, this unit does not start containers with the policy `unless-stopped`.

### Configuration file
The launcher keeps its settings in `${XDG_CONFIG_HOME:-~/.config}/dev-proxy/config.yaml` (default `~/.config/dev-proxy/config.yaml`).
It writes the file on the first setup. You can edit it. Example:
```yaml
engine: podman
http_port: 8080
https_port: 8443
```

| Key | Meaning |
|---|---|
| `engine` | `podman` or `docker`. `docker` is the endpoint that the `docker` command uses (`DOCKER_HOST`, else the Docker context) |
| `host` | One engine endpoint, a `unix://` socket (for example `unix:///run/podman/podman.sock`). See below |
| `http_port` | Port for http |
| `https_port` | Port for https |

The `host` key pins one endpoint. It wins over `DOCKER_HOST` and the Docker context.
The socket can be in any folder. The launcher gets the kind of engine (Podman or Docker) from the answer of the socket, so `host` works without `engine` too.
`--engine` for another engine than the `engine` of the file ignores `host`.
When the socket does not answer, the launcher never uses another engine by itself: it stops with an error that names the file and the socket (in a terminal, it asks).
The launcher writes `host` only for rootful Podman, when a rootless Podman endpoint also exists. You can set it by hand.

Rules:

- A command-line option wins over the file (`-s`, `-i`, `--engine`).
- The ports of the file apply only to the default container and network (`dev-proxy` and `proxy_network`).
  A run with `-c` or `-n` for another container or network does not use the ports of the file, and never writes the file.
- An existing container always starts again with its own ports. When they differ from the options or from the file, the launcher prints a note.
  To apply new ports, run `./start-proxy.sh update` (with `-s` and `-i`, or after you edit the file).
- `update` applies the file.
- When a proxy container exists already and there is no file (for example, you made it with an older script), the launcher reads the ports of the container and writes the file.


### SSL certificate
The proxy uses a self-signed certificate. To add it to your browser and get rid of the warning you need to import the root certificate.
You can follow the steps below to import the certificate.

#### Chrome
1. Open Chrome and go to `chrome://settings/certificates`
2. Click on `Authorities` tab
3. Click on `Import`
4. Select Root certificate from config folder
    - Linux and macOS: `~/.config/dev-proxy/certs/RootCa.crt` (the folder is `${XDG_CONFIG_HOME:-~/.config}/dev-proxy/certs` when `XDG_CONFIG_HOME` is set)
5. Click on `Trust this certificate for identifying websites`
6. Click on `OK`

#### Firefox
1. Open Firefox and go to `about:preferences#privacy`
2. Scroll down and click on `View Certificates`
3. Click on `Authorities`
4. Click on `Import`
5. Select Root certificate from config folder
    - Linux and macOS: `~/.config/dev-proxy/certs/RootCa.crt` (the folder is `${XDG_CONFIG_HOME:-~/.config}/dev-proxy/certs` when `XDG_CONFIG_HOME` is set)
6. Click on `OK`

The proxy serves only the root certificate for download, at `/certs/RootCa.crt` (the vhost page has a link).
Every other path under `/certs/` returns 404.

### Root CA expired
Root certificates that dev-proxy made before version 1.3.0 are valid for 1024 days. A new root is valid for 10 years.
The proxy never replaces a root by itself. When the root expires within 30 days, or has expired, the proxy container log
and the `start-proxy.sh` output show a warning. To renew a root that dev-proxy made:

1. Stop the proxy: `./start-proxy.sh stop`
2. Delete the `RootCa.*` files in the certs folder (`${XDG_CONFIG_HOME:-~/.config}/dev-proxy/certs`, default `~/.config/dev-proxy/certs`, on Linux and macOS).
   On Linux with rootful Docker, root owns these files (and sometimes the folder). Delete them with `sudo`, for example `sudo rm ~/.config/dev-proxy/certs/RootCa.*`.
3. Start the proxy: `./start-proxy.sh`
4. Import the new `RootCa.crt` into your browsers and systems (see above). Remove the old root.

If you use another root (for example a company CA), the warning says that it is managed outside dev-proxy. Renew it there.

### Testing pre-releases
Pre-release images (`X.Y.Z-dev.N` and the `dev` tag) are on GitHub Container Registry only, not on Docker Hub.
To test the latest pre-release, set `DEV_PROXY_IMAGE`:
```sh
DEV_PROXY_IMAGE=ghcr.io/dontfreakout/dev-proxy:dev ./start-proxy.sh
```
The script pulls this image on the first start. To switch an existing proxy, run `./start-proxy.sh uninstall` first.

Since version 1.4.0, a pre-release also has a GitHub pre-release with a launcher binary. To test the launcher, download the script of that version from the assets of the GitHub pre-release:
```sh
curl -fLO https://github.com/dontfreakout/dev-proxy/releases/download/vX.Y.Z-dev.N/start-proxy.sh
chmod +x start-proxy.sh
```
The launcher never goes back to an older version. When `master` has an older script, `update` and `self-update` print `Script is up to date (version <v>).` and keep your version.
To leave the pre-release, download `start-proxy.sh` from `master` again (see [Recovery](#recovery)).


## Roadmap
 - add option to install as docker service

See the [open issues]() for a list of proposed features (and known issues).

## Change log
See [CHANGELOG.md](CHANGELOG.md) for more information on what has changed recently.

## Contributing
Contributions are what make the open source community such an amazing place to learn, inspire, and create. Any contributions you make are **greatly appreciated**.

Read [CONTRIBUTING.md](CONTRIBUTING.md) for the branch model, how to run the tests, and how to make a pre-release or a release.
The compatibility rules are in [docs/compatibility.md](docs/compatibility.md).

### Manual building
You can build the image locally with the Makefile (`ENGINE=podman` selects Podman):
```sh
make build
```

## License
Distributed under the MIT License. See `LICENSE` for more information.

## Acknowledgments
* [nginx-proxy](https://github.com/nginx-proxy/nginx-proxy)
