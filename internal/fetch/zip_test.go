package fetch

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/bambash/spork/internal/winsys"
)

// zipEntry is one entry of an archive that a test builds.
type zipEntry struct {
	name string
	data []byte
	// mode is the whole mode of the entry, with its type bits. Zero means
	// a file with 0644, or a folder with 0755 for a name that ends with a
	// slash.
	mode fs.FileMode
	// stored writes the data without compression.
	stored bool
	// extra is the extra field of the entry, which its local header and
	// the directory of the archive both hold.
	extra []byte
	// raw, when set, writes the entry without any check: the header as it
	// is, and data as the bytes after it.
	raw *zip.FileHeader
}

// writeZip writes an archive into dir and returns its path.
func writeZip(t *testing.T, dir string, entries ...zipEntry) string {
	t.Helper()
	path := filepath.Join(dir, "archive.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(file)
	for _, e := range entries {
		var out io.Writer
		if e.raw != nil {
			out, err = w.CreateRaw(e.raw)
		} else {
			header := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Extra: e.extra}
			if e.stored {
				header.Method = zip.Store
			}
			mode := e.mode
			if mode == 0 {
				mode = 0o644
				if strings.HasSuffix(e.name, "/") {
					mode = fs.ModeDir | 0o755
				}
			}
			header.SetMode(mode)
			out, err = w.CreateHeader(header)
		}
		if err != nil {
			t.Fatalf("add the entry %q: %v", e.name, err)
		}
		if len(e.data) > 0 {
			if _, err := out.Write(e.data); err != nil {
				t.Fatalf("write the entry %q: %v", e.name, err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// deflate packs data the way an archive holds it.
func deflate(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rawEntry makes an entry whose header claims a size and a checksum that
// the test chooses, whatever the content is.
func rawEntry(t *testing.T, name string, content []byte, claimedSize uint64, claimedCRC uint32) zipEntry {
	t.Helper()
	packed := deflate(t, content)
	return zipEntry{name: name, data: packed, raw: &zip.FileHeader{
		Name:               name,
		Method:             zip.Deflate,
		CRC32:              claimedCRC,
		CompressedSize64:   uint64(len(packed)),
		UncompressedSize64: claimedSize,
	}}
}

// layout is a folder for one extraction test: the archive goes into dir,
// and the target is dir/engine. outer is the folder above dir, where a
// path with two ".." parts would land.
type layout struct {
	outer string
	dir   string
	dest  string
}

func newLayout(t *testing.T) layout {
	t.Helper()
	outer := t.TempDir()
	dir := filepath.Join(outer, "engines")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return layout{outer: outer, dir: dir, dest: filepath.Join(dir, "engine")}
}

// mustHoldOnly fails the test when a folder holds anything but the names.
func mustHoldOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	slices.Sort(got)
	slices.Sort(names)
	if !slices.Equal(got, names) {
		t.Errorf("%s holds %q, want %q", dir, got, names)
	}
}

// mustRefuse extracts an archive and fails the test unless the archive is
// refused for the given reason and nothing is left of it: no target, no
// work folder, and no file outside.
func mustRefuse(t *testing.T, limits Limits, wantReason Reason, wantEntry string, entries ...zipEntry) {
	t.Helper()
	l := newLayout(t)
	archive := writeZip(t, l.dir, entries...)
	err := extractZip(context.Background(), archive, l.dest, limits)
	var refused *ArchiveError
	if !errors.As(err, &refused) {
		t.Fatalf("ExtractZip returned %v, want an *ArchiveError", err)
	}
	if refused.Reason != wantReason || refused.Entry != wantEntry {
		t.Errorf("refused for %q at the entry %q, want %q at %q", refused.Reason, refused.Entry, wantReason, wantEntry)
	}
	if !strings.Contains(err.Error(), "the archive is refused") {
		t.Errorf("the error %q does not say that the archive is refused", err)
	}
	mustHoldOnly(t, l.dir, "archive.zip")
	mustHoldOnly(t, l.outer, "engines")
}

// tree reads a folder into a map from the path, with forward slashes, to
// the content. A folder has its path with a slash at the end and no
// content.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	got := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.IsDir():
			got[rel+"/"] = ""
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			got[rel] = string(data)
		default:
			t.Errorf("%s is neither a file nor a folder", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestExtractZip(t *testing.T) {
	l := newLayout(t)
	big := testData(300_000, 70)
	archive := writeZip(t, l.dir,
		zipEntry{name: "pear-engine.exe", data: []byte("an invented program"), mode: 0o755},
		zipEntry{name: "lib/", mode: fs.ModeDir | 0o755},
		zipEntry{name: "lib/pear.dll", data: big},
		zipEntry{name: "lib/gpu/kernels.bin", data: bytes.Repeat([]byte("kernel "), 10_000), stored: true},
		zipEntry{name: "docs/Read Me (français).txt", data: []byte("bonjour")},
		zipEntry{name: "empty.txt"},
		zipEntry{name: "empty-folder/"},
		zipEntry{name: "COM10.txt", data: []byte("not a device")},
		zipEntry{name: "notes.v1.2..txt", data: []byte("dots inside a name are fine")},
		// A folder can be named again after a file in it.
		zipEntry{name: "lib/gpu/", mode: fs.ModeDir | 0o755},
	)
	if err := extractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	want := map[string]string{
		"pear-engine.exe":             "an invented program",
		"lib/":                        "",
		"lib/pear.dll":                string(big),
		"lib/gpu/":                    "",
		"lib/gpu/kernels.bin":         strings.Repeat("kernel ", 10_000),
		"docs/":                       "",
		"docs/Read Me (français).txt": "bonjour",
		"empty.txt":                   "",
		"empty-folder/":               "",
		"COM10.txt":                   "not a device",
		"notes.v1.2..txt":             "dots inside a name are fine",
	}
	got := tree(t, l.dest)
	for path, content := range want {
		if have, ok := got[path]; !ok || have != content {
			t.Errorf("%s: found = %v with %d bytes, want %d bytes", path, ok, len(have), len(content))
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s was written and is not in the archive", path)
		}
	}
	// The work folder is gone: the target has its place.
	mustHoldOnly(t, l.dir, "archive.zip", "engine")
}

func TestExtractZipKeepsTheExecutableBit(t *testing.T) {
	l := newLayout(t)
	archive := writeZip(t, l.dir,
		zipEntry{name: "bin/pear-engine", data: []byte("program"), mode: 0o755},
		zipEntry{name: "bin/owner-only", data: []byte("program"), mode: 0o700},
		zipEntry{name: "bin/setuid", data: []byte("program"), mode: fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky | 0o755},
		zipEntry{name: "share/readme.txt", data: []byte("text"), mode: 0o644},
		zipEntry{name: "share/open-to-all.txt", data: []byte("text"), mode: 0o666},
		zipEntry{name: "locked-folder/", mode: fs.ModeDir | 0o500},
		zipEntry{name: "locked-folder/file.txt", data: []byte("text")},
	)
	if err := extractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no executable bit")
	}
	// The process mask can take bits away. It cannot add one.
	wants := map[string]fs.FileMode{
		"bin/pear-engine":        0o755,
		"bin/owner-only":         0o755,
		"bin/setuid":             0o755,
		"share/readme.txt":       0o644,
		"share/open-to-all.txt":  0o644,
		"locked-folder":          fs.ModeDir | 0o755,
		"locked-folder/file.txt": 0o644,
		"bin":                    fs.ModeDir | 0o755,
		"":                       fs.ModeDir | 0o755,
	}
	for name, want := range wants {
		info, err := os.Stat(filepath.Join(l.dest, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := info.Mode()
		if got.IsDir() != want.IsDir() || got.Perm()&^want.Perm() != 0 {
			t.Errorf("%s has the mode %v, want no bit outside %v", name, got, want)
		}
		// A folder can take a bit such as setgid from the folder above it.
		// A file takes its bits from the archive alone.
		if special := got & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky); !got.IsDir() && special != 0 {
			t.Errorf("%s has the mode %v: an archive must not set these bits", name, got)
		}
		if exec := got&0o100 != 0; exec != (want&0o100 != 0) {
			t.Errorf("%s has the mode %v: the executable bit of its owner is wrong", name, got)
		}
		if got&0o600 != 0o600 {
			t.Errorf("%s has the mode %v: its owner cannot read and write it", name, got)
		}
	}
}

// An entry must not be written outside the target folder, by any spelling
// of a path that Windows or another system understands.
func TestExtractZipRefusesAPathThatLeavesTheFolder(t *testing.T) {
	tests := []struct {
		name   string
		reason Reason
	}{
		{"../spork-test-evil.txt", ReasonParentPath},
		{"../../spork-test-evil.txt", ReasonParentPath},
		{"lib/../../spork-test-evil.txt", ReasonParentPath},
		{"lib/../spork-test-evil.txt", ReasonParentPath},
		{"lib/..", ReasonParentPath},
		{"..", ReasonParentPath},
		{"../", ReasonParentPath},
		{`..\spork-test-evil.txt`, ReasonBackslash},
		{`lib\..\..\spork-test-evil.txt`, ReasonBackslash},
		{`lib/..\..\spork-test-evil.txt`, ReasonBackslash},
		{`\spork-test-evil.txt`, ReasonBackslash},
		{`\\server\share\spork-test-evil.txt`, ReasonBackslash},
		{`\\?\C:\spork-test-evil.txt`, ReasonBackslash},
		{`C:\spork-test-evil.txt`, ReasonBackslash},
		{"/spork-test-evil.txt", ReasonAbsolutePath},
		{"//server/share/spork-test-evil.txt", ReasonAbsolutePath},
		{"/", ReasonAbsolutePath},
		{"C:/spork-test-evil.txt", ReasonColon},
		{"C:spork-test-evil.txt", ReasonColon},
		{"c:", ReasonColon},
		{"lib/C:/spork-test-evil.txt", ReasonColon},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustRefuse(t, Limits{}, tt.reason, tt.name,
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: tt.name, data: contentFor(tt.name)},
			)
		})
	}
}

// A link in an archive can point outside the target folder, and a later
// entry can then write through it.
func TestExtractZipRefusesALink(t *testing.T) {
	t.Run("a link and a file behind it", func(t *testing.T) {
		mustRefuse(t, Limits{}, ReasonNotFileOrFolder, "lib",
			zipEntry{name: "lib", data: []byte("../.."), mode: fs.ModeSymlink | 0o777},
			zipEntry{name: "lib/spork-test-evil.txt", data: []byte("written through the link")},
		)
	})
	kinds := map[string]fs.FileMode{
		"a link":             fs.ModeSymlink | 0o777,
		"a device":           fs.ModeDevice | 0o644,
		"a character device": fs.ModeDevice | fs.ModeCharDevice | 0o644,
		"a named pipe":       fs.ModeNamedPipe | 0o644,
		"a socket":           fs.ModeSocket | 0o644,
	}
	for name, mode := range kinds {
		t.Run(name, func(t *testing.T) {
			mustRefuse(t, Limits{}, ReasonNotFileOrFolder, "docs/special",
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: "docs/special", data: []byte("target"), mode: mode},
			)
		})
	}
	t.Run("a folder that holds bytes", func(t *testing.T) {
		mustRefuse(t, Limits{}, ReasonNotFileOrFolder, "lib",
			zipEntry{name: "lib", data: []byte("content"), mode: fs.ModeDir | 0o755},
		)
	})
}

// Windows opens a device, not a file, for these names in any folder.
func TestExtractZipRefusesTheNameOfAWindowsDevice(t *testing.T) {
	for _, name := range []string{
		"NUL", "nul", "CON", "con", "PRN", "AUX", "COM1", "com9", "LPT1", "lpt9", "COM0", "LPT0",
		"CONIN$", "conout$", "COM\u00b9", "LPT\u00b3",
		"NUL.txt", "con.tar.gz", "aux.h", "COM1.log", "lib/NUL", "lib/aux.c", "NUL/readme.txt",
		"nul .txt",
	} {
		t.Run(name, func(t *testing.T) {
			mustRefuse(t, Limits{}, ReasonDeviceName, name,
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: name, data: []byte("sent to a device")},
			)
		})
	}
}

// Windows drops a dot or a space at the end of a name, so two names can
// become one, and a name can become a device.
func TestExtractZipRefusesANameThatWindowsChanges(t *testing.T) {
	for _, name := range []string{
		"readme.txt.", "readme.txt ", "readme.txt..", "readme. ", "lib./pear.dll", "lib /pear.dll",
		"...", "lib/ ", " ./x", "NUL.", "con ",
	} {
		t.Run(name, func(t *testing.T) {
			mustRefuse(t, Limits{}, ReasonTrailingDotOrSpace, name,
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: name, data: []byte("under a name that changes")},
			)
		})
	}
}

