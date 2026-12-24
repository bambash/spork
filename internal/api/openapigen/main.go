// Command openapigen writes internal/api/openapi.json, the OpenAPI description
// of the control API. go generate in internal/api runs it. It reads the
// records and the routes of the api package, the wire types by reflection, and
// their comments from the source. It uses the standard library only.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	types := flag.String("types", "", "the folder of the wire types, read for their comments")
	out := flag.String("out", "", "the file to write")
	flag.Parse()
	if *types == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "openapigen: -types and -out are both needed")
		os.Exit(2)
	}
	data, err := build(*types)
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapigen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "openapigen:", err)
		os.Exit(1)
	}
}
