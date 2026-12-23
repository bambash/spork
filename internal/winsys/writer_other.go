//go:build !windows && !linux

package winsys

// HeldForWriting returns ErrUnsupported. The caller then cannot tell whether a
// program writes the file.
func HeldForWriting(path string) (bool, error) {
	return false, ErrUnsupported
}