// A colon after a file name names another stream of the file on NTFS.
func TestExtractZipRefusesAStreamOfAFile(t *testing.T) {
	for _, name := range []string{"pear-engine.exe:hidden", "pear-engine.exe::$DATA", "lib:x/pear.dll", ":x"} {
		t.Run(name, func(t *testing.T) {
			mustRefuse(t, Limits{}, ReasonColon, name,
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: name, data: []byte("hidden")},
			)
		})
	}
}

// On a file system that ignores letter case, the second of two such
// entries replaces the first, which a check may have passed.
func TestExtractZipRefusesEntriesWithTheSamePath(t *testing.T) {
	tests := []struct {
		name   string
		first  string
		second string
	}{
		{"the same name twice", "lib/pear.dll", "lib/pear.dll"},
		{"letter case of a file", "Readme.txt", "README.TXT"},
		{"letter case of a folder", "Lib/a.dll", "lib/b.dll"},
		{"letter case of a folder entry", "Lib/", "LIB/"},
		{"letter case outside ASCII", "caf\u00e9.txt", "CAF\u00c9.txt"},
		{"a letter with two small forms", "ma\u017fs.txt", "MASS.txt"},
		{"the Kelvin sign", "\u212aelvin.txt", "kelvin.txt"},
		{"the dotless i", "f\u0131le.txt", "FILE.txt"},
		{"a file where a folder is", "data/a.txt", "data"},
		{"a folder where a file is", "data", "data/a.txt"},
		{"a folder entry where a file is", "data", "data/"},
		{"a file where a folder entry is", "data/", "data"},
		{"a file under a file of another case", "Data", "data/a.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustRefuse(t, Limits{}, ReasonCollision, tt.second,
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: tt.first, data: contentFor(tt.first)},
				zipEntry{name: tt.second, data: contentFor(tt.second)},
			)
		})
	}
}

