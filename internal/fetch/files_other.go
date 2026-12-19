//go:build !windows

package fetch

// heldByAnotherProgram reports whether a rename or a delete failed because
// another program has the file open. Only Windows fails them for that.
func heldByAnotherProgram(err error) bool {
	return false
}
