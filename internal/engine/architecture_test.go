package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

// tabler is an engine that has an architecture table. Its other methods come
// from the embedded interface, which the reader never calls.
type tabler struct {
	Engine
	id    ID
	table ArchitectureTable
}

func (t tabler) ID() ID { return t.id }

func (t tabler) ArchitectureTable(Installation) ArchitectureTable { return t.table }

// plain is an engine that has no table.
type plain struct {
	Engine
	id ID
}

func (p plain) ID() ID { return p.id }

func TestValidArchitecture(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"one byte", "a", false},
		{"two bytes", "ab", true},
		{"64 bytes", strings.Repeat("a", 64), true},
		{"65 bytes", strings.Repeat("a", 65), false},
		{"a blank", "tern heron", false},
		{"a control byte", "tern\x01", false},
		{"a quote", `tern"`, false},
		{"a dash", "glm5-next", true},
		{"underscore and digits", "hy_v4_flash", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidArchitecture(tt.in); got != tt.want {
				t.Errorf("ValidArchitecture(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestScanNames(t *testing.T) {
	const block = architectureBlock
	pad := func(n int) []byte { return make([]byte, n) }
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	tests := []struct {
		name string
		data []byte
		want string
		// found is true when the name is expected to be found.
		found bool
	}{
		{"name between NUL bytes", join([]byte("\x01\x02"), []byte("tern"), []byte{0}), "tern", true},
		{"name at the start", join([]byte("tern"), []byte{0}), "tern", true},
		{"name across two blocks", join(pad(block-2), []byte("tern"), []byte{0}), "tern", true},
		{"end of a longer run", join([]byte("x"), []byte("ary"), []byte("tern"), []byte{0}), "tern", true},
		{"start of a longer run", join([]byte("ternary"), []byte{0}), "tern", false},
		{"run longer than 64 bytes ends in the name", join([]byte(strings.Repeat("x", 100)), []byte("tern"), []byte{0}), "tern", true},
		{"run longer than 64 bytes starts with the name", join([]byte("tern"), []byte(strings.Repeat("x", 100)), []byte{0}), "tern", false},
		{"name without a NUL at the end", []byte("tern"), "tern", false},
		{"name before another byte than NUL", join([]byte("tern"), []byte(" "), []byte{0}), "tern", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := map[string]bool{tt.want: false}
			if _, err := scanNames(context.Background(), bytes.NewReader(tt.data), want, nil); err != nil {
				t.Fatalf("scanNames: %v", err)
			}
			if want[tt.want] != tt.found {
				t.Errorf("found %q = %v, want %v", tt.want, want[tt.want], tt.found)
			}
		})
	}
}

func TestScanNamesOneByteAtATime(t *testing.T) {
	// A name that is split over many reads is still found.
	data := []byte("\x00ternary\x00heron\x00")
	want := map[string]bool{"heron": false, "tern": false}
	if _, err := scanNames(context.Background(), iotest.OneByteReader(bytes.NewReader(data)), want, nil); err != nil {
		t.Fatalf("scanNames: %v", err)
	}
	if !want["heron"] || want["tern"] {
		t.Errorf("found = %v, want heron true and tern false", want)
	}
}

func TestScanNamesStopsAtACanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := scanNames(ctx, bytes.NewReader([]byte("tern\x00")), map[string]bool{"tern": false}, nil)
	if err == nil {
		t.Fatal("scanNames with a canceled context returned no error")
	}
}