// contentFor returns content for an entry: none for a folder.
func contentFor(name string) []byte {
	if strings.HasSuffix(name, "/") {
		return nil
	}
	return []byte("content of " + name)
}

func TestExtractZipRefusesANameThatIsNotValid(t *testing.T) {
	names := map[string]string{
		"no name":                  "",
		"an empty part":            "lib//pear.dll",
		"this folder":              "./pear.dll",
		"this folder in the path":  "lib/./pear.dll",
		"only this folder":         ".",
		"a zero byte":              "pear\x00.dll",
		"a line feed":              "pear\n.dll",
		"an escape character":      "pear\x1b[2J.dll",
		"a delete character":       "pear\x7f.dll",
		"a control character of 2": "pear\u0085.dll",
		"bytes that are not UTF-8": "pear\xff\xfe.dll",
		"a less-than sign":         "a<b",
		"a greater-than sign":      "a>b",
		"a quotation mark":         `a"b`,
		"a bar":                    "a|b",
		"a question mark":          "a?b",
		"a star":                   "lib/*.dll",
		"a name that is too long":  strings.Repeat("a/", 2100) + "b",
	}
	for label, name := range names {
		t.Run(label, func(t *testing.T) {
			mustRefuse(t, Limits{}, ReasonInvalidName, name,
				zipEntry{name: "pear-engine.exe", data: []byte("program")},
				zipEntry{name: name, data: []byte("content")},
			)
		})
	}
}

// An archive must not fill the disk, whatever sizes it states.
func TestExtractZipRefusesAnArchiveThatExpandsWithoutLimit(t *testing.T) {
	t.Run("a small archive that unpacks to a large file", func(t *testing.T) {
		// 24 MiB of one byte pack to a few thousand bytes.
		mustRefuse(t, Limits{}, ReasonRatio, "",
			zipEntry{name: "pear-engine.exe", data: []byte("program")},
			zipEntry{name: "lib/zeros.bin", data: make([]byte, 24<<20)},
		)
	})

	t.Run("an entry that states a small size and holds a large content", func(t *testing.T) {
		content := make([]byte, 8<<20)
		mustRefuse(t, Limits{}, ReasonContentMismatch, "lib/zeros.bin",
			zipEntry{name: "pear-engine.exe", data: []byte("program")},
			rawEntry(t, "lib/zeros.bin", content, 100, crc32.ChecksumIEEE(content)),
			zipEntry{name: "readme.txt", data: []byte("never written")},
		)
	})

	t.Run("an entry that states a size over the limit for one file", func(t *testing.T) {
		mustRefuse(t, Limits{MaxFileBytes: 1000}, ReasonFileTooLarge, "lib/pear.dll",
			zipEntry{name: "pear-engine.exe", data: testData(1000, 71)},
			zipEntry{name: "lib/pear.dll", data: testData(1001, 72)},
		)
	})

	t.Run("files that are too large together", func(t *testing.T) {
		mustRefuse(t, Limits{MaxTotalBytes: 2500}, ReasonTotalTooLarge, "",
			zipEntry{name: "a.bin", data: testData(1000, 73)},
			zipEntry{name: "b.bin", data: testData(1000, 74)},
			zipEntry{name: "c.bin", data: testData(501, 75)},
		)
	})

	t.Run("more entries than the limit", func(t *testing.T) {
		mustRefuse(t, Limits{MaxEntries: 3}, ReasonTooManyEntries, "",
			zipEntry{name: "a.txt"}, zipEntry{name: "b.txt"}, zipEntry{name: "c.txt"}, zipEntry{name: "d.txt"},
		)
	})

	t.Run("one folder named more often than the limit", func(t *testing.T) {
		mustRefuse(t, Limits{MaxEntries: 3}, ReasonTooManyEntries, "",
			zipEntry{name: "a/"}, zipEntry{name: "a/"}, zipEntry{name: "a/"}, zipEntry{name: "a/"},
		)
	})

	t.Run("folders count as entries", func(t *testing.T) {
		mustRefuse(t, Limits{MaxEntries: 3}, ReasonTooManyEntries, "",
			zipEntry{name: "a/b/c/d.txt", data: []byte("three folders and a file")},
		)
	})

	t.Run("at the limits", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir,
			zipEntry{name: "a/b/c.bin", data: testData(1000, 76)},
			zipEntry{name: "d.bin", data: testData(1000, 77)},
		)
		limits := Limits{MaxTotalBytes: 2000, MaxFileBytes: 1000, MaxEntries: 4, MaxRatio: 1}
		if err := extractZip(context.Background(), archive, l.dest, limits); err != nil {
			t.Fatalf("ExtractZip: %v", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip", "engine")
	})

	// The directory of an archive is read into memory before any entry
	// can be counted, so its size is bounded first.
	t.Run("a directory with more entries than the memory should hold", func(t *testing.T) {
		l := newLayout(t)
		entries := make([]zipEntry, 4000)
		for i := range entries {
			entries[i] = zipEntry{name: strings.Repeat("d", 40) + "-" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + "/" + strings.Repeat("f", 30) + string(rune('0'+i%10)) + string(rune('a'+(i/10)%26)) + string(rune('a'+(i/260)%26)), stored: true}
		}
		archive := writeZip(t, l.dir, entries...)
		file, err := os.Open(archive)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}

		_, err = openArchive(file, info.Size(), Limits{MaxEntries: 5}.withDefaults())
		var refused *ArchiveError
		if !errors.As(err, &refused) || refused.Reason != ReasonDirectoryTooLarge || refused.Entry != "" {
			t.Fatalf("openArchive returned %v, want the archive refused for the size of its directory", err)
		}
		reader, err := openArchive(file, info.Size(), Limits{}.withDefaults())
		if err != nil || len(reader.File) != len(entries) {
			t.Fatalf("openArchive with the default limits: %v", err)
		}
		// The content of an entry is read after the guard is off.
		if _, err := reader.File[0].Open(); err != nil {
			t.Errorf("open an entry after the directory was read: %v", err)
		}
	})
}

