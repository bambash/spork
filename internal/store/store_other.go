//go:build !windows

package store

// heldByAnotherProgram reports whether a rename or a read failed because
// another program has one of the files open. Only Windows fails them for that.
func heldByAnotherProgram(err error) bool {
	return false
}
