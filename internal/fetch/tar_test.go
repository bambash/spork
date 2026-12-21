package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// tarEntry is one entry of an archive that a test builds.
type tarEntry struct {
	name     string
	data     []byte
	mode     int64
	kind     byte
	linkname string
}

// writeTar writes a gzip-compressed tar archive into dir.
func writeTar(t *testing.T, dir string, entries ...tarEntry) string {
	t.Helper()
	path := filepath.Join(dir, "archive.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	writer := tar.NewWriter(compressed)
	for _, entry := range entries {
		kind := entry.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
			if kind == tar.TypeDir {
				mode = 0o755
			}
		}
		header := &tar.Header{
			Name: entry.name, Mode: mode, Typeflag: kind, Linkname: entry.linkname,
		}
		if kind == tar.TypeReg {
			header.Size = int64(len(entry.data))
		}
		if err := writer.WriteHeader(header); err != nil {
			t.Fatalf("add the entry %q: %v", entry.name, err)
		}
		if kind == tar.TypeReg {
			if _, err := writer.Write(entry.data); err != nil {
				t.Fatalf("write the entry %q: %v", entry.name, err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeTruncatedTar writes a valid gzip stream whose tar entry ends before
// the size in its header. The tar writer is deliberately left unclosed.
func writeTruncatedTar(t *testing.T, dir string) string {
	t.Helper()
	var raw bytes.Buffer
	writer := tar.NewWriter(&raw)
	if err := writer.WriteHeader(&tar.Header{Name: "file", Mode: 0o644, Size: 10, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "archive.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	if _, err := compressed.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func extractTar(ctx context.Context, path, dest string, limits Limits) error {
	return New(Options{FreeSpace: plentyOfSpace}).ExtractTarGz(ctx, path, dest, limits)
}

func TestExtractTarGz(t *testing.T) {
	l := newLayout(t)
	const top = "basalt-v1.2.0-linux-x64/"
	archive := writeTar(t, l.dir,
		tarEntry{name: top, kind: tar.TypeDir},
		tarEntry{name: top + "bin/", kind: tar.TypeDir},
		tarEntry{name: top + "bin/basalt", data: []byte("invented launcher"), mode: 0o755},
		tarEntry{name: top + "pyproject.toml", data: []byte("[project]\n")},
		tarEntry{name: top + "uv.lock", data: []byte("version = 1\n")},
	)
	if err := extractTar(context.Background(), archive, l.dest, Limits{}); err != nil {
		t.Fatalf("ExtractTarGz: %v", err)
	}
	want := map[string]string{
		"basalt-v1.2.0-linux-x64/":               "",
		"basalt-v1.2.0-linux-x64/bin/":           "",
		"basalt-v1.2.0-linux-x64/bin/basalt":     "invented launcher",
		"basalt-v1.2.0-linux-x64/pyproject.toml": "[project]\n",
		"basalt-v1.2.0-linux-x64/uv.lock":        "version = 1\n",
	}
	got := tree(t, l.dest)
	for path, content := range want {
		if have, ok := got[path]; !ok || have != content {
			t.Errorf("%s: found = %q, %t; want %q", path, have, ok, content)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s was written and is not in the archive", path)
		}
	}
	mustHoldOnly(t, l.dir, "archive.tar.gz", "engine")
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(l.dest, filepath.FromSlash(top+"bin/basalt")))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Errorf("the launcher lost its executable bits: %v", info.Mode())
		}
	}
}

func mustRefuseTar(t *testing.T, limits Limits, wantReason Reason, wantEntry string, entries ...tarEntry) {
	t.Helper()
	l := newLayout(t)
	archive := writeTar(t, l.dir, entries...)
	err := extractTar(context.Background(), archive, l.dest, limits)
	var refused *ArchiveError
	if !errors.As(err, &refused) {
		t.Fatalf("ExtractTarGz returned %v, want an *ArchiveError", err)
	}
	if refused.Reason != wantReason || refused.Entry != wantEntry {
		t.Errorf("refused for %q at %q, want %q at %q", refused.Reason, refused.Entry, wantReason, wantEntry)
	}
	mustHoldOnly(t, l.dir, "archive.tar.gz")
	mustHoldOnly(t, l.outer, "engines")
}

func TestExtractTarGzRefusesUnsafeEntries(t *testing.T) {
	tests := []struct {
		name   string
		entry  tarEntry
		reason Reason
	}{
		{name: "parent path", entry: tarEntry{name: "../evil", data: []byte("x")}, reason: ReasonParentPath},
		{name: "absolute path", entry: tarEntry{name: "/evil", data: []byte("x")}, reason: ReasonAbsolutePath},
		{name: "backslash", entry: tarEntry{name: `..\evil`, data: []byte("x")}, reason: ReasonBackslash},
		{name: "symbolic link", entry: tarEntry{name: "lib", kind: tar.TypeSymlink, linkname: "../.."}, reason: ReasonNotFileOrFolder},
		{name: "hard link", entry: tarEntry{name: "lib", kind: tar.TypeLink, linkname: "target"}, reason: ReasonNotFileOrFolder},
		{name: "fifo", entry: tarEntry{name: "fifo", kind: tar.TypeFifo}, reason: ReasonNotFileOrFolder},
		{name: "character device", entry: tarEntry{name: "char", kind: tar.TypeChar}, reason: ReasonNotFileOrFolder},
		{name: "block device", entry: tarEntry{name: "block", kind: tar.TypeBlock}, reason: ReasonNotFileOrFolder},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustRefuseTar(t, Limits{}, tt.reason, tt.entry.name,
				tarEntry{name: "first", data: []byte("written before the refusal")}, tt.entry)
		})
	}
}

func TestExtractTarGzRefusesCollisions(t *testing.T) {
	t.Run("a file and its child", func(t *testing.T) {
		mustRefuseTar(t, Limits{}, ReasonCollision, "a/b",
			tarEntry{name: "a", data: []byte("file")},
			tarEntry{name: "a/b", data: []byte("child")},
		)
	})
	t.Run("a duplicate file", func(t *testing.T) {
		mustRefuseTar(t, Limits{}, ReasonCollision, "a",
			tarEntry{name: "a", data: []byte("first")},
			tarEntry{name: "a", data: []byte("second")},
		)
	})
	t.Run("names that fold to one path", func(t *testing.T) {
		mustRefuseTar(t, Limits{}, ReasonCollision, "readme",
			tarEntry{name: "ReadMe", data: []byte("first")},
			tarEntry{name: "readme", data: []byte("second")},
		)
	})
}

func TestExtractTarGzEnforcesLimits(t *testing.T) {
	t.Run("one file is too large", func(t *testing.T) {
		mustRefuseTar(t, Limits{MaxFileBytes: 3}, ReasonFileTooLarge, "large",
			tarEntry{name: "large", data: []byte("four")})
	})
	t.Run("the total is too large", func(t *testing.T) {
		mustRefuseTar(t, Limits{MaxFileBytes: 10, MaxTotalBytes: 4}, ReasonTotalTooLarge, "",
			tarEntry{name: "one", data: []byte("123")},
			tarEntry{name: "two", data: []byte("456")})
	})
	t.Run("there are too many entries", func(t *testing.T) {
		mustRefuseTar(t, Limits{MaxEntries: 1}, ReasonTooManyEntries, "",
			tarEntry{name: "one"}, tarEntry{name: "two"})
	})
	t.Run("the compression ratio is too large", func(t *testing.T) {
		mustRefuseTar(t, Limits{MaxRatio: 1}, ReasonRatio, "",
			tarEntry{name: "zeros", data: bytes.Repeat([]byte{0}, 17<<20)})
	})
}

func TestExtractTarGzRejectsDamageWithoutLeavingFiles(t *testing.T) {
	l := newLayout(t)
	archive := filepath.Join(l.dir, "archive.tar.gz")
	if err := os.WriteFile(archive, []byte("not a gzip stream"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(context.Background(), archive, l.dest, Limits{}); err == nil {
		t.Fatal("ExtractTarGz accepted a damaged archive")
	}
	mustHoldOnly(t, l.dir, "archive.tar.gz")
	mustHoldOnly(t, l.outer, "engines")
}

func TestExtractTarGzRejectsTruncatedContent(t *testing.T) {
	l := newLayout(t)
	archive := writeTruncatedTar(t, l.dir)
	err := extractTar(context.Background(), archive, l.dest, Limits{})
	var refused *ArchiveError
	if !errors.As(err, &refused) || refused.Reason != ReasonContentMismatch {
		t.Fatalf("ExtractTarGz returned %v, want content_mismatch", err)
	}
	mustHoldOnly(t, l.dir, "archive.tar.gz")
	mustHoldOnly(t, l.outer, "engines")
}

func TestExtractTarGzRejectsBadGzipChecksum(t *testing.T) {
	l := newLayout(t)
	archive := writeTar(t, l.dir, tarEntry{name: "file", data: []byte("content")})
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-8] ^= 0xff
	if err := os.WriteFile(archive, data, 0o644); err != nil {
		t.Fatal(err)
	}
	err = extractTar(context.Background(), archive, l.dest, Limits{})
	var refused *ArchiveError
	if !errors.As(err, &refused) || refused.Reason != ReasonContentMismatch {
		t.Fatalf("ExtractTarGz returned %v, want content_mismatch", err)
	}
	mustHoldOnly(t, l.dir, "archive.tar.gz")
	mustHoldOnly(t, l.outer, "engines")
}

func TestExtractTarGzRefusesAWindowsDeviceName(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonDeviceName, "NUL",
		tarEntry{name: "NUL", data: []byte("x")})
}

func TestExtractTarGzRefusesANameThatChangesOnWindows(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonTrailingDotOrSpace, "readme.txt.",
		tarEntry{name: "readme.txt.", data: []byte("x")})
}

func TestExtractTarGzRefusesAColonStream(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonColon, "engine:hidden",
		tarEntry{name: "engine:hidden", data: []byte("x")})
}

func TestExtractTarGzRefusesAnEmptyName(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonInvalidName, "",
		tarEntry{name: "", data: []byte("x")})
}

func TestExtractTarGzRefusesAnOverlongName(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonInvalidName, strings.Repeat("x", maxNameBytes+1),
		tarEntry{name: strings.Repeat("x", maxNameBytes+1), data: []byte("x")})
}

func TestExtractTarGzRefusesANonUTF8Name(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonInvalidName, string([]byte{0xff}),
		tarEntry{name: string([]byte{0xff}), data: []byte("x")})
}

func TestExtractTarGzRefusesAControlCharacter(t *testing.T) {
	mustRefuseTar(t, Limits{}, ReasonInvalidName, "bad\nname",
		tarEntry{name: "bad\nname", data: []byte("x")})
}

func TestExtractTarGzRefusesAnExistingDestination(t *testing.T) {
	l := newLayout(t)
	archive := writeTar(t, l.dir, tarEntry{name: "file", data: []byte("x")})
	if err := os.Mkdir(l.dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := extractTar(context.Background(), archive, l.dest, Limits{}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("ExtractTarGz returned %v, want fs.ErrExist", err)
	}
}
