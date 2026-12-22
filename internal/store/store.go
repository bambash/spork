// Package store holds the file helpers that Spork's packages share: a write
// that replaces a file in one step, and JSON files on top of it.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// heldWait is how long a step on a file is tried again while another program
// holds the file. The last wait can pass it by a little.
const heldWait = time.Second

// tempMark and tempSuffix frame the random number in the name of a temporary
// file of WriteFileAtomic: <base>.spork-<number>.tmp. The mark keeps
// RemoveStaleTemp away from a file of another program that has a similar
// name. The suffix keeps a pattern for real files, such as *.json, away from
// a temporary file.
const (
	tempMark   = ".spork-"
	tempSuffix = ".tmp"
)

// tempPattern is the os.CreateTemp pattern for the temporary file of a
// target with the given base name. os.CreateTemp puts a decimal number in
// place of the star. createUnique makes the same name form.
func tempPattern(base string) string {
	return base + tempMark + "*" + tempSuffix
}

// isTempName reports whether name has exactly the form that tempPattern
// gives: a base name, the mark, a decimal number and the suffix.
func isTempName(name string) bool {
	rest, ok := strings.CutSuffix(name, tempSuffix)
	if !ok {
		return false
	}
	mark := strings.LastIndex(rest, tempMark)
	if mark <= 0 {
		return false
	}
	number := rest[mark+len(tempMark):]
	// os.CreateTemp writes a 32-bit number, which has at most ten digits.
	if number == "" || len(number) > 10 {
		return false
	}
	for i := range len(number) {
		if number[i] < '0' || number[i] > '9' {
			return false
		}
	}
	return true
}

// ownerOnlyMode reports whether a mode gives no right to the group and to
// others. A write with such a mode makes a file that only its owner can open.
func ownerOnlyMode(perm os.FileMode) bool {
	return perm&0o077 == 0
}

// maxTempTries is how many random names createUnique tries before it gives
// up. A name that exists is rare: the number has 32 bits.
const maxTempTries = 10000

// createUnique creates a new file in dir whose name has the form that
// tempPattern gives, with a random number in place of the star. It tries
// another number when create says that the name exists, as os.CreateTemp
// does. create must fail for a name that exists and must not open it.
func createUnique(dir, base string, next func() uint32, create func(path string) (*os.File, error)) (*os.File, error) {
	for range maxTempTries {
		name := base + tempMark + strconv.FormatUint(uint64(next()), 10) + tempSuffix
		f, err := create(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, err
	}
	return nil, &fs.PathError{Op: "createtemp", Path: filepath.Join(dir, base+tempMark+"*"+tempSuffix), Err: fs.ErrExist}
}

// fileOps holds the steps that depend on the system or on time. Tests
// replace them to fail a step, to count the waits or to set the clock.
type fileOps struct {
	// createTemp creates the temporary file of a write, in dir, with a name
	// of the form that tempPattern gives. With ownerOnly true, no account but
	// the owner can open the file at any time after it exists.
	createTemp func(dir, base string, ownerOnly bool) (*os.File, error)
	write      func(f *os.File, data []byte) error
	sync       func(f *os.File) error
	rename     func(oldpath, newpath string) error
	readFile   func(path string) ([]byte, error)
	held       func(err error) bool
	sleep      func(d time.Duration)
	// pause waits for d, or until ctx ends. It returns the error of ctx when
	// ctx ended first.
	pause  func(ctx context.Context, d time.Duration) error
	now    func() time.Time
	remove func(path string) error
}

func systemOps() fileOps {
	return fileOps{
		createTemp: createTempFile,
		write: func(f *os.File, data []byte) error {
			_, err := f.Write(data)
			return err
		},
		sync:     func(f *os.File) error { return f.Sync() },
		rename:   os.Rename,
		readFile: os.ReadFile,
		held:     heldByAnotherProgram,
		sleep:    time.Sleep,
		pause:    pauseFor,
		now:      time.Now,
		remove:   os.Remove,
	}
}

// WriteFileAtomic writes data to path so that a reader finds the old content
// or the new content, never a part of either. It writes a temporary file in
// the folder of path, syncs it, and renames it over path. The folder must
// exist. A failure leaves path as it was and removes the temporary file.
// Only a process that dies between the two steps leaves the temporary file
// behind, and RemoveStaleTemp removes it later.
//
// When another program holds the file, the rename is tried again for about
// one second. On Windows a virus scanner or an indexer often holds a new file
// for a moment, and so does any program that reads path at that time.
//
// The file gets the mode perm exactly; the umask does not apply. Windows has
// no file modes. There, a perm with no bit for the group and for others, such
// as 0o600, makes the file owner only: the temporary file is created with an
// access list that admits the current user, the system account and the
// administrators group, and no other account, so the content is never in a
// file that others can open. The rename keeps that list, also when it
// replaces a file that had another one. A perm that admits others gives the
// file the access rules of its folder. A volume that keeps no access lists
// admits every account in both cases. When path is a symbolic link, the link
// is replaced and not its target.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(systemOps(), path, data, perm)
}

