package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// retryGap is the least time between two tries to read a file that was not
// read. A request that asks again within it gets the old error and no read.
const retryGap = time.Second

// unreadableStamp is the form of the time in the name of a file that was
// moved aside. It is UTC, and it has no characters that a file name cannot
// hold.
const unreadableStamp = "20060102T150405Z"

// errNoRead is the cause of a file before its first read.
var errNoRead = errors.New("the file has not been read yet")

// errTooLarge is the cause of a file that is larger than its limit.
var errTooLarge = errors.New("the file is larger than its size limit")

// DamagedRule says what a File does with content that was read and does not
// decode.
type DamagedRule int

const (
	// MoveDamagedAside renames the file to <stem>.unreadable-<UTC time><ext>.
	// It is the zero value.
	MoveDamagedAside DamagedRule = iota
	// ReplaceDamaged leaves the file in place. The next Save replaces it.
	ReplaceDamaged
)

// FileOptions are the options of NewFile. The zero value is ready to use.
type FileOptions struct {
	// Damaged says what happens to a damaged file.
	Damaged DamagedRule
	// MaxBytes is the largest size of a file that is read. A larger file is
	// damaged. Zero means no limit.
	MaxBytes int64
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// ReadFile reads the file. Nil means the system. A test gives a function
	// that fails.
	ReadFile func(path string) ([]byte, error)
}

// File is a file whose store keeps the content in memory and writes the whole
// file back. Save refuses until a read has settled the content. A File is
// safe for concurrent use. The store still needs its own lock around a read
// and the merge of its result.
type File struct {
	path string
	opts FileOptions
	ops  fileOps

	mu sync.Mutex
	// unread is nil once the content is settled. It is the error of the last
	// try otherwise.
	unread *NotReadError
	// tried is the time of the last try, which Retry compares with retryGap.
	tried time.Time
}

// NotReadError says that the file exists and was not read. Nothing was
// written. File is the name in the home folder, such as state\prep.json. Err
// holds no path.
type NotReadError struct {
	File string
	Err  error
}

// Error names the file and the cause.
func (e *NotReadError) Error() string {
	return fmt.Sprintf("%s cannot be read: %v", e.File, e.Err)
}

// Unwrap returns the cause.
func (e *NotReadError) Unwrap() error { return e.Err }

// DamagedError says that the file was read and does not decode, or is too
// large, or has another version. MovedTo is the base name of the file that it
// was moved to, or "". File is the name in the home folder. Err holds no path.
//
// Err is the error of the decode function, and it can quote a part of the
// content. A store whose file holds a secret must give a decode function whose
// errors quote nothing, or it must not log or return Err.
type DamagedError struct {
	File    string
	MovedTo string
	Err     error
}

// Error names the file, where it went, and the cause.
func (e *DamagedError) Error() string {
	if e.MovedTo == "" {
		return fmt.Sprintf("%s is damaged: %v", e.File, e.Err)
	}
	return fmt.Sprintf("%s is damaged and was moved aside as %s: %v", e.File, e.MovedTo, e.Err)
}

// Unwrap returns the cause.
func (e *DamagedError) Unwrap() error { return e.Err }

// NewFile returns a File for path. The File is unread: call Read once before
// Save. The file is not read here.
func NewFile(path string, opts FileOptions) *File {
	ops := systemOps()
	if opts.Now != nil {
		ops.now = opts.Now
	}
	if opts.ReadFile != nil {
		ops.readFile = opts.ReadFile
	}
	if opts.ReadFile == nil && opts.MaxBytes > 0 {
		ops.readFile = readUpTo(opts.MaxBytes)
	}
	f := &File{path: path, opts: opts, ops: ops}
	f.unread = &NotReadError{File: f.Name(), Err: errNoRead}
	return f
}

// readUpTo returns a reader that reads at most limit+1 bytes of a file. A file
// that holds more than limit bytes gives more than limit, so load reports it as
// too large, even when it grew after its size check.
func readUpTo(limit int64) func(path string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return io.ReadAll(io.LimitReader(file, limit+1))
	}
}

// Cause returns the cause of a failed file operation without a path, which a
// log or an error must not hold. A file error keeps its operation and its
// cause. Any other error gives its innermost cause. errors.Is still finds the
// cause of the system.
func Cause(err error) error {
	if err == nil {
		return nil
	}
	var path *fs.PathError
	if errors.As(err, &path) {
		return fmt.Errorf("%s: %w", path.Op, path.Err)
	}
	var link *os.LinkError
	if errors.As(err, &link) {
		return fmt.Errorf("%s: %w", link.Op, link.Err)
	}
	inner := err
	for {
		next := errors.Unwrap(inner)
		if next == nil {
			return inner
		}
		inner = next
	}
}

// Path returns the full path of the file. Do not put it in an error or a log.
func (f *File) Path() string { return f.path }

// Name returns the folder and the base name of the file, such as
// state\prep.json. It holds no path above the folder.
func (f *File) Name() string {
	dir := filepath.Base(filepath.Dir(f.path))
	return dir + string(filepath.Separator) + filepath.Base(f.path)
}

// Read reads the file once, and waits about one second for a file that
// another program holds. It returns nil when the content is settled and
// decoded. It returns fs.ErrNotExist itself when the file does not exist, a
// *DamagedError when the content does not decode, and a *NotReadError when it
// cannot read the file. The decode function runs under the lock of the File.
func (f *File) Read(decode func(data []byte) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, err := f.settle(true, decode)
	return err
}