// TestScanNamesCountsAnAnchorOnlyAsATextOfItsOwn checks the anchor rule of one
// file: an anchor counts only when a byte that is not a name byte, or the start
// of the file, stands before it, and a NUL byte ends it.
func TestScanNamesCountsAnAnchorOnlyAsATextOfItsOwn(t *testing.T) {
	const block = architectureBlock
	pad := func(n int) []byte { return make([]byte, n) }
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	tests := []struct {
		name  string
		data  []byte
		found bool
	}{
		{"between NUL bytes", join([]byte("\x00"), []byte("tern"), []byte{0}), true},
		{"at the start of the file", join([]byte("tern"), []byte{0}), true},
		{"after another byte", []byte("\x01tern\x00"), true},
		{"across two blocks", join(pad(block-2), []byte("tern"), []byte{0}), true},
		// A neighbour byte in the other block counts as a neighbour.
		{"neighbour byte at the end of a block", join(pad(block-7), []byte("arctic-"), []byte("tern"), []byte{0}), false},
		{"neighbour byte at the start of a block", join(pad(block-5), []byte("\x00tern"), []byte("ary"), []byte{0}), false},
		{"UTF-16 text", []byte("t\x00e\x00r\x00n\x00"), false},
		{"end of a longer text", []byte("arctic-tern\x00"), false},
		{"after a name byte", []byte("-tern\x00"), false},
		{"start of a longer text", []byte("ternary\x00"), false},
		{"followed by a blank", []byte("tern \x00"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			whole := map[string]bool{"tern": false}
			if _, err := scanNames(context.Background(), bytes.NewReader(tt.data), map[string]bool{}, whole); err != nil {
				t.Fatalf("scanNames: %v", err)
			}
			if whole["tern"] != tt.found {
				t.Errorf("whole text %q = %v, want %v", "tern", whole["tern"], tt.found)
			}
		})
	}
}

// writeTable writes one file of the test table and returns its path.
func writeTable(t *testing.T, dir, name string, content []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// tableBytes is the content of a table file: the anchors and the names, each
// ended by a NUL byte, as a linker stores them.
func tableBytes(names ...string) []byte {
	var b bytes.Buffer
	b.WriteString("\x01\x02junk\x00")
	for _, n := range names {
		b.WriteString(n)
		b.WriteByte(0)
	}
	return b.Bytes()
}

func TestMissing(t *testing.T) {
	dir := t.TempDir()
	first := writeTable(t, dir, "first.dll", tableBytes("tern", "heron"))
	second := writeTable(t, dir, "second.exe", tableBytes("osprey"))
	absent := filepath.Join(dir, "absent.dll")
	relative := "relative.dll"
	long := writeTable(t, dir, "long.dll", tableBytes(strings.Repeat("a", MaxArchitectureBytes), "heron"))

	tests := []struct {
		name      string
		table     ArchitectureTable
		noTable   bool
		names     []string
		wantMiss  []string
		wantKnown bool
	}{
		{"absent name", ArchitectureTable{Files: []string{first}, Anchors: []string{"tern"}}, false, []string{"owl"}, []string{"owl"}, true},
		{"present name", ArchitectureTable{Files: []string{first}, Anchors: []string{"tern"}}, false, []string{"heron"}, nil, true},
		{"name in the second file", ArchitectureTable{Files: []string{first, second}, Anchors: []string{"tern"}}, false, []string{"osprey", "owl"}, []string{"owl"}, true},
		{"missing file beside a present one", ArchitectureTable{Files: []string{absent, first}, Anchors: []string{"tern"}}, false, []string{"heron"}, nil, true},
		{"no file", ArchitectureTable{Files: []string{absent}, Anchors: []string{"tern"}}, false, []string{"heron"}, nil, false},
		{"relative path", ArchitectureTable{Files: []string{relative}, Anchors: []string{"tern"}}, false, []string{"heron"}, nil, false},
		{"anchor absent, name present", ArchitectureTable{Files: []string{first}, Anchors: []string{"owl"}}, false, []string{"heron"}, nil, true},
		{"anchor absent, name absent", ArchitectureTable{Files: []string{first}, Anchors: []string{"owl"}}, false, []string{"osprey"}, nil, false},
		{"anchor of 64 bytes", ArchitectureTable{Files: []string{long}, Anchors: []string{strings.Repeat("a", MaxArchitectureBytes)}}, false, []string{"heron"}, nil, false},
		{"adapter without a table", ArchitectureTable{}, true, []string{"heron"}, nil, false},
		{"invalid name", ArchitectureTable{Files: []string{first}, Anchors: []string{"tern"}}, false, []string{"a b"}, nil, false},
		{"no name", ArchitectureTable{Files: []string{first}, Anchors: []string{"tern"}}, false, nil, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewArchitectureReader()
			var e Engine = tabler{id: "test", table: tt.table}
			if tt.noTable {
				e = plain{id: "test"}
			}
			miss, known := r.Missing(context.Background(), e, Installation{Executable: filepath.Join(dir, "engine.exe")}, tt.names)
			if known != tt.wantKnown {
				t.Fatalf("known = %v, want %v", known, tt.wantKnown)
			}
			if !equalStrings(miss, tt.wantMiss) {
				t.Errorf("missing = %v, want %v", miss, tt.wantMiss)
			}
		})
	}
}

