// Command openapigen writes internal/api/openapi.json, the OpenAPI description
// of the control API, and web/src/api/routes.gen.ts, the routes of the same API
// for the workbench. go generate in internal/api runs it. It reads the records
// and the routes of the api package, the wire types by reflection, and their
// comments from the source. It uses the standard library only.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/bambash/spork/internal/api"
)

func main() {
	types := flag.String("types", "", "the folder of the wire types, read for their comments")
	out := flag.String("out", "", "the file of the description to write")
	routes := flag.String("routes", "", "the TypeScript file of the routes to write")
	flag.Parse()
	if *types == "" || *out == "" || *routes == "" {
		fmt.Fprintln(os.Stderr, "openapigen: -types, -out and -routes are all needed")
		os.Exit(2)
	}
	data, err := build(*types)
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapigen:", err)
		os.Exit(1)
	}
	ts, err := buildRoutes(api.Operations())
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapigen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "openapigen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*routes, ts, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "openapigen:", err)
		os.Exit(1)
	}
}
