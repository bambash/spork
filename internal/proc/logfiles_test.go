package proc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// logDay is the day of the invented logs in these tests.
func logDay(hour, minute int) time.Time {
	return time.Date(2026, 12, 18, hour, minute, 0, 0, time.UTC)
}

func TestLogName(t *testing.T) {
	zone := time.FixedZone("east", 2*60*60)
	tests := []struct {
		name  string
		start time.Time
		want  string
	}{
		{"coder", time.Date(2026, 12, 18, 9, 30, 15, 250_000_000, time.UTC), "coder-20261218T093015.250Z.log"},
		// The time is written in UTC, whatever its zone.
		{"coder", time.Date(2026, 12, 18, 9, 30, 15, 250_000_000, zone), "coder-20261218T073015.250Z.log"},
		{"coder", time.Date(2027, 1, 1, 0, 0, 0, 999_999_999, time.UTC), "coder-20270101T000000.999Z.log"},
		{"small-model.q4_k", logDay(7, 5), "small-model.q4_k-20261218T070500.000Z.log"},
		// Characters that a file name cannot hold on every system.
		{`org/model:tag`, logDay(7, 5), "org_model_tag-20261218T070500.000Z.log"},
		{`a\b*c?d"e<f>g|h`, logDay(7, 5), "a_b_c_d_e_f_g_h-20261218T070500.000Z.log"},
		{"two words", logDay(7, 5), "two_words-20261218T070500.000Z.log"},
		{"mod\u00e8le", logDay(7, 5), "mod_le-20261218T070500.000Z.log"},
		{"../../outside", logDay(7, 5), ".._.._outside-20261218T070500.000Z.log"},
		{"", logDay(7, 5), "_-20261218T070500.000Z.log"},
	}
	for _, tt := range tests {
		got := LogName(tt.name, tt.start)
		if got != tt.want {
			t.Errorf("LogName(%q, %v) = %q, want %q", tt.name, tt.start, got, tt.want)
		}
		if strings.ContainsAny(got, `/\:`) {
			t.Errorf("LogName(%q) = %q, which is more than a file name", tt.name, got)
		}
	}
}

func TestParseLogNameReadsWhatLogNameMade(t *testing.T) {
	starts := []time.Time{
		logDay(0, 0),
		time.Date(2026, 12, 18, 23, 59, 59, 999_000_000, time.UTC),
		time.Date(2031, 2, 3, 4, 5, 6, 70_000_000, time.FixedZone("west", -7*60*60)),
	}
	names := []string{"coder", "a", "small-model.q4_k", "ends-with-dash-", "-starts-with-dash", "x-20261218T093015.250Z", "has_under", "v1.2.3"}
	for _, name := range names {
		for _, start := range starts {
			file := LogName(name, start)
			gotName, gotStart, ok := ParseLogName(file)
			if !ok {
				t.Errorf("ParseLogName(%q) did not recognise the name", file)
				continue
			}
			if gotName != name {
				t.Errorf("ParseLogName(%q): name = %q, want %q", file, gotName, name)
			}
			if !gotStart.Equal(start) {
				t.Errorf("ParseLogName(%q): start = %v, want %v", file, gotStart, start)
			}
			if gotStart.Location() != time.UTC {
				t.Errorf("ParseLogName(%q): the start is not in UTC", file)
			}
		}
	}
	// The name that LogName made safe comes back in its safe form.
	if name, _, ok := ParseLogName(LogName("org/model", logDay(1, 2))); !ok || name != "org_model" {
		t.Errorf("ParseLogName of a name that was made safe = %q, %v; want %q, true", name, ok, "org_model")
	}
}

