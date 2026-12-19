package winsys

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// withoutFolder returns the text of an error without the name of the
// temporary folder. That name can hold the name of the user, which must not
// reach a log.
func withoutFolder(err error, folder string) string {
	if err == nil {
		return "no error"
	}
	const hidden = "<temporary folder>"
	// An error can hold the path in quotes, and every backslash is doubled
	// there.
	quoted := strconv.Quote(folder)
	text := strings.ReplaceAll(err.Error(), quoted[1:len(quoted)-1], hidden)
	return strings.ReplaceAll(text, folder, hidden)
}

// The folder is invented.
func TestWithoutFolderHidesThePath(t *testing.T) {
	const folder = `K:\scratch\a test`
	errs := []error{
		fmt.Errorf("read disk space of %q: %w", folder+`\models`, fs.ErrNotExist),
		fmt.Errorf("mkdir %s: %w", folder+`\models`, fs.ErrExist),
	}
	for _, err := range errs {
		if got := withoutFolder(err, folder); strings.Contains(got, "scratch") {
			t.Errorf("withoutFolder left the folder in the text: %s", got)
		}
	}
}

func TestDiskFreeSpace(t *testing.T) {
	needHardware(t)

	folder := t.TempDir()
	space, err := DiskFreeSpace(folder)
	if err != nil {
		t.Fatalf("DiskFreeSpace: %s", withoutFolder(err, folder))
	}
	if space.TotalBytes == 0 {
		t.Error("TotalBytes = 0")
	}
	if space.FreeBytes > space.TotalBytes {
		t.Errorf("FreeBytes = %d, more than TotalBytes = %d", space.FreeBytes, space.TotalBytes)
	}
	t.Logf("volume of the temporary folder: %s free of %s", gibibytes(space.FreeBytes), gibibytes(space.TotalBytes))
}

func TestDiskFreeSpaceOfAFolderThatDoesNotExist(t *testing.T) {
	needHardware(t)

	folder := t.TempDir()
	_, err := DiskFreeSpace(filepath.Join(folder, "no-such-folder"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %s, want an error that is fs.ErrNotExist", withoutFolder(err, folder))
	}
}

func TestDiskFreeSpaceOfAFile(t *testing.T) {
	needHardware(t)

	folder := t.TempDir()
	file := filepath.Join(folder, "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write the file: %s", withoutFolder(err, folder))
	}
	if _, err := DiskFreeSpace(file); err == nil {
		t.Error("DiskFreeSpace of a file reported no error, want an error: the path must be a folder")
	}
}

// The test makes folders inside its temporary folder until the path is
// longer than the classic limit of Windows. Then it reads the space of the
// volume through that path.
func TestDiskFreeSpaceOfALongPath(t *testing.T) {
	needHardware(t)

	folder := t.TempDir()
	long := folder
	for utf16Length(long) < 300 {
		long = filepath.Join(long, "a-folder-with-a-long-name-for-the-test")
	}
	if err := os.MkdirAll(long, 0o700); err != nil {
		t.Fatalf("make the folders: %s", withoutFolder(err, folder))
	}

	want, err := DiskFreeSpace(folder)
	if err != nil {
		t.Fatalf("DiskFreeSpace of the temporary folder: %s", withoutFolder(err, folder))
	}
	got, err := DiskFreeSpace(long)
	if err != nil {
		t.Fatalf("DiskFreeSpace of a path of %d characters: %s", utf16Length(long), withoutFolder(err, folder))
	}
	if got.TotalBytes != want.TotalBytes {
		t.Errorf("TotalBytes through the long path = %d, and through the temporary folder = %d", got.TotalBytes, want.TotalBytes)
	}
	t.Logf("a path of %d characters: %s free of %s", utf16Length(long), gibibytes(got.FreeBytes), gibibytes(got.TotalBytes))

	// For the record: the answer of Windows to the same path in the classic
	// form. It depends on the long path support of the process.
	name, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatalf("convert the path: %s", withoutFolder(err, folder))
	}
	var free, total uint64
	classicErr := windows.GetDiskFreeSpaceEx(name, &free, &total, nil)
	t.Logf("the same path in the classic form: %s", withoutFolder(classicErr, folder))

	_, err = DiskFreeSpace(filepath.Join(long, "no-such-folder"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a folder that does not exist below the long path: error = %s, want an error that is fs.ErrNotExist",
			withoutFolder(err, folder))
	}
}