// TestMissingNeedsOneFileWithEveryAnchor checks that the names of a copy are
// missing only when one file holds every anchor, each as a text of its own.
// The wanted name is owl. The anchors are tern and heron.
func TestMissingNeedsOneFileWithEveryAnchor(t *testing.T) {
	tests := []struct {
		name string
		// files holds the names of each file in order. Each name is a text of
		// its own in its file.
		files     [][]string
		wantKnown bool
		wantMiss  []string
	}{
		{"the anchors are split", [][]string{{"tern"}, {"heron"}}, false, nil},
		{"the anchors are the ends of longer texts", [][]string{{"arctic-tern", "grey-heron"}}, false, nil},
		{"one file holds the table", [][]string{{"tern", "heron"}, {"osprey"}}, true, []string{"owl"}},
		{"the second file holds the table", [][]string{{"tern"}, {"tern", "heron"}}, true, []string{"owl"}},
		{"the name is beside the table", [][]string{{"tern", "heron"}, {"owl"}}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			var files []string
			for i, names := range tt.files {
				files = append(files, writeTable(t, dir, fmt.Sprintf("file%d.dll", i), tableBytes(names...)))
			}
			e := tabler{id: "test", table: ArchitectureTable{Files: files, Anchors: []string{"tern", "heron"}}}
			inst := Installation{Executable: filepath.Join(dir, "engine.exe")}
			miss, known := NewArchitectureReader().Missing(context.Background(), e, inst, []string{"owl"})
			if known != tt.wantKnown {
				t.Fatalf("known = %v, want %v", known, tt.wantKnown)
			}
			if !equalStrings(miss, tt.wantMiss) {
				t.Errorf("missing = %v, want %v", miss, tt.wantMiss)
			}
		})
	}
}

// TestMissingReadsAnUntrustedCopyOnce checks that a copy whose files hold no
// table is read once for the same name, and that its answer is stored.
func TestMissingReadsAnUntrustedCopyOnce(t *testing.T) {
	dir := t.TempDir()
	file := writeTable(t, dir, "table.dll", tableBytes("heron"))
	opens := 0
	r := NewArchitectureReader()
	r.open = func(path string) (io.ReadCloser, error) {
		opens++
		return os.Open(path)
	}
	e := tabler{id: "test", table: ArchitectureTable{Files: []string{file}, Anchors: []string{"owl"}}}
	inst := Installation{Executable: filepath.Join(dir, "engine.exe")}
	for i := 1; i <= 2; i++ {
		if _, known := r.Missing(context.Background(), e, inst, []string{"osprey"}); known {
			t.Fatalf("call %d: a copy without a table gave a known answer for an absent name", i)
		}
	}
	if opens != 1 {
		t.Errorf("opens = %d, want 1", opens)
	}
}

