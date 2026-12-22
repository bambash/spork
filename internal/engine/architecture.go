package engine

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// MaxArchitectureBytes is the longest architecture name that Spork compares.
const MaxArchitectureBytes = 64

const (
	// maxArchitectureCopies bounds how many engine copies the reader keeps.
	maxArchitectureCopies = 8
	// maxArchitectureNames bounds how many names the reader keeps for each copy.
	maxArchitectureNames = 4096
	// architectureBlock is the size of the one buffer that a scan reads into.
	architectureBlock = 1 << 20
)

// errShortRead is the error of a file that ends before its stated size. The
// file changed during the read, or the read stopped early.
var errShortRead = errors.New("a program file ended before its size")

// ValidArchitecture reports whether name is 2 to MaxArchitectureBytes bytes
// of ASCII letters, digits, '.', '_' and '-'.
func ValidArchitecture(name string) bool {
	if len(name) < 2 || len(name) > MaxArchitectureBytes {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isArchitectureByte(name[i]) {
			return false
		}
	}
	return true
}

func isArchitectureByte(b byte) bool {
	switch {
	case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z', '0' <= b && b <= '9':
		return true
	case b == '.', b == '_', b == '-':
		return true
	}
	return false
}

// ArchitectureTable says where a copy keeps the names that it knows.
type ArchitectureTable struct {
	// Files are absolute paths. A file that does not exist is left out.
	Files []string
	// Anchors are names that every release of the engine knows, each shorter
	// than MaxArchitectureBytes. One file must hold all of them, each as a text
	// of its own. Without such a file, the copy does not hold the table in a
	// form that Spork reads.
	Anchors []string
}

// ArchitectureTabler is an adapter whose copies hold a readable table. An
// adapter without it gives no answer, which is unknown and never missing.
type ArchitectureTabler interface {
	ArchitectureTable(inst Installation) ArchitectureTable
}

// ArchitectureReader reads the tables, and keeps what it found in memory.
type ArchitectureReader struct {
	// mu guards copies. It is held for a map lookup only, never for a scan.
	mu     sync.Mutex
	copies map[string]*architectureCopy
	// open opens a file to read. A test replaces it to count the reads.
	open func(path string) (io.ReadCloser, error)
}

// architectureCopy is what the reader holds for one copy. Its fields are
// read and written only while its busy slot is held.
type architectureCopy struct {
	// busy is a lock of one slot. A caller holds it for the whole check and
	// scan of this copy. A channel lets a waiter give up when its context ends.
	busy   chan struct{}
	stamps []fileStamp
	// found has every name that a scan has read. The value is true when the
	// name was found.
	found map[string]bool
	// unreadable is true when no file holds every anchor. A name that is
	// absent then gives an unknown answer, and a name that is present is known.
	unreadable bool
}

// fileStamp is the path, size and time of one file of a table.
type fileStamp struct {
	path string
	size int64
	mod  time.Time
}

// NewArchitectureReader returns a reader with an empty cache.
func NewArchitectureReader() *ArchitectureReader {
	return &ArchitectureReader{copies: make(map[string]*architectureCopy), open: openArchitectureFile}
}

func openArchitectureFile(path string) (io.ReadCloser, error) { return os.Open(path) }

// entry returns the cache entry of a copy, and makes it when there is none.
// At the limit of copies the cache starts again.
func (r *ArchitectureReader) entry(key string) *architectureCopy {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.copies[key]; ok {
		return c
	}
	if len(r.copies) >= maxArchitectureCopies {
		r.copies = make(map[string]*architectureCopy)
	}
	c := &architectureCopy{busy: make(chan struct{}, 1)}
	r.copies[key] = c
	return c
}

