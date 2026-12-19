package winsys

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetCompressedFileSizeW = kernel32.NewProc("GetCompressedFileSizeW")

// invalidFileSize is INVALID_FILE_SIZE, the low part that
// GetCompressedFileSizeW returns when it fails. It is also a valid low part
// of a large size, so only the error code tells the two apart.
const invalidFileSize = 0xFFFFFFFF

// FileSizeOnDisk returns the bytes that a file takes on its volume. For a
// file that NTFS compresses, and for a sparse file, that is the size of the
// stored data, which is less than the length of the file. For another file
// it is the length; the call does not round up to whole clusters.
//
// path names a file. For a link, Windows measures the file that the link
// points to, so a caller that walks a folder passes no link. The error does
// not hold the path, because a path can hold the name of the user.
func FileSizeOnDisk(path string) (uint64, error) {
	if err := findProcs(procGetCompressedFileSizeW); err != nil {
		return 0, fmt.Errorf("read the size on disk of a file: %w", err)
	}
	name, err := windows.UTF16PtrFromString(longFilePath(path))
	if err != nil {
		return 0, fmt.Errorf("read the size on disk of a file: %w", err)
	}
	var high uint32
	low, _, callErr := procGetCompressedFileSizeW.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == invalidFileSize {
		if err := lastError(callErr); !errors.Is(err, errNoErrorCode) {
			return 0, fmt.Errorf("read the size on disk of a file: GetCompressedFileSizeW: %w", err)
		}
	}
	return uint64(high)<<32 | uint64(uint32(low)), nil
}

// longFilePath writes a full drive path of longPathFrom characters or more
// in the long form, which has no limit of 260 characters. A file in the
// Hugging Face cache can have such a path. Other paths, a UNC path among
// them, stay as they are.
func longFilePath(path string) string {
	if len(path) < longPathFrom || isDevicePath(path) || strings.HasPrefix(path, `\\`) || !filepath.IsAbs(path) {
		return path
	}
	return `\\?\` + filepath.Clean(path)
}