func TestMissingReadsAgainOnlyAfterAChange(t *testing.T) {
	dir := t.TempDir()
	file := writeTable(t, dir, "table.dll", tableBytes("tern", "heron"))
	stamp := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	opens := 0
	r := NewArchitectureReader()
	r.open = func(path string) (io.ReadCloser, error) {
		opens++
		return os.Open(path)
	}
	e := tabler{id: "test", table: ArchitectureTable{Files: []string{file}, Anchors: []string{"tern"}}}
	inst := Installation{Executable: filepath.Join(dir, "engine.exe")}
	ctx := context.Background()

	check := func(step string, names []string, wantOpens int) {
		t.Helper()
		if _, known := r.Missing(ctx, e, inst, names); !known {
			t.Fatalf("%s: not known", step)
		}
		if opens != wantOpens {
			t.Fatalf("%s: opens = %d, want %d", step, opens, wantOpens)
		}
	}
	check("first read", []string{"heron"}, 1)
	check("same files", []string{"heron"}, 1)

	// A change of the size gives a second read.
	if err := os.WriteFile(file, tableBytes("tern", "heron", "osprey"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	check("another size", []string{"heron"}, 2)

	// A change of the time gives a second read.
	later := stamp.Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	check("another time", []string{"heron"}, 3)

	// A new name gives one more read, and the same name after it gives none.
	check("new name", []string{"osprey"}, 4)
	check("new name again", []string{"osprey"}, 4)
}

func TestMissingWithACanceledContext(t *testing.T) {
	dir := t.TempDir()
	file := writeTable(t, dir, "table.dll", tableBytes("tern", "heron"))
	e := tabler{id: "test", table: ArchitectureTable{Files: []string{file}, Anchors: []string{"tern"}}}
	inst := Installation{Executable: filepath.Join(dir, "engine.exe")}
	r := NewArchitectureReader()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, known := r.Missing(ctx, e, inst, []string{"owl"}); known {
		t.Fatal("a canceled context gave a known answer")
	}
	miss, known := r.Missing(context.Background(), e, inst, []string{"owl"})
	if !known || !equalStrings(miss, []string{"owl"}) {
		t.Fatalf("the next call = %v, %v; want owl missing and known", miss, known)
	}
}

// scriptedReader serves cut bytes of data, then err, or an early end when err
// is nil. first runs before the first read.
type scriptedReader struct {
	data  []byte
	cut   int
	err   error
	first func()
	off   int
}

func (s *scriptedReader) Read(p []byte) (int, error) {
	if s.first != nil {
		s.first()
		s.first = nil
	}
	if s.off >= s.cut {
		if s.err != nil {
			return 0, s.err
		}
		return 0, io.EOF
	}
	n := copy(p, s.data[s.off:s.cut])
	s.off += n
	return n, nil
}

func (s *scriptedReader) Close() error { return nil }

// TestMissingIsUnknownWhenAScanFails checks each failure during a scan: the
// answer is unknown, nothing is stored, and the next call reads the file again.
func TestMissingIsUnknownWhenAScanFails(t *testing.T) {
	tableData := tableBytes("tern", "heron")
	tests := []struct {
		name string
		// open gives the reader of the failing scan. cancel ends the context
		// of the call.
		open func(t *testing.T, file string, cancel context.CancelFunc) (io.ReadCloser, error)
	}{
		{"read fails halfway", func(_ *testing.T, _ string, _ context.CancelFunc) (io.ReadCloser, error) {
			return &scriptedReader{data: tableData, cut: len(tableData) / 2, err: errors.New("the disk read failed")}, nil
		}},
		{"file ends early without an error", func(_ *testing.T, _ string, _ context.CancelFunc) (io.ReadCloser, error) {
			return &scriptedReader{data: tableData, cut: len(tableData) / 2}, nil
		}},
		{"context ends during the scan", func(_ *testing.T, _ string, cancel context.CancelFunc) (io.ReadCloser, error) {
			return &scriptedReader{data: tableData, cut: len(tableData), first: cancel}, nil
		}},
		{"file changes during the read", func(t *testing.T, file string, _ context.CancelFunc) (io.ReadCloser, error) {
			return &scriptedReader{data: tableData, cut: len(tableData), first: func() {
				// Another size and another time: the stamp after the scan differs.
				if err := os.WriteFile(file, tableBytes("tern", "heron", "osprey"), 0o600); err != nil {
					t.Error(err)
				}
				later := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
				if err := os.Chtimes(file, later, later); err != nil {
					t.Error(err)
				}
			}}, nil
		}},
		{"open fails", func(_ *testing.T, _ string, _ context.CancelFunc) (io.ReadCloser, error) {
			return nil, errors.New("access denied")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			file := writeTable(t, dir, "table.dll", tableData)
			e := tabler{id: "test", table: ArchitectureTable{Files: []string{file}, Anchors: []string{"tern"}}}
			inst := Installation{Executable: filepath.Join(dir, "engine.exe")}
			r := NewArchitectureReader()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.open = func(string) (io.ReadCloser, error) { return tt.open(t, file, cancel) }
			if _, known := r.Missing(ctx, e, inst, []string{"heron"}); known {
				t.Fatal("a failed scan gave a known answer")
			}

			// Nothing was stored, so a healthy call reads the file again.
			opens := 0
			r.open = func(path string) (io.ReadCloser, error) {
				opens++
				return os.Open(path)
			}
			miss, known := r.Missing(context.Background(), e, inst, []string{"heron"})
			if !known || len(miss) != 0 {
				t.Fatalf("the next call = %v, %v; want nothing missing and known", miss, known)
			}
			if opens != 1 {
				t.Errorf("the next call opened the file %d times, want 1", opens)
			}
		})
	}
}

// TestCopiesHaveTheirOwnScan checks that a scan of one copy blocks no answer of
// another copy, that a second caller for the same copy waits and then uses the
// stored answer, and that a waiter whose context ends gets an unknown answer.
func TestCopiesHaveTheirOwnScan(t *testing.T) {
	dir := t.TempDir()
	fileA := writeTable(t, dir, "a.dll", tableBytes("tern", "heron"))
	fileB := writeTable(t, dir, "b.dll", tableBytes("tern", "heron"))
	a := tabler{id: "a", table: ArchitectureTable{Files: []string{fileA}, Anchors: []string{"tern"}}}
	b := tabler{id: "b", table: ArchitectureTable{Files: []string{fileB}, Anchors: []string{"tern"}}}
	instA := Installation{Executable: filepath.Join(dir, "a.exe")}
	instB := Installation{Executable: filepath.Join(dir, "b.exe")}

	release := make(chan struct{})
	entered := make(chan struct{})
	var enteredOnce sync.Once
	var scansA atomic.Int32
	r := NewArchitectureReader()
	r.open = func(path string) (io.ReadCloser, error) {
		if path == fileA {
			scansA.Add(1)
			enteredOnce.Do(func() { close(entered) })
			<-release
		}
		return os.Open(path)
	}

	type answer struct {
		missing []string
		known   bool
	}
	first := make(chan answer, 1)
	go func() {
		m, k := r.Missing(context.Background(), a, instA, []string{"heron"})
		first <- answer{m, k}
	}()
	<-entered // copy A is inside its scan and holds its own lock

	// Copy B answers while copy A is held.
	other := make(chan answer, 1)
	go func() {
		m, k := r.Missing(context.Background(), b, instB, []string{"heron"})
		other <- answer{m, k}
	}()
	select {
	case got := <-other:
		if !got.known {
			t.Errorf("copy B gave an unknown answer")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("copy B waited for the scan of copy A")
	}

	// A second caller for copy A waits for the first one.
	second := make(chan answer, 1)
	go func() {
		m, k := r.Missing(context.Background(), a, instA, []string{"heron"})
		second <- answer{m, k}
	}()
	// A waiter whose context ends while copy A is held gets an unknown answer.
	timed, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, known := r.Missing(timed, a, instA, []string{"heron"}); known {
		t.Error("a waiter whose context ended got a known answer")
	}

	close(release)
	if got := <-first; !got.known || len(got.missing) != 0 {
		t.Errorf("the first caller = %+v", got)
	}
	if got := <-second; !got.known || len(got.missing) != 0 {
		t.Errorf("the second caller = %+v, want the stored answer", got)
	}
	if n := scansA.Load(); n != 1 {
		t.Errorf("copy A was scanned %d times, want 1", n)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