// Retry makes one try to read a file that was not read, and does not wait.
// It returns false and nil when the content is settled already. It returns
// false and the error of the last try when that try is less than retryGap ago.
// A last try in the future counts as no try. Otherwise it returns the result
// of the read: true with nil, fs.ErrNotExist or a *DamagedError when the
// content is settled now, or false with a *NotReadError.
func (f *File) Retry(decode func(data []byte) error) (settled bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unread == nil {
		return false, nil
	}
	if d := f.ops.now().Sub(f.tried); d >= 0 && d < retryGap {
		return false, f.unread
	}
	return f.settle(false, decode)
}

// Unread returns nil when the content is settled. Otherwise it returns the
// *NotReadError of the last try.
func (f *File) Unread() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unread == nil {
		return nil
	}
	return f.unread
}

// ReadNow makes one try to read a file that was not read. It does not wait for
// a file that another program holds, and it does not skip a try that follows
// another one at once. It returns nil and reads nothing when the content is
// settled. Otherwise its result is the result of Read. Use it at a stop.
func (f *File) ReadNow(decode func(data []byte) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unread == nil {
		return nil
	}
	_, err := f.settle(false, decode)
	return err
}

// Save calls write with the path of the file, unless the content is not
// settled. Then it returns the *NotReadError and does not call write. The
// store that calls Save must have read the content first. An error of write
// comes back with the name of the file and without its path.
func (f *File) Save(write func(path string) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unread != nil {
		return f.unread
	}
	if err := write(f.path); err != nil {
		return fmt.Errorf("%s cannot be written: %w", f.Name(), Cause(err))
	}
	return nil
}

// Replace calls write whatever the state of the content, and settles the file
// when write succeeds. Use it only for a request that asks to drop the
// content, such as ending every session. An error of write comes back with the
// name of the file and without its path.
func (f *File) Replace(write func(path string) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := write(f.path); err != nil {
		return fmt.Errorf("%s cannot be written: %w", f.Name(), Cause(err))
	}
	f.unread = nil
	return nil
}

// settle makes one read of the file, and settles the content or keeps the
// error. wait selects the waits of a held file. It must hold f.mu.
func (f *File) settle(wait bool, decode func(data []byte) error) (bool, error) {
	f.tried = f.ops.now()
	data, err := f.load(wait)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f.unread = nil
		return true, fs.ErrNotExist
	case errors.Is(err, errTooLarge):
		return f.damaged(wait, err)
	case err != nil:
		f.unread = &NotReadError{File: f.Name(), Err: strippedCause(err)}
		return false, f.unread
	}
	if err := decode(data); err != nil {
		return f.damaged(wait, err)
	}
	f.unread = nil
	return true, nil
}

// load reads the file. With the system reader, a file that is larger than
// MaxBytes is not read at all. The waits of a held file apply when wait is
// true.
func (f *File) load(wait bool) ([]byte, error) {
	if f.opts.ReadFile == nil && f.opts.MaxBytes > 0 {
		// A failed Stat is ignored: the read gives the error.
		if info, err := os.Stat(f.path); err == nil && info.Size() > f.opts.MaxBytes {
			return nil, errTooLarge
		}
	}
	var data []byte
	var err error
	if wait {
		data, err = readHeld(f.ops, f.path)
	} else {
		data, err = f.ops.readFile(f.path)
	}
	if err != nil {
		return nil, err
	}
	if f.opts.MaxBytes > 0 && int64(len(data)) > f.opts.MaxBytes {
		return nil, errTooLarge
	}
	return data, nil
}

// damaged applies the damaged rule to a file whose content does not decode.
// The cause is kept without its path. It must hold f.mu.
func (f *File) damaged(wait bool, cause error) (bool, error) {
	cause = strippedCause(cause)
	if f.opts.Damaged == ReplaceDamaged {
		f.unread = nil
		return true, &DamagedError{File: f.Name(), Err: cause}
	}
	aside, err := f.asidePath()
	if err != nil {
		f.unread = &NotReadError{File: f.Name(), Err: errors.Join(cause, err)}
		return false, f.unread
	}
	if wait {
		err = retryHeld(f.ops, func() error { return f.ops.rename(f.path, aside) })
	} else {
		err = f.ops.rename(f.path, aside)
	}
	if err != nil {
		f.unread = &NotReadError{File: f.Name(), Err: errors.Join(cause, strippedCause(err))}
		return false, f.unread
	}
	f.unread = nil
	return true, &DamagedError{File: f.Name(), MovedTo: filepath.Base(aside), Err: cause}
}

// asideNames is how many names a damaged file can take in one second: the
// plain name and a counter from 2 to 99. A file that finds all of them taken
// is not moved, so no earlier file aside is written over.
const asideNames = 99

// asidePath returns the name that a damaged file is moved to: the stem, the
// mark of the move and the UTC time, then the extension. When that name is
// taken, the time has a counter. It fails when every name of the second is
// taken.
func (f *File) asidePath() (string, error) {
	dir := filepath.Dir(f.path)
	base := filepath.Base(f.path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	stamp := f.ops.now().UTC().Format(unreadableStamp)
	name := stem + ".unreadable-" + stamp + ext
	for i := 1; i <= asideNames; i++ {
		if i > 1 {
			name = fmt.Sprintf("%s.unreadable-%s-%d%s", stem, stamp, i, ext)
		}
		candidate := filepath.Join(dir, name)
		if _, err := os.Stat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("every name of the file moved aside in %s is taken", stamp)
}

// strippedCause returns the cause of a failed read or rename without the
// path, which can hold the name of the user.
func strippedCause(err error) error {
	var path *fs.PathError
	var link *os.LinkError
	switch {
	case errors.As(err, &path):
		return path.Err
	case errors.As(err, &link):
		return link.Err
	}
	return err
}
