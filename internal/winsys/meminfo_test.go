package winsys

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The numbers of the fixtures in this file are invented.

// meminfoFixture is a /proc/meminfo text in the form of the kernel. Its sizes
// are in kB.
const meminfoFixture = `MemTotal:       32768000 kB
MemFree:         1024000 kB
MemAvailable:   24576000 kB
Buffers:          204800 kB
SwapTotal:       8388608 kB
SwapFree:        8388608 kB
CommitLimit:    24772608 kB
Committed_AS:   30000000 kB
HugePages_Total:       0
`

// meminfoWanted holds the six fields that parseMeminfo reads, in the order of
// the fixture.
var meminfoWanted = []string{"MemTotal", "MemAvailable", "SwapTotal", "SwapFree", "CommitLimit", "Committed_AS"}

// withoutLine returns text with the line of the field name left out.
func withoutLine(text, name string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, name+":") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

// withLine returns text with the line of the field name replaced by line.
func withLine(text, name, line string) string {
	var out []string
	for _, existing := range strings.Split(text, "\n") {
		if strings.HasPrefix(existing, name+":") {
			out = append(out, line)
		} else {
			out = append(out, existing)
		}
	}
	return strings.Join(out, "\n")
}

func TestParseMeminfo(t *testing.T) {
	want := MemoryStatus{
		PhysicalTotalBytes:     33554432000,
		PhysicalAvailableBytes: 25165824000,
		CommitChargeBytes:      30720000000,
		CommitLimitBytes:       25367150592,
		Linux: &LinuxMemory{
			SwapTotalBytes: 8589934592,
			SwapFreeBytes:  8589934592,
			CommitEnforced: true,
		},
	}
	tests := []struct {
		name string
		text string
	}{
		{"the kernel form", meminfoFixture},
		{"CRLF line ends", strings.ReplaceAll(meminfoFixture, "\n", "\r\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMeminfo(tt.text)
			if err != nil {
				t.Fatalf("parseMeminfo: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("parseMeminfo = %+v, want %+v", got, want)
			}
		})
	}
}

func TestParseMeminfoWithoutSwap(t *testing.T) {
	text := withLine(withLine(meminfoFixture, "SwapTotal", "SwapTotal: 0 kB"), "SwapFree", "SwapFree: 0 kB")
	got, err := parseMeminfo(text)
	if err != nil {
		t.Fatalf("parseMeminfo: %v", err)
	}
	if got.Linux.SwapTotalBytes != 0 || got.Linux.SwapFreeBytes != 0 {
		t.Errorf("swap = %d and %d, want 0 and 0", got.Linux.SwapTotalBytes, got.Linux.SwapFreeBytes)
	}
}

func TestParseMeminfoErrors(t *testing.T) {
	// A value that is wrong is named by its field. The error never holds the
	// value itself.
	badValues := []struct {
		name  string
		value string
		token string
	}{
		{"no number", "MemAvailable:   kB", ""},
		{"letters", "MemAvailable:   12x9 kB", "12x9"},
		{"minus sign", "MemAvailable:   -5 kB", "-5"},
		{"no unit", "MemAvailable:   24576000", "24576000"},
		{"MB unit", "MemAvailable:   24576000 MB", "24576000"},
		{"a number that does not fit", "MemAvailable:   18014398509481984 kB", "18014398509481984"},
	}
	t.Run("empty text", func(t *testing.T) {
		if _, err := parseMeminfo(""); err == nil || !strings.Contains(err.Error(), "MemTotal") {
			t.Errorf("parseMeminfo(\"\") error = %v, want an error that names MemTotal", err)
		}
	})
	for _, name := range meminfoWanted {
		t.Run("missing "+name, func(t *testing.T) {
			_, err := parseMeminfo(withoutLine(meminfoFixture, name))
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("error = %v, want an error that names %s", err, name)
			}
		})
	}
	for _, bad := range badValues {
		t.Run(bad.name, func(t *testing.T) {
			_, err := parseMeminfo(withLine(meminfoFixture, "MemAvailable", bad.value))
			if err == nil {
				t.Fatal("parseMeminfo accepted a wrong value")
			}
			if !strings.Contains(err.Error(), "MemAvailable") {
				t.Errorf("error = %v, want an error that names MemAvailable", err)
			}
			if bad.token != "" && strings.Contains(err.Error(), bad.token) {
				t.Errorf("error = %v, holds the value %q", err, bad.token)
			}
		})
	}
	t.Run("field twice", func(t *testing.T) {
		text := meminfoFixture + "MemAvailable:   24576000 kB\n"
		_, err := parseMeminfo(text)
		if err == nil || !strings.Contains(err.Error(), "MemAvailable") {
			t.Errorf("error = %v, want an error that names MemAvailable", err)
		}
	})
	t.Run("total of zero", func(t *testing.T) {
		_, err := parseMeminfo(withLine(meminfoFixture, "MemTotal", "MemTotal: 0 kB"))
		if err == nil || !strings.Contains(err.Error(), "MemTotal") {
			t.Errorf("error = %v, want an error that names MemTotal", err)
		}
	})
	t.Run("available above total", func(t *testing.T) {
		_, err := parseMeminfo(withLine(meminfoFixture, "MemAvailable", "MemAvailable: 40000000 kB"))
		if err == nil || !strings.Contains(err.Error(), "MemAvailable") {
			t.Errorf("error = %v, want an error that names MemAvailable", err)
		}
	})
}