// The limits are checked against the sizes that the archive states. This
// is the count that makes those checks true.
func TestCopyEntryNeverWritesMoreThanTheStatedSize(t *testing.T) {
	buf := make([]byte, 1000)
	tests := []struct {
		name    string
		content int
		stated  int64
		ok      bool
	}{
		{"as stated", 5000, 5000, true},
		{"empty", 0, 0, true},
		{"one byte more", 5001, 5000, false},
		{"much more", 500_000, 100, false},
		{"content where none is stated", 1, 0, false},
		{"one byte less", 4999, 5000, false},
		{"no content where some is stated", 0, 5000, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := copyEntry(context.Background(), &out, bytes.NewReader(make([]byte, tt.content)), tt.stated, buf)
			if tt.ok {
				if err != nil || int64(out.Len()) != tt.stated {
					t.Fatalf("copyEntry wrote %d bytes and returned %v", out.Len(), err)
				}
				return
			}
			var refused *ArchiveError
			if !errors.As(err, &refused) || refused.Reason != ReasonContentMismatch {
				t.Fatalf("copyEntry returned %v, want the content refused", err)
			}
			if int64(out.Len()) > tt.stated {
				t.Errorf("copyEntry wrote %d bytes for an entry that stated %d", out.Len(), tt.stated)
			}
		})
	}

	t.Run("a context that ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var out bytes.Buffer
		err := copyEntry(ctx, &out, bytes.NewReader(make([]byte, 5000)), 5000, buf)
		if !errors.Is(err, context.Canceled) || out.Len() != 0 {
			t.Errorf("copyEntry wrote %d bytes and returned %v", out.Len(), err)
		}
	})
}

// A failure after some entries were written must leave nothing behind.
// The entry limit bounds the directory of an archive before an entry can
// be counted. An archive with few entries and much extra data in its
// directory passes that bound too. The reason must say so, and must not
// say that the archive has too many entries.
func TestExtractZipNamesTheDirectoryThatIsTooLarge(t *testing.T) {
	// An extra field has an identifier, a length and its data. No tool
	// reads this identifier.
	extra := make([]byte, 4+60_000)
	binary.LittleEndian.PutUint16(extra[0:], 0x7065)
	binary.LittleEndian.PutUint16(extra[2:], 60_000)
	entries := []zipEntry{
		{name: "bin/pear-engine.exe", data: contentFor("bin/pear-engine.exe"), extra: extra},
		{name: "bin/pear.dll", data: contentFor("bin/pear.dll"), extra: extra},
		{name: "README.txt", data: contentFor("README.txt"), extra: extra},
	}
	// Five entries may have a directory of 128 KiB and 5 times 558 bytes.
	// This one has 180,000 bytes, and three entries.
	mustRefuse(t, Limits{MaxEntries: 5}, ReasonDirectoryTooLarge, "", entries...)
	err := &ArchiveError{Reason: ReasonDirectoryTooLarge}
	if text := err.Error(); !strings.Contains(text, "directory") || strings.Contains(text, "more entries") {
		t.Errorf("the error %q does not name the directory as the reason", text)
	}

	// The default limits leave room for such a directory.
	l := newLayout(t)
	archive := writeZip(t, l.dir, entries...)
	if err := extractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
		t.Fatalf("ExtractZip with the default limits: %v", err)
	}
	want := map[string]string{
		"bin/":                "",
		"bin/pear-engine.exe": "content of bin/pear-engine.exe",
		"bin/pear.dll":        "content of bin/pear.dll",
		"README.txt":          "content of README.txt",
	}
	if got := tree(t, l.dest); !maps.Equal(got, want) {
		t.Errorf("unpacked %v, want %v", got, want)
	}

	// An archive with more entries than the limit, and a small directory,
	// keeps the reason that names the entries.
	mustRefuse(t, Limits{MaxEntries: 2}, ReasonTooManyEntries, "",
		zipEntry{name: "a.txt", data: contentFor("a.txt")},
		zipEntry{name: "b.txt", data: contentFor("b.txt")},
		zipEntry{name: "c.txt", data: contentFor("c.txt")},
	)
}

