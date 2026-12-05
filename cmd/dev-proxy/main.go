// Command dev-proxy starts and manages the dev-proxy container.
package main

import (
	"context"
	"os"

	"github.com/dontfreakout/dev-proxy/internal/app"
)

func main() {
	os.Exit(app.Run(context.Background(), os.Args[1:], app.OSEnv()))
}