func TestParseMeminfoSkipsOtherLines(t *testing.T) {
	want, err := parseMeminfo(meminfoFixture)
	if err != nil {
		t.Fatalf("parseMeminfo of the fixture: %v", err)
	}
	text := meminfoFixture + "Example: broken line of a field that Spork does not read\n" +
		"a line without a colon\n" +
		"MemFree: not a number\n"
	got, err := parseMeminfo(text)
	if err != nil {
		t.Fatalf("parseMeminfo with other lines: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseMeminfo = %+v, want %+v", got, want)
	}
}

func TestCommitEnforced(t *testing.T) {
	tests := []struct {
		text string
		want bool
	}{
		{"0\n", false},
		{"1\n", false},
		{"2\n", true},
		{"", true},
		{"x", true},
		{"3", true},
	}
	for _, tt := range tests {
		if got := commitEnforced(tt.text); got != tt.want {
			t.Errorf("commitEnforced(%q) = %t, want %t", tt.text, got, tt.want)
		}
	}
}

// writeProc writes a proc file system with the memory counters and, when mode
// is not empty, the overcommit mode.
func writeProc(t *testing.T, root, meminfo, mode string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "sys", "vm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, meminfoFile), []byte(meminfo), 0o644); err != nil {
		t.Fatal(err)
	}
	if mode != "" {
		if err := os.WriteFile(filepath.Join(root, overcommitFile), []byte(mode), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestMemoryFromProcCommitStrict checks that only the mode 2 sets CommitStrict,
// and that a mode that cannot be read does not.
func TestMemoryFromProcCommitStrict(t *testing.T) {
	tests := []struct {
		name string
		mode string
		want bool
	}{
		{"mode 2", "2\n", true},
		{"mode 0", "0\n", false},
		{"mode 1", "1\n", false},
		{"mode 7", "7\n", false},
		{"no mode file", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeProc(t, root, meminfoFixture, tt.mode)
			got, err := memoryFromProc(root, t.TempDir(), "self")
			if err != nil {
				t.Fatalf("memoryFromProc: %v", err)
			}
			if got.Linux == nil || got.Linux.CommitStrict != tt.want {
				t.Errorf("CommitStrict = %v, want %v", got.Linux != nil && got.Linux.CommitStrict, tt.want)
			}
		})
	}
}

func TestMemoryFromProc(t *testing.T) {
	t.Run("the mode says not enforced", func(t *testing.T) {
		root := t.TempDir()
		writeProc(t, root, meminfoFixture, "1\n")
		got, err := memoryFromProc(root, t.TempDir(), "self")
		if err != nil {
			t.Fatalf("memoryFromProc: %v", err)
		}
		if got.PhysicalTotalBytes != 33554432000 || got.Linux == nil || got.Linux.CommitEnforced {
			t.Errorf("memoryFromProc = %+v, want the fixture with the commit not enforced", got)
		}
	})
	t.Run("the mode says enforced", func(t *testing.T) {
		root := t.TempDir()
		writeProc(t, root, meminfoFixture, "2\n")
		got, err := memoryFromProc(root, t.TempDir(), "self")
		if err != nil {
			t.Fatalf("memoryFromProc: %v", err)
		}
		if got.Linux == nil || !got.Linux.CommitEnforced {
			t.Errorf("memoryFromProc = %+v, want the commit enforced", got)
		}
	})
	t.Run("no mode file counts as enforced", func(t *testing.T) {
		root := t.TempDir()
		writeProc(t, root, meminfoFixture, "")
		got, err := memoryFromProc(root, t.TempDir(), "self")
		if err != nil {
			t.Fatalf("memoryFromProc: %v", err)
		}
		if got.Linux == nil || !got.Linux.CommitEnforced {
			t.Errorf("memoryFromProc = %+v, want the commit enforced", got)
		}
	})
	t.Run("no meminfo", func(t *testing.T) {
		root := t.TempDir()
		_, err := memoryFromProc(root, t.TempDir(), "self")
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("error = %v, want fs.ErrNotExist", err)
		}
	})
	t.Run("meminfo that does not parse", func(t *testing.T) {
		root := t.TempDir()
		writeProc(t, root, "MemTotal: 0 kB\n", "")
		if _, err := memoryFromProc(root, t.TempDir(), "self"); err == nil {
			t.Error("memoryFromProc accepted a meminfo that does not parse")
		}
	})
}