// An archive states the size of each of its files. When the files do not
// fit on the disk with the margin, nothing of the archive is written.
func TestExtractZipRefusesAnArchiveThatDoesNotFitOnTheDisk(t *testing.T) {
	entries := []zipEntry{
		{name: "bin/pear-engine.exe", data: testData(60_000, 83), stored: true},
		// Text that packs well: the stated size counts, not the packed one.
		{name: "README.txt", data: bytes.Repeat([]byte("pear "), 8_000)},
		{name: "empty/"},
	}
	const total, margin = 100_000, 5_000

	t.Run("one byte short", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entries...)
		disk := diskWith(total + margin - 1)
		c := New(Options{FreeSpace: disk.FreeSpace, SpaceMargin: margin})
		err := c.ExtractZip(context.Background(), archive, l.dest, Limits{})
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) {
			t.Fatalf("ExtractZip returned %v, want a *NoSpaceError", err)
		}
		if want := (&NoSpaceError{Dir: l.dir, Need: total + margin, Free: total + margin - 1}); *noSpace != *want {
			t.Errorf("error = %+v, want %+v", noSpace, want)
		}
		// The folder that will hold the target is measured, once.
		if got := disk.asked(); !slices.Equal(got, []string{l.dir}) {
			t.Errorf("measured %q, want %q", got, []string{l.dir})
		}
		// No target, and no work folder.
		mustHoldOnly(t, l.dir, "archive.zip")
	})

	t.Run("just enough", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entries...)
		c := New(Options{FreeSpace: diskWith(total + margin).FreeSpace, SpaceMargin: margin})
		if err := c.ExtractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
			t.Fatalf("ExtractZip: %v", err)
		}
		mustHoldOnly(t, l.dest, "bin", "README.txt", "empty")
	})

	t.Run("the default margin", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entries...)
		c := New(Options{FreeSpace: diskWith(total + 2<<30 - 1).FreeSpace})
		err := c.ExtractZip(context.Background(), archive, l.dest, Limits{})
		var noSpace *NoSpaceError
		if !errors.As(err, &noSpace) || noSpace.Need != total+2<<30 {
			t.Fatalf("ExtractZip returned %v, want a *NoSpaceError for the files and 2 GB", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip")
	})

	// A refused archive is refused whatever the disk says, and the disk is
	// not asked.
	t.Run("an archive that breaks a rule", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, zipEntry{name: "../pear-engine.exe", data: []byte("program")})
		disk := diskWith(0)
		c := New(Options{FreeSpace: disk.FreeSpace, SpaceMargin: margin})
		err := c.ExtractZip(context.Background(), archive, l.dest, Limits{})
		var refused *ArchiveError
		if !errors.As(err, &refused) || refused.Reason != ReasonParentPath {
			t.Fatalf("ExtractZip returned %v, want the archive refused for its path", err)
		}
		if got := disk.asked(); len(got) != 0 {
			t.Errorf("measured %q, want no measurement", got)
		}
	})

	for name, measureErr := range map[string]error{
		"the measurement fails":    errors.New("no such volume"),
		"the system has no answer": winsys.ErrUnsupported,
	} {
		t.Run(name, func(t *testing.T) {
			l := newLayout(t)
			archive := writeZip(t, l.dir, entries...)
			logs := &syncBuffer{}
			c := New(Options{
				FreeSpace: func(string) (uint64, error) { return 0, measureErr },
				Logger:    slog.New(slog.NewTextHandler(logs, nil)),
			})
			if err := c.ExtractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
				t.Fatalf("ExtractZip: %v", err)
			}
			mustHoldOnly(t, l.dest, "bin", "README.txt", "empty")
			warned := strings.Contains(logs.String(), "the free space cannot be measured")
			if want := !errors.Is(measureErr, winsys.ErrUnsupported); warned != want {
				t.Errorf("a warning in the log: %v, want %v:\n%s", warned, want, logs.String())
			}
		})
	}
}

func TestExtractZipLeavesNothingAfterAFailureInTheMiddle(t *testing.T) {
	content := testData(50_000, 78)
	t.Run("an entry with a wrong checksum", func(t *testing.T) {
		mustRefuse(t, Limits{}, ReasonContentMismatch, "lib/pear.dll",
			zipEntry{name: "pear-engine.exe", data: testData(20_000, 79)},
			zipEntry{name: "lib/first.dll", data: testData(20_000, 80)},
			rawEntry(t, "lib/pear.dll", content, uint64(len(content)), crc32.ChecksumIEEE(content)+1),
			zipEntry{name: "readme.txt", data: []byte("never written")},
		)
	})

	t.Run("an entry that holds less than it states", func(t *testing.T) {
		mustRefuse(t, Limits{}, ReasonContentMismatch, "lib/pear.dll",
			zipEntry{name: "pear-engine.exe", data: testData(20_000, 81)},
			rawEntry(t, "lib/pear.dll", content, uint64(len(content))+1, crc32.ChecksumIEEE(content)),
		)
	})

	t.Run("a context that ends", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, zipEntry{name: "pear-engine.exe", data: testData(20_000, 82)})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := extractZip(ctx, archive, l.dest, Limits{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("ExtractZip returned %v, want context.Canceled", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip")
	})
}

func TestExtractZipNeedsANewFolder(t *testing.T) {
	entry := zipEntry{name: "pear-engine.exe", data: []byte("program")}

	t.Run("the target is a folder", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entry)
		if err := os.Mkdir(l.dest, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(l.dest, "in-use.txt"), []byte("the version in use"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("ExtractZip returned %v, want an error for a target that exists", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip", "engine")
		mustHoldOnly(t, l.dest, "in-use.txt")
	})

	t.Run("the target is a file", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entry)
		if err := os.WriteFile(l.dest, []byte("a file"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("ExtractZip returned %v, want an error for a target that exists", err)
		}
		mustHold(t, l.dest, []byte("a file"))
		mustHoldOnly(t, l.dir, "archive.zip", "engine")
	})

	t.Run("the folder above the target is missing", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entry)
		dest := filepath.Join(l.dir, "missing", "engine")
		if err := extractZip(context.Background(), archive, dest, Limits{}); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ExtractZip returned %v, want an error for the missing folder", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip")
	})

	t.Run("no archive", func(t *testing.T) {
		l := newLayout(t)
		err := extractZip(context.Background(), filepath.Join(l.dir, "missing.zip"), l.dest, Limits{})
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("ExtractZip returned %v, want an error for the missing archive", err)
		}
		mustHoldOnly(t, l.dir)
	})

	t.Run("a file that is no archive", func(t *testing.T) {
		l := newLayout(t)
		archive := filepath.Join(l.dir, "archive.zip")
		if err := os.WriteFile(archive, testData(5_000, 83), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); !errors.Is(err, zip.ErrFormat) {
			t.Fatalf("ExtractZip returned %v, want zip.ErrFormat", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip")
	})

	t.Run("an archive with no entry", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir)
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
			t.Fatalf("ExtractZip: %v", err)
		}
		mustHoldOnly(t, l.dest)
	})
}