func TestParseLogNameRefusesOtherFiles(t *testing.T) {
	for _, file := range []string{
		"",
		"notes.txt",
		"engine.log",
		".log",
		"coder-20261218T093015.250Z",
		"coder-20261218T093015.250Z.txt",
		"coder-20261218T093015.250Z.log.bak",
		"coder-20261218T093015.250Z.LOG",
		// No name, or no dash before the stamp.
		"-20261218T093015.250Z.log",
		"20261218T093015.250Z.log",
		"coder20261218T093015.250Z.log",
		"coder_20261218T093015.250Z.log",
		// A stamp of another form.
		"coder-20261218T093015Z.log",
		"coder-20261218T093015.25Z.log",
		"coder-20261218T093015.2500Z.log",
		"coder-2026-12-18T09:30:15.250Z.log",
		"coder-20261218 093015.250Z.log",
		"coder-20261218T093015.250+.log",
		"coder-20261218T093015,250Z.log",
		"coder-20261218t093015.250z.log",
		// A time that does not exist.
		"coder-20261318T093015.250Z.log",
		"coder-20261232T093015.250Z.log",
		"coder-20261218T250000.000Z.log",
		// A name that LogName never makes.
		"two words-20261218T093015.250Z.log",
		"mod\u00e8le-20261218T093015.250Z.log",
		"sub/coder-20261218T093015.250Z.log",
		`sub\coder-20261218T093015.250Z.log`,
	} {
		if name, start, ok := ParseLogName(file); ok {
			t.Errorf("ParseLogName(%q) = %q, %v, true; want it to refuse the name", file, name, start)
		}
	}
}

func TestLogNamesSortByTime(t *testing.T) {
	var files []string
	start := time.Date(2026, 12, 31, 23, 59, 58, 0, time.UTC)
	for i := range 40 {
		files = append(files, LogName("coder", start.Add(time.Duration(i)*137*time.Millisecond)))
	}
	if !slices.IsSorted(files) {
		t.Errorf("the names of later logs do not sort after the names of earlier logs:\n%s", strings.Join(files, "\n"))
	}
}

// logFolder is a folder of invented log files for the Prune tests.
type logFolder struct {
	t   *testing.T
	dir string
}

func newLogFolder(t *testing.T) *logFolder {
	t.Helper()
	return &logFolder{t: t, dir: t.TempDir()}
}

// add makes a log of the given size and returns its path.
func (f *logFolder) add(name string, start time.Time, size int) string {
	f.t.Helper()
	return f.addFile(LogName(name, start), size)
}

// addFile makes a file of the given size and returns its path.
func (f *logFolder) addFile(file string, size int) string {
	f.t.Helper()
	path := filepath.Join(f.dir, file)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

// files returns the names of the files and folders in the folder, sorted.
func (f *logFolder) files() []string {
	f.t.Helper()
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}

// bases returns the file names of paths, sorted.
func bases(paths []string) []string {
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = filepath.Base(path)
	}
	slices.Sort(names)
	return names
}

func TestPruneKeepsTheNewestLogsOfEachName(t *testing.T) {
	f := newLogFolder(t)
	var coder []string
	for hour := 1; hour <= 5; hour++ {
		coder = append(coder, f.add("coder", logDay(hour, 0), 10))
	}
	chat := []string{f.add("chat", logDay(0, 30), 10), f.add("chat", logDay(2, 30), 10)}
	// A name that starts with another name is a name of its own.
	other := f.add("coder-big", logDay(0, 10), 10)

	removed, err := Prune(f.dir, 2, 0)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got, want := bases(removed), bases(coder[:3]); !slices.Equal(got, want) {
		t.Errorf("Prune removed %q, want the three oldest logs of the first name: %q", got, want)
	}
	for _, path := range removed {
		if !filepath.IsAbs(path) || filepath.Dir(path) != f.dir {
			t.Errorf("Prune reported %q, want the full path of a file in the folder", path)
		}
	}
	want := bases(slices.Concat(coder[3:], chat, []string{other}))
	if got := f.files(); !slices.Equal(got, want) {
		t.Errorf("the folder holds %q, want %q", got, want)
	}

	// A second run finds nothing to do.
	if removed, err := Prune(f.dir, 2, 0); err != nil || len(removed) != 0 {
		t.Errorf("second Prune = %q, %v; want nothing removed", removed, err)
	}
}

