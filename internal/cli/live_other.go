//go:build !windows

package cli

import (
	"errors"
	"os"
)

// controlCodesOn checks that the terminal can take control codes. A terminal
// that has no TERM, or the dumb one, cannot.
func controlCodesOn(f *os.File) (restore func() error, err error) {
	if term := os.Getenv("TERM"); term == "" || term == "dumb" {
		return nil, errors.New("TERM is empty or dumb")
	}
	return func() error { return nil }, nil
}