func TestEntryPath(t *testing.T) {
	good := []struct {
		name  string
		parts []string
		dir   bool
	}{
		{"pear-engine.exe", []string{"pear-engine.exe"}, false},
		{"lib/gpu/kernels.bin", []string{"lib", "gpu", "kernels.bin"}, false},
		{"lib/", []string{"lib"}, true},
		{"lib/gpu/", []string{"lib", "gpu"}, true},
		{".hidden", []string{".hidden"}, false},
		{"..hidden", []string{"..hidden"}, false},
		{"a..b/c...d", []string{"a..b", "c...d"}, false},
		{" leading space", []string{" leading space"}, false},
		{"COM10", []string{"COM10"}, false},
		{"LPT", []string{"LPT"}, false},
		{"COM", []string{"COM"}, false},
		{"console", []string{"console"}, false},
		{"nullable.txt", []string{"nullable.txt"}, false},
		{"aux1", []string{"aux1"}, false},
		{"CONIN", []string{"CONIN"}, false},
		{"$Recycle", []string{"$Recycle"}, false},
		{"日本語/ファイル.txt", []string{"日本語", "ファイル.txt"}, false},
		{"a b/c d.txt", []string{"a b", "c d.txt"}, false},
		{"semi;colon,comma&and.txt", []string{"semi;colon,comma&and.txt"}, false},
	}
	for _, tt := range good {
		parts, dir, reason := entryPath(tt.name)
		if reason != "" || !slices.Equal(parts, tt.parts) || dir != tt.dir {
			t.Errorf("entryPath(%q) = %q, %v, %q, want %q, %v and no reason", tt.name, parts, dir, reason, tt.parts, tt.dir)
		}
	}
	// The refusals have their own tests, through ExtractZip. These are the
	// ones where two rules meet, and the stronger reason must win.
	bad := []struct {
		name string
		want Reason
	}{
		{`C:\..\x`, ReasonBackslash},
		{"/../x", ReasonAbsolutePath},
		{"C:/../x", ReasonColon},
		{"../NUL", ReasonParentPath},
		{"NUL/..", ReasonDeviceName},
		{"a//", ReasonInvalidName},
		{"//", ReasonAbsolutePath},
		{"a/ /b", ReasonTrailingDotOrSpace},
		{" ", ReasonTrailingDotOrSpace},
		{"\xff", ReasonInvalidName},
	}
	for _, tt := range bad {
		if parts, _, reason := entryPath(tt.name); reason != tt.want || parts != nil {
			t.Errorf("entryPath(%q) = %q, %q, want the reason %q and no parts", tt.name, parts, reason, tt.want)
		}
	}
}

func FuzzEntryPath(f *testing.F) {
	for _, seed := range []string{
		"pear-engine.exe", "lib/gpu/kernels.bin", "lib/", "", ".", "..", "../x", "a/../b", `..\x`, `a\b`,
		"/x", "//x/y", "C:/x", "C:x", "x:y", "NUL", "nul.txt", "COM1", "COM\u00b9", "lib/aux", "a.", "a ",
		"a/./b", "a//b", "a\x00b", "a\nb", "a<b", "\xff", "caf\u00e9", "CONIN$", " ", "...", "a/b/",
		// Names that start with two dots and are no parent folder.
		"..0", "..hidden/x", "a/..b",
	} {
		f.Add(seed)
	}
	root := filepath.Join(f.TempDir(), "root")
	f.Fuzz(func(t *testing.T, name string) {
		parts, dir, reason := entryPath(name)
		if reason != "" {
			if parts != nil {
				t.Fatalf("entryPath(%q) returned parts with the reason %q", name, reason)
			}
			return
		}
		// An accepted name is the parts joined with slashes, and nothing
		// else: no part was dropped or changed.
		joined := strings.Join(parts, "/")
		if dir {
			joined += "/"
		}
		if joined != name {
			t.Fatalf("entryPath(%q) returned the parts %q", name, parts)
		}
		if !utf8.ValidString(name) {
			t.Fatalf("entryPath accepted %q, which is not UTF-8", name)
		}
		for _, part := range parts {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\:<>\"|?*") {
				t.Fatalf("entryPath(%q) accepted the part %q", name, part)
			}
			if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || isDeviceName(part) {
				t.Fatalf("entryPath(%q) accepted the part %q", name, part)
			}
			for _, r := range part {
				if r < 0x20 || r == 0x7f {
					t.Fatalf("entryPath(%q) accepted a control character", name)
				}
			}
		}
		// The rules of this system agree: the path is local, and it stays
		// under the folder it is joined to.
		local := filepath.Join(parts...)
		if !filepath.IsLocal(local) {
			t.Fatalf("entryPath accepted %q, and the system does not see %q as local", name, local)
		}
		full := filepath.Join(root, local)
		rel, err := filepath.Rel(root, full)
		if err != nil || rel != local || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("entryPath accepted %q, which leaves the folder: %q", name, rel)
		}
	})
}