// Missing returns the names that the copy does not hold. known is false when
// the reader cannot tell, and then the list is empty. It runs no program.
//
// A name that any file holds is never missing, even when the files do not hold
// the table. A name that is absent is missing only when one file holds every
// anchor. Every other absent name gives an unknown answer.
//
// Each copy has its own lock for its check and its scan, so a scan of one
// copy blocks no answer of another. A second caller for the same copy waits
// for the first and reads its answer. A caller whose context ends while it
// waits gets an unknown answer.
func (r *ArchitectureReader) Missing(ctx context.Context, e Engine, inst Installation, names []string) (missing []string, known bool) {
	wanted := validArchitectureNames(names)
	if len(wanted) == 0 || len(wanted) > maxArchitectureNames {
		return nil, false
	}
	tabler, ok := e.(ArchitectureTabler)
	if !ok {
		return nil, false
	}
	table := tabler.ArchitectureTable(inst)
	if len(table.Files) == 0 || len(table.Anchors) == 0 {
		return nil, false
	}
	for _, a := range table.Anchors {
		// A longer anchor cannot be told from the end of a longer text, because
		// the scan keeps only the last MaxArchitectureBytes bytes of a text.
		if !ValidArchitecture(a) || len(a) >= MaxArchitectureBytes {
			return nil, false
		}
	}
	stamps, ok := statArchitectureFiles(table.Files)
	if !ok || ctx.Err() != nil {
		return nil, false
	}

	c := r.entry(string(e.ID()) + "\x00" + inst.Executable)
	select {
	case c.busy <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	defer func() { <-c.busy }()

	// base is what the cache holds for these files. Nothing else is read
	// from the cache, and nothing is stored before the scan is complete.
	base := c.found
	if !sameStamps(c.stamps, stamps) {
		base = make(map[string]bool)
	}
	var order []string
	seen := make(map[string]bool)
	need := func(names []string) {
		for _, n := range names {
			if _, done := base[n]; !done && !seen[n] {
				seen[n] = true
				order = append(order, n)
			}
		}
	}
	need(wanted)
	if len(base)+len(order) > maxArchitectureNames {
		base = make(map[string]bool)
		seen, order = make(map[string]bool), nil
		need(wanted)
	}

	if len(order) > 0 {
		want := make(map[string]bool, len(order))
		for _, n := range order {
			want[n] = false
		}
		trusted, err := r.scanFiles(ctx, stamps, table.Anchors, want)
		if err != nil {
			return nil, false
		}
		again, ok := statArchitectureFiles(table.Files)
		if !ok || !sameStamps(stamps, again) {
			return nil, false
		}
		// The files did not change during the read, so the answer is stored now.
		found := make(map[string]bool, len(base)+len(want))
		for name, v := range base {
			found[name] = v
		}
		for name, v := range want {
			found[name] = v
		}
		c.stamps, c.found, c.unreadable = stamps, found, !trusted
	}

	for _, n := range wanted {
		if c.found[n] {
			continue
		}
		// An absent name is missing only in a copy whose table Spork reads.
		if c.unreadable {
			return nil, false
		}
		missing = append(missing, n)
	}
	return missing, true
}

// scanFiles reads every file of the copy into want. It reports whether one
// file holds every anchor, each as a text of its own. It returns false and an
// error when a file cannot be opened, when it cannot be read to its end, when
// it does not have the size of its stamp, and when ctx ends.
func (r *ArchitectureReader) scanFiles(ctx context.Context, stamps []fileStamp, anchors []string, want map[string]bool) (bool, error) {
	open := r.open
	if open == nil {
		open = openArchitectureFile
	}
	trusted := false
	for _, s := range stamps {
		whole := make(map[string]bool, len(anchors))
		for _, a := range anchors {
			whole[a] = false
		}
		f, err := open(s.path)
		if err != nil {
			return false, err
		}
		n, err := scanNames(ctx, f, want, whole)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil && n != s.size {
			err = errShortRead
		}
		if err != nil {
			return false, err
		}
		if allSet(whole) {
			trusted = true
		}
	}
	return trusted, nil
}

// allSet reports whether every value of m is true.
func allSet(m map[string]bool) bool {
	for _, v := range m {
		if !v {
			return false
		}
	}
	return true
}

// validArchitectureNames returns the valid names of a list, once each and in
// order. An invalid name is dropped, because it is never missing.
func validArchitectureNames(names []string) []string {
	seen := make(map[string]bool, len(names))
	var out []string
	for _, n := range names {
		if !ValidArchitecture(n) || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

// statArchitectureFiles returns the stamp of each file that exists. A file
// that does not exist is left out. It reports false for a path that is not
// absolute, for an error other than a missing file, for a path that is not a
// regular file, and when no file is left.
func statArchitectureFiles(paths []string) ([]fileStamp, bool) {
	var out []fileStamp
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return nil, false
		}
		fi, err := os.Stat(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !fi.Mode().IsRegular() {
			return nil, false
		}
		out = append(out, fileStamp{path: p, size: fi.Size(), mod: fi.ModTime()})
	}
	return out, len(out) > 0
}

func sameStamps(a, b []fileStamp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].path != b[i].path || a[i].size != b[i].size || !a[i].mod.Equal(b[i].mod) {
			return false
		}
	}
	return true
}

// scanNames reads r to its end and sets each wanted name that it holds to
// true. It returns the number of bytes that it read. It reads blocks of
// architectureBlock bytes into one buffer, and it checks ctx at each block.
//
// A name counts when a NUL byte ends a run of name bytes that is 2 bytes or
// longer and that ends in the name. A longer run that ends in the name counts,
// because a linker can store a short text as the end of a longer one. That
// can only cause silence. A name that is followed by another byte than NUL
// does not count.
//
// whole holds the anchors. An anchor counts only when it is a text of its own,
// because the end of a longer text is no sign of a table. whole may be nil.
func scanNames(ctx context.Context, r io.Reader, want, whole map[string]bool) (int64, error) {
	buf := make([]byte, architectureBlock)
	var tail [MaxArchitectureBytes]byte
	var total int64
	n := 0
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		k, err := r.Read(buf)
		total += int64(k)
		for _, b := range buf[:k] {
			switch {
			case isArchitectureByte(b):
				if n == len(tail) {
					copy(tail[:], tail[1:])
					n--
				}
				tail[n] = b
				n++
			case b == 0 && n >= 2:
				run := tail[:n]
				if _, ok := whole[string(run)]; ok {
					whole[string(run)] = true
				}
				for name, found := range want {
					if !found && len(name) <= n && string(run[n-len(name):]) == name {
						want[name] = true
					}
				}
				n = 0
			default:
				n = 0
			}
		}
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}
