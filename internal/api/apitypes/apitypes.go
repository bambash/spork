// Package apitypes holds the wire types of the admin API: the JSON that the
// daemon and its clients exchange. It holds nothing else, and it imports
// nothing from Spork.
//
// The TypeScript types of the workbench are generated from this package into
// web/src/api/types.gen.ts. After a change here, run
//
//	go generate ./internal/api/...
//
// and commit the result. CI fails when the generated file is stale.
//
// Rules for a wire type:
//   - JSON names are snake_case.
//   - A time is a time.Time, which is an RFC 3339 string on the wire.
//   - A size is a number of bytes in an integer.
//   - A list or an object is never null on the wire. The code that fills the
//     type gives an empty one a value.
//   - A name that the browser already has, such as Error or Event, is not
//     used for a type: the generated type would hide the one of the browser.
package apitypes

// tygo reads tygo.yaml in its working directory, so it runs at the root of
// the repository. The exact version keeps the generated file the same on
// every machine, and keeps tygo out of go.mod.
//
//go:generate go run -C ../../.. github.com/gzuidhof/tygo@v0.2.21 generate