func TestIsDeviceName(t *testing.T) {
	devices := []string{
		"CON", "con", "Con", "PRN", "AUX", "NUL", "COM0", "COM1", "COM9", "LPT0", "LPT1", "LPT9",
		"CONIN$", "CONOUT$", "conin$", "COM\u00b9", "COM\u00b2", "COM\u00b3", "LPT\u00b9",
		"NUL.txt", "NUL.tar.gz", "nul.", "con .txt", "AUX  .c", "COM1.", "NUL  ",
	}
	for _, name := range devices {
		if !isDeviceName(name) {
			t.Errorf("isDeviceName(%q) = false, want true", name)
		}
	}
	files := []string{
		"", "CO", "CONS", "CONSOLE", "NULL", "NUL1", "COM", "COM10", "COM1A", "COMA", "LPT", "LPT10",
		"PRN1", "AUXILIARY", "CONIN", "CONOUT", "CONIN$$", "$CON", "_NUL", "NUL_", "a.NUL", "x.con",
		"COM\u2074", "COM\u00b9\u00b2", ".NUL", "NUL-1.txt", "N U L",
	}
	for _, name := range files {
		if isDeviceName(name) {
			t.Errorf("isDeviceName(%q) = true, want false", name)
		}
	}
}

func TestFoldCase(t *testing.T) {
	same := [][]string{
		{"readme.txt", "README.TXT", "ReadMe.Txt"},
		{"lib/pear.dll", "LIB/PEAR.DLL"},
		{"caf\u00e9", "CAF\u00c9"},
		{"\u03c3", "\u03a3", "\u03c2"},
		{"k", "K", "\u212a"},
		{"s", "S", "\u017f"},
		{"\u00df", "\u1e9e"},
		{"\u0434", "\u0414"},
		// The dotless i has the upper-case form of the plain one.
		{"i", "I", "\u0131"},
		{"", ""},
	}
	for _, group := range same {
		for _, name := range group[1:] {
			if foldCase(name) != foldCase(group[0]) {
				t.Errorf("foldCase(%q) = %q and foldCase(%q) = %q, want the same", name, foldCase(name), group[0], foldCase(group[0]))
			}
		}
	}
	different := [][2]string{
		{"readme.txt", "readme.md"},
		{"a/b", "ab"},
		{"a/b", "a\\b"},
		{"caf\u00e9", "cafe"},
		{"file1", "file2"},
		{"\u00df", "ss"},
		{"i", "\u0130"},
	}
	for _, pair := range different {
		if foldCase(pair[0]) == foldCase(pair[1]) {
			t.Errorf("foldCase(%q) and foldCase(%q) are both %q, want them to differ", pair[0], pair[1], foldCase(pair[0]))
		}
	}
}

func TestLimitsDefaults(t *testing.T) {
	got := Limits{}.withDefaults()
	want := Limits{MaxTotalBytes: 32 << 30, MaxFileBytes: 16 << 30, MaxEntries: 100_000, MaxRatio: 100}
	if got != want {
		t.Errorf("default limits = %+v, want %+v", got, want)
	}
	// A negative limit is not "no limit".
	if got := (Limits{MaxTotalBytes: -1, MaxFileBytes: -1, MaxEntries: -1, MaxRatio: -1}).withDefaults(); got != want {
		t.Errorf("negative limits = %+v, want the defaults", got)
	}
	set := Limits{MaxTotalBytes: 1, MaxFileBytes: 2, MaxEntries: 3, MaxRatio: 4}
	if got := set.withDefaults(); got != set {
		t.Errorf("limits of the caller = %+v, want %+v", got, set)
	}
}

func TestArchiveErrorNamesTheEntrySafely(t *testing.T) {
	err := &ArchiveError{Entry: "lib/evil\n2031-03-04 level=INFO msg=forged", Reason: ReasonInvalidName}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("the error holds a line break of the entry name: %q", err.Error())
	}
	whole := &ArchiveError{Reason: ReasonRatio}
	if got, want := whole.Error(), "the archive is refused: it unpacks to too many times its own size"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	for reason := range reasonText {
		if text := (&ArchiveError{Entry: "x", Reason: reason}).Error(); !strings.Contains(text, reasonText[reason]) {
			t.Errorf("the error for %q is %q", reason, text)
		}
	}
	if got := (&ArchiveError{Reason: "a_new_reason"}).Error(); !strings.Contains(got, "a_new_reason") {
		t.Errorf("the error for an unknown reason is %q", got)
	}
}

func TestExtractZipFilesWritesOnlyTheNamedFiles(t *testing.T) {
	l := newLayout(t)
	archive := writeZip(t, l.dir,
		zipEntry{name: "pkg/bin/arm64/pear.dll", data: []byte("an invented library")},
		zipEntry{name: "pkg/bin/arm64/plum.dll", data: []byte("another invented library")},
		zipEntry{name: "pkg/LICENSE", data: []byte("an invented licence")},
		zipEntry{name: "pkg/include/pear.h", data: []byte("/* invented */")},
	)
	err := New(Options{FreeSpace: plentyOfSpace}).ExtractZipFiles(context.Background(), archive, l.dest, []ZipFile{
		{Entry: "pkg/bin/arm64/pear.dll", Name: "pear.dll"},
		{Entry: "pkg/LICENSE", Name: "LICENSE-pear.txt"},
	}, Limits{})
	if err != nil {
		t.Fatalf("ExtractZipFiles: %v", err)
	}
	want := map[string]string{"pear.dll": "an invented library", "LICENSE-pear.txt": "an invented licence"}
	if got := tree(t, l.dest); !maps.Equal(got, want) {
		t.Errorf("unpacked = %q, want %q", got, want)
	}
	mustHoldOnly(t, l.dir, "archive.zip", "engine")
}

func TestExtractZipFilesNeedsEveryNamedEntry(t *testing.T) {
	l := newLayout(t)
	archive := writeZip(t, l.dir, zipEntry{name: "pkg/bin/pear.dll", data: []byte("x")})
	client := New(Options{FreeSpace: plentyOfSpace})
	for _, entry := range []string{"pkg/bin/plum.dll", "pkg/bin/PEAR.dll", "pkg/bin", "pear.dll"} {
		err := client.ExtractZipFiles(context.Background(), archive, l.dest, []ZipFile{{Entry: entry, Name: "pear.dll"}}, Limits{})
		var missing *MissingEntryError
		if !errors.As(err, &missing) || missing.Entry != entry {
			t.Errorf("entry %q: err = %v, want a *MissingEntryError", entry, err)
		}
	}
	mustHoldOnly(t, l.dir, "archive.zip")
}

