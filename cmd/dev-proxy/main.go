// Command dev-proxy starts and manages the dev-proxy container.
package main

import (
	"fmt"
	"os"

	"github.com/dontfreakout/dev-proxy/internal/buildinfo"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 1 && (args[0] == "-v" || args[0] == "--version") {
		fmt.Println("dev-proxy version " + buildinfo.Version)
		return 0
	}
	fmt.Fprintln(os.Stderr, "dev-proxy: this command is not implemented yet; use -v or --version")
	return 1
}
