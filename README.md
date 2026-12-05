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
      </ul>
    </li>
    <li>
      <a href="#usage">Usage</a>
      <ul>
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

(Note: If you are using a different port for the proxy, you need to change the URL accordingly, e.g. `https://localhost:8443`)

### Command line options
**Usage:** `./start-proxy.sh [options] [command]`

#### Commands:
| Command     | Description                            |
|-------------|----------------------------------------|
| `list`      | List currently available vhost urls    |
| `stop`      | Stop the proxy                         |
| `update`    | Update the script and the proxy container |
| `uninstall` | Remove the proxy container and network |

`update` keeps the ports of the current proxy, unless you give `-s` or `-i`.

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
| `-h`, `--help`      | Show help                   |                                          |
| `-v`, `--version`   | Show version                |                                          |

#### Environment variables:
| Variable          | Description                                                        | Default value                    |
|-------------------|--------------------------------------------------------------------|----------------------------------|
| `DEV_PROXY_IMAGE` | Image that the script starts (see [Testing pre-releases](#testing-pre-releases)) | `dontfreakout/dev-proxy:latest` |

The script pulls the image only on the first start and on `update`. It does not update the image by itself.
At start and after `list`, the script checks for a newer stable script and image, and prints a note when one exists.
The image check is skipped when `DEV_PROXY_IMAGE` is set.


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

The `update` command always downloads the stable script from `master`. A tester who runs `update` goes back to the stable script.
A pre-release script tells you when the matching stable release exists.


## Roadmap
 - add option to install as docker service
 - possibility to install certificate system-wide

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