func TestExtractZipFilesChecksThePinnedSizeBeforeItWrites(t *testing.T) {
	l := newLayout(t)
	archive := writeZip(t, l.dir, zipEntry{name: "pkg/pear.dll", data: []byte("an invented library")})
	client := New(Options{FreeSpace: plentyOfSpace})

	var sized *EntrySizeError
	err := client.ExtractZipFiles(context.Background(), archive, l.dest,
		[]ZipFile{{Entry: "pkg/pear.dll", Name: "pear.dll", Size: 20}}, Limits{})
	if !errors.As(err, &sized) || sized.Entry != "pkg/pear.dll" || sized.Want != 20 || sized.Got != 19 {
		t.Fatalf("err = %v, want an *EntrySizeError for 19 bytes against 20", err)
	}
	mustHoldOnly(t, l.dir, "archive.zip")

	err = client.ExtractZipFiles(context.Background(), archive, l.dest,
		[]ZipFile{{Entry: "pkg/pear.dll", Name: "pear.dll", Size: -1}}, Limits{})
	if err == nil || errors.As(err, &sized) {
		t.Fatalf("err = %v, want an error that is not an *EntrySizeError", err)
	}
	mustHoldOnly(t, l.dir, "archive.zip")

	err = client.ExtractZipFiles(context.Background(), archive, l.dest,
		[]ZipFile{{Entry: "pkg/pear.dll", Name: "pear.dll", Size: 19}}, Limits{})
	if err != nil {
		t.Fatalf("ExtractZipFiles with the stated size: %v", err)
	}
	want := map[string]string{"pear.dll": "an invented library"}
	if got := tree(t, l.dest); !maps.Equal(got, want) {
		t.Errorf("unpacked = %q, want %q", got, want)
	}
}

func TestExtractZipFilesChecksEveryEntry(t *testing.T) {
	l := newLayout(t)
	archive := writeZip(t, l.dir,
		zipEntry{name: "pkg/pear.dll", data: []byte("x")},
		zipEntry{name: "../evil.dll", data: []byte("x")},
	)
	err := New(Options{FreeSpace: plentyOfSpace}).ExtractZipFiles(context.Background(), archive, l.dest,
		[]ZipFile{{Entry: "pkg/pear.dll", Name: "pear.dll"}}, Limits{})
	var refused *ArchiveError
	if !errors.As(err, &refused) || refused.Reason != ReasonParentPath {
		t.Fatalf("err = %v, want an *ArchiveError for the parent path", err)
	}
	mustHoldOnly(t, l.dir, "archive.zip")
	mustHoldOnly(t, l.outer, "engines")
}

func TestExtractZipFilesRefusesANameThatIsNotPlain(t *testing.T) {
	l := newLayout(t)
	archive := writeZip(t, l.dir, zipEntry{name: "pkg/pear.dll", data: []byte("x")})
	client := New(Options{FreeSpace: plentyOfSpace})
	for _, files := range [][]ZipFile{
		nil,
		{{Entry: "pkg/pear.dll", Name: ""}},
		{{Entry: "pkg/pear.dll", Name: "bin/pear.dll"}},
		{{Entry: "pkg/pear.dll", Name: `bin\pear.dll`}},
		{{Entry: "pkg/pear.dll", Name: ".."}},
		{{Entry: "pkg/pear.dll", Name: "C:pear.dll"}},
		{{Entry: "pkg/pear.dll", Name: "NUL.dll"}},
		{{Entry: "pkg/pear.dll", Name: "pear.dll"}, {Entry: "pkg/pear.dll", Name: "PEAR.dll"}},
	} {
		if err := client.ExtractZipFiles(context.Background(), archive, l.dest, files, Limits{}); err == nil {
			t.Errorf("the files %+v were accepted", files)
		}
	}
	mustHoldOnly(t, l.dir, "archive.zip")
}

// TestExtractZipLock checks the lock of an unpack: a lock that another holder
// has stops the unpack, and a lock file without a holder does not.
func TestExtractZipLock(t *testing.T) {
	entry := zipEntry{name: "a.txt", data: []byte("an invented file")}

	t.Run("another holder", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entry)
		unlock, err := winsys.LockTransientFile(l.dest + unpackLockSuffix)
		if err != nil {
			t.Fatalf("lock the folder: %v", err)
		}
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); !errors.Is(err, ErrUnpackRunning) {
			t.Fatalf("ExtractZip while the lock is held: error = %v, want ErrUnpackRunning", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip", "engine.unpack.lock")
		if err := unlock(); err != nil {
			t.Fatalf("unlock: %v", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip")
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
			t.Fatalf("ExtractZip after the unlock: %v", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip", "engine")
	})

	t.Run("a lock file without a holder", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entry)
		if err := os.WriteFile(l.dest+unpackLockSuffix, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := extractZip(context.Background(), archive, l.dest, Limits{}); err != nil {
			t.Fatalf("ExtractZip over a lock file without a holder: %v", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip", "engine")
	})

	t.Run("the files of an archive", func(t *testing.T) {
		l := newLayout(t)
		archive := writeZip(t, l.dir, entry)
		unlock, err := winsys.LockTransientFile(l.dest + unpackLockSuffix)
		if err != nil {
			t.Fatalf("lock the folder: %v", err)
		}
		c := New(Options{FreeSpace: plentyOfSpace})
		files := []ZipFile{{Entry: "a.txt", Name: "a.txt"}}
		if err := c.ExtractZipFiles(context.Background(), archive, l.dest, files, Limits{}); !errors.Is(err, ErrUnpackRunning) {
			t.Fatalf("ExtractZipFiles while the lock is held: error = %v, want ErrUnpackRunning", err)
		}
		if err := unlock(); err != nil {
			t.Fatalf("unlock: %v", err)
		}
		if err := c.ExtractZipFiles(context.Background(), archive, l.dest, files, Limits{}); err != nil {
			t.Fatalf("ExtractZipFiles after the unlock: %v", err)
		}
		mustHoldOnly(t, l.dir, "archive.zip", "engine")
	})
}