func TestPruneKeepsTheTotalSizeUnderTheLimit(t *testing.T) {
	tests := []struct {
		name string
		keep int
		max  int64
		// wantGone holds the indexes of the logs that Prune removes. The
		// logs are listed in the test body, oldest first.
		wantGone []int
	}{
		// 600 bytes in all.
		{"the limit is not reached", 0, 600, nil},
		{"one byte too much", 0, 599, []int{0}},
		{"the oldest logs go first, whatever their name", 0, 350, []int{0, 1, 2}},
		// The newest log of each name stays, also over the limit.
		{"a limit that cannot be met", 0, 1, []int{0, 1, 2, 4}},
		{"no limit", 0, 0, nil},
		{"a negative limit is no limit", -1, -1, nil},
		{"the count is applied before the size", 1, 250, []int{0, 1, 2, 4}},
		{"the count alone is enough", 2, 450, []int{0, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newLogFolder(t)
			logs := []string{
				f.add("coder", logDay(1, 0), 100), // 0
				f.add("chat", logDay(2, 0), 100),  // 1
				f.add("coder", logDay(3, 0), 100), // 2
				f.add("chat", logDay(4, 0), 100),  // 3, the newest of its name
				f.add("coder", logDay(5, 0), 100), // 4
				f.add("coder", logDay(6, 0), 100), // 5, the newest of its name
			}
			var want []string
			for _, i := range tt.wantGone {
				want = append(want, logs[i])
			}

			removed, err := Prune(f.dir, tt.keep, tt.max)
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			if got, want := bases(removed), bases(want); !slices.Equal(got, want) {
				t.Errorf("Prune removed %q, want %q", got, want)
			}
			for i, path := range logs {
				_, err := os.Stat(path)
				if gone := errors.Is(err, fs.ErrNotExist); gone != slices.Contains(tt.wantGone, i) {
					t.Errorf("log %d (%s): gone = %v, want %v", i, filepath.Base(path), gone, !gone)
				}
			}
		})
	}
}

func TestPruneNeverTouchesAFileItDoesNotRecognise(t *testing.T) {
	f := newLogFolder(t)
	old := f.add("coder", logDay(1, 0), 500)
	newest := f.add("coder", logDay(2, 0), 500)

	// Files with other names, also when they look much like a log.
	strangers := []string{
		f.addFile("notes.txt", 5000),
		f.addFile("coder.log", 5000),
		f.addFile("coder-20261218T010000.000Z.log.bak", 5000),
		f.addFile("coder-20261218T010000Z.log", 5000),
		f.addFile("state.json", 5000),
	}
	// A folder with the name of a log, and a log inside a folder.
	folder := filepath.Join(f.dir, LogName("coder", logDay(0, 1)))
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(folder, LogName("coder", logDay(0, 2)))
	if err := os.WriteFile(inner, []byte(strings.Repeat("x", 5000)), 0o600); err != nil {
		t.Fatal(err)
	}
	// A link with the name of a log. Not every system lets a test make one.
	target := filepath.Join(t.TempDir(), "target.txt")
	if err := os.WriteFile(target, []byte("the target of the link"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.dir, LogName("coder", logDay(0, 3)))
	linked := os.Symlink(target, link) == nil

	// The strictest limits there are.
	removed, err := Prune(f.dir, 1, 1)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if got, want := bases(removed), bases([]string{old}); !slices.Equal(got, want) {
		t.Errorf("Prune removed %q, want only %q", got, want)
	}
	for _, path := range append(strangers, newest, folder, inner, target) {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s is gone after Prune: %v", filepath.Base(path), err)
		}
	}
	if linked {
		if _, err := os.Lstat(link); err != nil {
			t.Errorf("the link is gone after Prune: %v", err)
		}
	}
}

func TestPruneOfAFolderThatDoesNotExist(t *testing.T) {
	removed, err := Prune(filepath.Join(t.TempDir(), "no-such-folder"), 1, 1)
	if err != nil || len(removed) != 0 {
		t.Errorf("Prune = %q, %v; want nothing and no error", removed, err)
	}
}

