// Command spork is the Spork CLI and daemon.
package main

import (
	"os"

	"github.com/bambash/spork/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