func writeFileAtomic(ops fileOps, path string, data []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	f, err := ops.createTemp(dir, filepath.Base(path), ownerOnlyMode(perm))
	if err != nil {
		return fmt.Errorf("create a temporary file for %s: %w", path, err)
	}
	tmp := f.Name()
	open := true
	defer func() {
		if err == nil {
			return
		}
		if open {
			f.Close()
		}
		_ = os.Remove(tmp)
	}()

	if err = ops.write(f, data); err != nil {
		return fmt.Errorf("write the new content of %s: %w", path, err)
	}
	// On Windows Chmod can only set the read-only attribute, and a read-only
	// file cannot be replaced by the next write.
	if runtime.GOOS != "windows" {
		if err = f.Chmod(perm); err != nil {
			return fmt.Errorf("set the mode of the new content of %s: %w", path, err)
		}
	}
	if err = ops.sync(f); err != nil {
		return fmt.Errorf("sync the new content of %s: %w", path, err)
	}
	open = false
	if err = f.Close(); err != nil {
		return fmt.Errorf("close the new content of %s: %w", path, err)
	}
	if err = renameOver(ops, tmp, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	// Sync the folder so that the rename survives a power cut. Windows cannot
	// flush a folder.
	if runtime.GOOS != "windows" {
		syncDir(dir)
	}
	return nil
}

// renameOver renames oldpath over newpath, with the waits of retryHeld.
func renameOver(ops fileOps, oldpath, newpath string) error {
	return retryHeld(ops, func() error { return ops.rename(oldpath, newpath) })
}

// pauseFor waits for d on a timer, or until ctx ends. A context that has
// ended returns its error without a wait.
func pauseFor(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// retryHeld runs step. While the error says that another program holds the
// file, it waits and tries again, with a longer wait each time, until the
// waits add up to heldWait. It returns the last error.
func retryHeld(ops fileOps, step func() error) error {
	return retryHeldWith(ops, step, func(d time.Duration) error {
		ops.sleep(d)
		return nil
	})
}

// retryHeldContext is retryHeld with waits that end when ctx ends. The step
// runs at least once.
func retryHeldContext(ctx context.Context, ops fileOps, step func() error) error {
	return retryHeldWith(ops, step, func(d time.Duration) error {
		return ops.pause(ctx, d)
	})
}

// retryHeldWith is the loop of retryHeld. wait runs between two tries. When
// wait fails, the error is the last error of step joined with the error of
// wait, so that both satisfy errors.Is.
func retryHeldWith(ops fileOps, step func() error, wait func(d time.Duration) error) error {
	const firstWait, longestWait = 10 * time.Millisecond, 160 * time.Millisecond
	delay := firstWait
	var waited time.Duration
	for {
		err := step()
		if err == nil || !ops.held(err) || waited >= heldWait {
			return err
		}
		if waitErr := wait(delay); waitErr != nil {
			return fmt.Errorf("%w: %w", err, waitErr)
		}
		waited += delay
		if delay < longestWait {
			delay *= 2
		}
	}
}

// syncDir flushes a folder to the disk. A file system that cannot do it
// reports an error, and the rename has happened anyway, so the error is
// dropped.
func syncDir(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	d.Close()
}

// RemoveStaleTemp removes the temporary files that WriteFileAtomic left in
// dir when a write was cut off, for example by a crash or a power cut. It
// returns the number of files that it removed.
//
// It removes a file only when all of this holds: the name has the exact form
// of a WriteFileAtomic temporary file, the entry is a regular file and not a
// folder or a link, the file is directly in dir, and its last change is more
// than olderThan ago. The age keeps the file of a write that runs now. Give
// an age that no write can reach, such as an hour.
//
// A file that cannot be removed is passed over without an error: another
// program holds it, or it is gone already. The error is not nil only when
// dir cannot be listed. For a folder that does not exist it satisfies
// errors.Is(err, fs.ErrNotExist).
func RemoveStaleTemp(dir string, olderThan time.Duration) (removed int, err error) {
	return removeStaleTemp(systemOps(), dir, olderThan)
}

func removeStaleTemp(ops fileOps, dir string, olderThan time.Duration) (removed int, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("list the temporary files: %w", err)
	}
	now := ops.now()
	for _, entry := range entries {
		if !isTempName(entry.Name()) {
			continue
		}
		// Info describes the entry itself and does not follow a link.
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) <= olderThan {
			continue
		}
		if ops.remove(filepath.Join(dir, entry.Name())) == nil {
			removed++
		}
	}
	return removed, nil
}

