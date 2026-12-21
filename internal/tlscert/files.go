package tlscert

import (
	"bytes"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/bambash/spork/internal/config"
)

// Files names the four files of the certificates.
type Files struct {
	CA, CAKey, Cert, Key string
}

// FilesOf returns the files in the run folder of the layout.
func FilesOf(l config.Layout) Files {
	return Files{CA: l.CAFile(), CAKey: l.CAKeyFile(), Cert: l.WorkbenchCertFile(), Key: l.WorkbenchKeyFile()}
}

// readPEMFile reads a file of at most maxPEMFile bytes. A file that is a
// symbolic link or is not a regular file is refused with an error that does not
// wrap errUnusable, so the caller stops and does not replace it. A secret that
// other users can read is unusable on a system with file modes. Windows has no
// file modes there: the run folder is owner only (config.Layout.Ensure).
//
// An error names the file by its base name and never quotes its content.
func readPEMFile(path string, secret bool) ([]byte, error) {
	name := filepath.Base(path)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, readError(name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read %s: it is a symbolic link or not a regular file", name)
	}
	if runtime.GOOS != "windows" && secret && info.Mode().Perm()&0o077 != 0 {
		return nil, unusable(ReasonUnusable, "%s is open to other users (mode %o)", name, info.Mode().Perm())
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, readError(name, err)
	}
	defer f.Close()
	// The file may have been replaced by a link since Lstat.
	opened, err := f.Stat()
	if err != nil {
		return nil, readError(name, err)
	}
	if !os.SameFile(info, opened) {
		return nil, fmt.Errorf("read %s: the file changed while it was read", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPEMFile+1))
	if err != nil {
		return nil, readError(name, err)
	}
	if len(data) > maxPEMFile {
		return nil, unusable(ReasonUnusable, "%s is larger than the files of this package", name)
	}
	return data, nil
}

// readError names the file and keeps the error kind. The path of a *fs.PathError
// is left out, so an error that reaches a log has no folder of the machine.
func readError(name string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return fmt.Errorf("read %s: %w", name, err)
}

// replaceable reports whether a file error means that the file is missing or
// unusable, and not that it is refused.
func replaceable(err error) bool {
	return errors.Is(err, errUnusable) || errors.Is(err, fs.ErrNotExist)
}

// decodeOne returns the bytes of the one PEM block of a file. The block must be
// of the type, and nothing but white space may follow it. A file with a second
// block, a block of another type or text after the block is unusable. Text
// before the block is unusable too.
func decodeOne(data []byte, typ string) ([]byte, error) {
	if !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("-----BEGIN ")) {
		return nil, unusable(ReasonUnusable, "the file is not PEM")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != typ {
		return nil, unusable(ReasonUnusable, "the file does not hold one %s block", typ)
	}
	if len(bytes.TrimSpace(rest)) != 0 {
		return nil, unusable(ReasonUnusable, "the file holds more than one block, or text after the block")
	}
	return block.Bytes, nil
}