func TestPruneReportsAFolderItCannotRead(t *testing.T) {
	// A file where the folder should be.
	path := filepath.Join(t.TempDir(), "logs")
	if err := os.WriteFile(path, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prune(path, 1, 1); err == nil {
		t.Error("Prune returned no error for a path that is not a folder")
	}
}

func TestPruneGoesOnWhenAFileCannotBeRemoved(t *testing.T) {
	f := newLogFolder(t)
	logs := []string{
		f.add("coder", logDay(1, 0), 100),
		f.add("coder", logDay(2, 0), 100),
		f.add("coder", logDay(3, 0), 100),
		f.add("coder", logDay(4, 0), 100),
	}
	// The system refuses to remove the second log, as Windows does while a
	// process holds the file open.
	busy := logs[1]
	inUse := errors.New("the file is in use")
	var tried []string
	remove := func(path string) error {
		tried = append(tried, path)
		if path == busy {
			return &fs.PathError{Op: "remove", Path: path, Err: inUse}
		}
		return os.Remove(path)
	}

	removed, err := prune(f.dir, 1, 0, remove)
	if !errors.Is(err, inUse) {
		t.Errorf("prune: error = %v, want it to wrap %q", err, inUse)
	}
	if err != nil && !strings.Contains(err.Error(), filepath.Base(busy)) {
		t.Errorf("the error does not name the file: %v", err)
	}
	if got, want := bases(removed), bases([]string{logs[0], logs[2]}); !slices.Equal(got, want) {
		t.Errorf("prune removed %q, want %q", got, want)
	}
	if got, want := bases(tried), bases(logs[:3]); !slices.Equal(got, want) {
		t.Errorf("prune tried to remove %q, want %q", got, want)
	}
	if got, want := f.files(), bases([]string{busy, logs[3]}); !slices.Equal(got, want) {
		t.Errorf("the folder holds %q, want %q", got, want)
	}

	// The next run removes the file.
	removed, err = Prune(f.dir, 1, 0)
	if err != nil {
		t.Fatalf("second Prune: %v", err)
	}
	if got, want := bases(removed), bases([]string{busy}); !slices.Equal(got, want) {
		t.Errorf("second Prune removed %q, want %q", got, want)
	}
}

// A log that could not be removed still takes its space, so the size limit
// counts it.
func TestPruneCountsAFileItCouldNotRemove(t *testing.T) {
	f := newLogFolder(t)
	logs := []string{
		f.add("coder", logDay(1, 0), 100),
		f.add("coder", logDay(2, 0), 100),
		f.add("coder", logDay(3, 0), 100),
		f.add("coder", logDay(4, 0), 100),
	}
	busy := logs[0]
	remove := func(path string) error {
		if path == busy {
			return &fs.PathError{Op: "remove", Path: path, Err: errors.New("the file is in use")}
		}
		return os.Remove(path)
	}

	// Room for two logs. The oldest one stays, so two others must go.
	removed, err := prune(f.dir, 0, 250, remove)
	if err == nil {
		t.Error("prune returned no error although a file could not be removed")
	}
	if got, want := bases(removed), bases([]string{logs[1], logs[2]}); !slices.Equal(got, want) {
		t.Errorf("prune removed %q, want %q", got, want)
	}
}

func TestPruneIgnoresALogThatIsGoneAlready(t *testing.T) {
	f := newLogFolder(t)
	old := f.add("coder", logDay(1, 0), 100)
	f.add("coder", logDay(2, 0), 100)
	// Another run of Prune removed the file between the listing and the
	// removal.
	remove := func(path string) error {
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Remove(path)
	}

	removed, err := prune(f.dir, 1, 0, remove)
	if err != nil {
		t.Errorf("prune: %v", err)
	}
	if got, want := bases(removed), bases([]string{old}); !slices.Equal(got, want) {
		t.Errorf("prune removed %q, want %q", got, want)
	}
}
