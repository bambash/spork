package engine

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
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
			if err := scanNames(context.Background(), bytes.NewReader(tt.data), want); err != nil {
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
	if err := scanNames(context.Background(), iotest.OneByteReader(bytes.NewReader(data)), want); err != nil {
		t.Fatalf("scanNames: %v", err)
	}
	if !want["heron"] || want["tern"] {
		t.Errorf("found = %v, want heron true and tern false", want)
	}
}

func TestScanNamesStopsAtACanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := scanNames(ctx, bytes.NewReader([]byte("tern\x00")), map[string]bool{"tern": false})
	if err == nil {
		t.Fatal("scanNames with a canceled context returned no error")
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
	b.WriteString("\x01\x02junk")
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
		{"anchor absent", ArchitectureTable{Files: []string{first}, Anchors: []string{"owl"}}, false, []string{"heron"}, nil, false},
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
