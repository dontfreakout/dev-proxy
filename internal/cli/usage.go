package cli

import "strings"

const usageText = `{B}Usage:{N} {SCRIPT} [options] [command]
Starts a dev-proxy container

{B}Commands:{N}
  list                     List currently available vhost urls
  stop                     Stop the container
  status                   Show whether the container runs (exit 0 running, 3 not running)
  update                   Update the proxy container
  self-update              Update this launcher
  cert-install             Install the proxy root CA in the system trust store
  uninstall                Remove the proxy container and network

{B}Options:{N}
  -s, --secure <port>      Secure port (defaults to 443)
  -i, --insecure <port>    Insecure port (defaults to 80)
  -n, --network <name>     Network name (defaults to proxy_network)
  -c, --container <name>   Container name (defaults to dev-proxy)
  --engine <podman|docker> Container engine (defaults to the first one found)
  --dry-run                Show what cert-install would do (cert-install only)
  -h, --help               Show this help
  -v, --version            Show version

{B}docker-compose.yml configuration:{N}
add network to docker-compose.yml:
-----------------------------------------
{I}
networks:
  proxy:
    name: proxy_network
{N}
add network to services:
-----------------------------------------
{I}
services:
  my-service:
    networks:
      proxy:
{N}
add environment variables to services:
-----------------------------------------
{I}
services:
  my-service:
    environment:
      VIRTUAL_HOST: example.localhost
      VIRTUAL_PORT: 80 # port of the service
      VIRTUAL_PROTO: http # (valid options are {B}https{N} or {B}http{N}) if using https, you probably want to use VIRTUAL_PORT: 443

-----------------------------------------
{B}Multiple hosts on one container:{N}
Just separate the VIRTUAL_HOST values with a comma.
Ex: {I}VIRTUAL_HOST: example.localhost,example2.localhost{N}

`

// Usage returns the help text. script is the program name. With styled set,
// headings are bold and examples are italic; otherwise there are no escape codes.
func Usage(script string, styled bool) string {
	b, n, i := "", "", ""
	if styled {
		b, n, i = "\033[1m", "\033[0m", "\033[3m"
	}
	return strings.NewReplacer("{B}", b, "{N}", n, "{I}", i, "{SCRIPT}", script).Replace(usageText)
}
