// Command spork is the Spork CLI and daemon.
package main

import (
	"os"

	"spork/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
