//go:build !windows

package store

// heldByAnotherProgram reports whether a rename failed because another
// program has one of the files open. Only Windows fails a rename for that.
func heldByAnotherProgram(err error) bool {
	return false
}