// ReadFile reads the file at path. When another program holds the file, it
// tries again for about one second. On Windows, a virus scanner or the rename
// of a write can hold a file for a moment. A file that does not exist is
// reported at once, with an error that satisfies
// errors.Is(err, fs.ErrNotExist).
func ReadFile(path string) ([]byte, error) { return readHeld(systemOps(), path) }

// ReadFileContext is ReadFile with waits that end when ctx ends. The read runs
// at least once. When ctx ends during a wait, the error satisfies both
// errors.Is(err, ctx.Err()) and the error of the last read, so a caller can
// tell a missing file from a held one.
func ReadFileContext(ctx context.Context, path string) ([]byte, error) {
	return readHeldContext(ctx, systemOps(), path)
}

func readHeld(ops fileOps, path string) ([]byte, error) {
	var data []byte
	err := retryHeld(ops, func() (err error) {
		data, err = ops.readFile(path)
		return err
	})
	return data, err
}

func readHeldContext(ctx context.Context, ops fileOps, path string) ([]byte, error) {
	var data []byte
	err := retryHeldContext(ctx, ops, func() (err error) {
		data, err = ops.readFile(path)
		return err
	})
	return data, err
}

// DecodeError is the error of ReadJSON for a file that was read and whose
// content does not decode. Every other error of ReadJSON means that the file
// was not read, so its content is not known.
type DecodeError struct {
	// Path is the path of the file.
	Path string
	// Err is the error of the decoder.
	Err error
}

// Error names the file and gives the error of the decoder.
func (e *DecodeError) Error() string {
	return fmt.Sprintf("read JSON file %s: %v", e.Path, e.Err)
}

// Unwrap returns the error of the decoder.
func (e *DecodeError) Unwrap() error { return e.Err }

// ReadJSON reads the JSON file at path into v, with the waits of ReadFile.
// When the file does not exist, the error satisfies
// errors.Is(err, fs.ErrNotExist). When the content does not decode, the error
// is a *DecodeError. A caller must not treat any other error as an empty file.
func ReadJSON(path string, v any) error { return readJSON(systemOps(), path, v) }

func readJSON(ops fileOps, path string, v any) error {
	data, err := readHeld(ops, path)
	if err != nil {
		return fmt.Errorf("read JSON file: %w", err)
	}
	return decodeJSON(path, data, v)
}

// ReadJSONOnce is ReadJSON with one try: it does not wait for a file that
// another program holds. The error of a held file satisfies the same test as
// the error of ReadJSON. Use it where a caller holds a lock or answers a
// request, and a wait would hold the lock.
func ReadJSONOnce(path string, v any) error { return readJSONOnce(systemOps(), path, v) }

func readJSONOnce(ops fileOps, path string, v any) error {
	data, err := ops.readFile(path)
	if err != nil {
		return fmt.Errorf("read JSON file: %w", err)
	}
	return decodeJSON(path, data, v)
}

// decodeJSON decodes data, the content of the file at path, into v.
func decodeJSON(path string, data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return &DecodeError{Path: path, Err: err}
	}
	return nil
}

// WriteJSON writes v to path as indented JSON with a final newline, through
// WriteFileAtomic. The mode perm has the meaning that it has there: a perm
// such as 0o600 makes the file owner only on Windows.
func WriteJSON(path string, v any, perm os.FileMode) error {
	data, err := encodeJSON(path, v)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data, perm)
}

// WriteSecretFile writes data to path as a file that holds a secret. Only
// the owner of the file can open it, from the moment it exists: on Windows
// the file is created with an owner-only access list, and on other systems
// it is created with mode 0o600 by an exclusive create. The temporary file
// of the write is private in the same way, and the rename keeps the list.
// A reader sees the old content or the new, as with WriteFileAtomic.
//
// The access list of the folder does not matter here. The folder must
// exist. Errors never hold data.
func WriteSecretFile(path string, data []byte) error {
	return writeSecret(systemOps(), path, data)
}

// WriteSecretJSON writes v to path as indented JSON, as WriteJSON does, and
// the file is private as WriteSecretFile makes it.
func WriteSecretJSON(path string, v any) error {
	data, err := encodeJSON(path, v)
	if err != nil {
		return err
	}
	return writeSecret(systemOps(), path, data)
}

// secretMode is the mode of a file that holds a secret. Its bits give no
// right to the group and to others, so the write makes an owner-only file.
const secretMode os.FileMode = 0o600

func writeSecret(ops fileOps, path string, data []byte) error {
	return writeFileAtomic(ops, path, data, secretMode)
}

// encodeJSON returns v as indented JSON with a final newline.
func encodeJSON(path string, v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	// Paths and model names hold characters such as & that the default
	// encoder would write as escapes.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode JSON for %s: %w", path, err)
	}
	return buf.Bytes(), nil
}
