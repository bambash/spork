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
	// Anchors are names that every release of the engine knows. When one is
	// not found, the files do not hold the table in a form that Spork reads.
	Anchors []string
}

// ArchitectureTabler is an adapter whose copies hold a readable table. An
// adapter without it gives no answer, which is unknown and never missing.
type ArchitectureTabler interface {
	ArchitectureTable(inst Installation) ArchitectureTable
}

// ArchitectureReader reads the tables, and keeps what it found in memory.
type ArchitectureReader struct {
	// mu is held for the whole of a call, so two callers never read a large
	// program at once.
	mu     sync.Mutex
	copies map[string]*architectureCopy
	// open opens a file to read. A test replaces it to count the reads.
	open func(path string) (io.ReadCloser, error)
}

// architectureCopy is what the reader holds for one copy.
type architectureCopy struct {
	stamps []fileStamp
	// found has every name that a scan has read. The value is true when the
	// name was found.
	found      map[string]bool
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

// Missing returns the names that the copy does not hold. known is false when
// the reader cannot tell, and then the list is empty. It runs no program.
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
		if !ValidArchitecture(a) {
			return nil, false
		}
	}
	stamps, ok := statArchitectureFiles(table.Files)
	if !ok || ctx.Err() != nil {
		return nil, false
	}

	key := string(e.ID()) + "\x00" + inst.Executable
	r.mu.Lock()
	defer r.mu.Unlock()

	c, kept := r.copies[key]
	if !kept || !sameStamps(c.stamps, stamps) {
		c, kept = &architectureCopy{stamps: stamps, found: make(map[string]bool)}, false
	}
	if c.unreadable {
		return nil, false
	}

	// order holds the names that no scan has read yet: the anchors first, then
	// the wanted names. A full entry starts again, so it never grows past the
	// limit.
	base := c.found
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
	need(table.Anchors)
	need(wanted)
	if len(base)+len(order) > maxArchitectureNames {
		base = make(map[string]bool)
		seen, order = make(map[string]bool), nil
		for _, n := range append(append([]string(nil), table.Anchors...), wanted...) {
			if !seen[n] {
				seen[n] = true
				order = append(order, n)
			}
		}
	}

	if len(order) > 0 {
		want := make(map[string]bool, len(order))
		for _, n := range order {
			want[n] = false
		}
		if err := r.scanFiles(ctx, stamps, want); err != nil {
			return nil, false
		}
		again, ok := statArchitectureFiles(table.Files)
		if !ok || !sameStamps(stamps, again) {
			return nil, false
		}
		// The files did not change during the read, so the answer is stored now.
		// Nothing is stored before this point.
		updated := &architectureCopy{stamps: stamps, found: make(map[string]bool, len(base)+len(want))}
		for name, found := range base {
			updated.found[name] = found
		}
		for name, found := range want {
			updated.found[name] = found
		}
		for _, a := range table.Anchors {
			if !updated.found[a] {
				updated.unreadable = true
			}
		}
		if !kept && len(r.copies) >= maxArchitectureCopies {
			r.copies = make(map[string]*architectureCopy)
		}
		r.copies[key] = updated
		c = updated
		if c.unreadable {
			return nil, false
		}
	}

	for _, n := range wanted {
		if !c.found[n] {
			missing = append(missing, n)
		}
	}
	return missing, true
}

// scanFiles reads every file of the copy into want. It returns an error when
// a file cannot be read to its end, when ctx ends, or when a file cannot be
// opened.
func (r *ArchitectureReader) scanFiles(ctx context.Context, stamps []fileStamp, want map[string]bool) error {
	open := r.open
	if open == nil {
		open = openArchitectureFile
	}
	for _, s := range stamps {
		f, err := open(s.path)
		if err != nil {
			return err
		}
		err = scanNames(ctx, f, want)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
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
// true. It reads blocks of architectureBlock bytes into one buffer, and it
// checks ctx at each block.
//
// A name counts when a NUL byte ends a run of name bytes that is 2 bytes or
// longer and that ends in the name. A longer run that ends in the name counts,
// because a linker can store a short text as the end of a longer one. That
// can only cause silence. A name that is followed by another byte than NUL
// does not count.
func scanNames(ctx context.Context, r io.Reader, want map[string]bool) error {
	buf := make([]byte, architectureBlock)
	var tail [MaxArchitectureBytes]byte
	n := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		k, err := r.Read(buf)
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
			return nil
		}
		if err != nil {
			return err
		}
	}
}
