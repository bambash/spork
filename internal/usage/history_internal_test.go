package usage

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestClearNamesEveryFileThatStays proves that a clear removes the days that it
// can, and names each day that stays in order. The first two days are held, so
// the error holds two names and the third day is gone. The error holds no path
// of the folder. Its text, which the request log writes, names the first file
// and one cause.
func TestClearNamesEveryFileThatStays(t *testing.T) {
	dir := t.TempDir()
	days := []string{"2031-03-02", "2031-03-03", "2031-03-04"}
	for _, day := range days {
		if err := os.WriteFile(filepath.Join(dir, filePrefix+day+fileSuffix), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, err := New(Options{Dir: dir, Enabled: true, Now: time.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]bool{
		filepath.Join(dir, filePrefix+days[0]+fileSuffix): true,
		filepath.Join(dir, filePrefix+days[1]+fileSuffix): true,
	}
	r.remove = func(path string) error {
		if held[path] {
			return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
		}
		return os.Remove(path)
	}

	err = r.Clear()
	var kept *NotClearedError
	if !errors.As(err, &kept) {
		t.Fatalf("Clear = %v, want a *NotClearedError", err)
	}
	want := []string{
		filepath.Join(filepath.Base(dir), filePrefix+days[0]+fileSuffix),
		filepath.Join(filepath.Base(dir), filePrefix+days[1]+fileSuffix),
	}
	if !slices.Equal(kept.KeptFiles(), want) {
		t.Errorf("KeptFiles = %q, want %q", kept.KeptFiles(), want)
	}
	if strings.Contains(err.Error(), dir) {
		t.Errorf("the error holds the folder: %v", err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("errors.Is does not find the cause: %v", err)
	}
	text := err.Error()
	if !strings.Contains(text, "2 files stay") || !strings.Contains(text, filePrefix+days[0]+fileSuffix) {
		t.Errorf("the error = %q, want the number of files and the first file", text)
	}
	if strings.Contains(text, days[1]) {
		t.Errorf("the error = %q, want it to name the first file only", text)
	}
	if n := strings.Count(text, fs.ErrPermission.Error()); n != 1 {
		t.Errorf("the error = %q, holds the cause %d times, want 1", text, n)
	}
	if _, err := os.Stat(filepath.Join(dir, filePrefix+days[2]+fileSuffix)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the third day stat = %v, want it gone", err)
	}
}

// TestClearOfAFolderThatCannotBeListed proves that a clear whose folder cannot
// be listed empties the request log, deletes no file, and returns a
// *NotClearedError with an empty list of files and no path.
func TestClearOfAFolderThatCannotBeListed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-folder")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, filePrefix+"2031-03-04"+fileSuffix)
	if err := os.WriteFile(file, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := New(Options{Dir: dir, Enabled: true, Now: time.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	r.Add(Record{Time: time.Now(), Model: "tern-9b", Route: "/v1/chat/completions", Status: 200})
	r.readDir = func(name string) ([]os.DirEntry, error) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}

	err = r.Clear()
	var kept *NotClearedError
	if !errors.As(err, &kept) {
		t.Fatalf("Clear = %v, want a *NotClearedError", err)
	}
	if files := kept.KeptFiles(); files == nil || len(files) != 0 {
		t.Errorf("KeptFiles = %#v, want an empty list that is not nil", files)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("errors.Is does not find the cause: %v", err)
	}
	if text := err.Error(); strings.Contains(text, "private-folder") || !strings.Contains(text, "no file was deleted") {
		t.Errorf("the error = %q, want no folder, and that no file was deleted", text)
	}
	if got := r.Requests().Requests; len(got) != 0 {
		t.Errorf("the request log holds %d requests after the clear, want 0", len(got))
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the day file stat = %v, want the file kept", err)
	}
}

// TestRemoveOfAnOldDayLogsNoPath proves that the warning of a write names the
// file of an old day that could not be removed, and holds no folder.
func TestRemoveOfAnOldDayLogsNoPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private-folder")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var lines bytes.Buffer
	now := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	r, err := New(Options{Dir: dir, Enabled: true, Now: func() time.Time { return now }, Logger: slog.New(slog.NewTextHandler(&lines, nil))})
	if err != nil {
		t.Fatal(err)
	}
	// The file comes after the start, so the removal at the start does not take it.
	old := filePrefix + "2030-01-02" + fileSuffix
	if err := os.WriteFile(filepath.Join(dir, old), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.remove = func(path string) error {
		return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
	}

	now = now.Add(2 * flushEvery)
	r.Add(Record{Time: now, Model: "tern-9b", Route: "/v1/chat/completions", Status: 200})
	text := lines.String()
	if !strings.Contains(text, "the usage history could not be written") || !strings.Contains(text, old) {
		t.Fatalf("the log = %q, want a warning that names %s", text, old)
	}
	if strings.Contains(text, "private-folder") {
		t.Errorf("the log holds the folder: %q", text)
	}
}

// TestRestartAfterAPartialClearShowsTheSameDays proves that a day which a clear
// could not delete shows the same hours after a restart as before it, and that
// the deleted day does not come back.
func TestRestartAfterAPartialClearShowsTheSameDays(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2031, 3, 4, 5, 0, 0, 0, time.UTC)
	build := func() *Recorder {
		t.Helper()
		r, err := New(Options{Dir: dir, Enabled: true, Now: func() time.Time { return now }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := build()
	first.Add(Record{Time: now.Add(-24 * time.Hour), Model: "tern-9b", Route: "/v1/chat/completions", Status: 200, TokensKnown: true, PromptTokens: 3, OutputTokens: 5})
	first.Add(Record{Time: now, Model: "heron-4b", Route: "/v1/chat/completions", Status: 200, TokensKnown: true, PromptTokens: 7, OutputTokens: 11})
	if err := first.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	second := build()
	held := filepath.Join(dir, filePrefix+"2031-03-03"+fileSuffix)
	second.remove = func(path string) error {
		if path == held {
			return &fs.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
		}
		return os.Remove(path)
	}
	var kept *NotClearedError
	if err := second.Clear(); !errors.As(err, &kept) {
		t.Fatalf("Clear = %v, want a *NotClearedError", err)
	}
	from, to := now.Add(-48*time.Hour), now.Add(time.Hour)
	before, err := second.History(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Hours) != 1 || before.Hours[0].Model != "tern-9b" || before.Hours[0].Requests != 1 {
		t.Fatalf("the hours after the clear = %+v, want the one hour of the day that stays", before.Hours)
	}

	after, err := build().History(from, to)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Hours, before.Hours) {
		t.Errorf("the hours after the restart = %+v, want %+v", after.Hours, before.Hours)
	}
	if !reflect.DeepEqual(after.Keys, before.Keys) {
		t.Errorf("the keys after the restart = %+v, want %+v", after.Keys, before.Keys)
	}
}

// TestAddRowAddsEveryField proves that addRow adds each count of a row. A count
// that addRow leaves out keeps its old value, and the test fails. It fills each
// count of the source with its index and each count of the destination with
// 100, so a missed field is visible.
func TestAddRowAddsEveryField(t *testing.T) {
	var src, dst apitypes.UsageHour
	sv, dv := reflect.ValueOf(&src).Elem(), reflect.ValueOf(&dst).Elem()
	var counts []int
	for i := range sv.NumField() {
		switch sv.Field(i).Kind() {
		case reflect.Int64:
			sv.Field(i).SetInt(int64(i + 1))
			dv.Field(i).SetInt(100)
			counts = append(counts, i)
		case reflect.Float64:
			sv.Field(i).SetFloat(float64(i + 1))
			dv.Field(i).SetFloat(100)
			counts = append(counts, i)
		}
	}
	addRow(&dst, src)
	for _, i := range counts {
		name := sv.Type().Field(i).Name
		switch dv.Field(i).Kind() {
		case reflect.Int64:
			if got, want := dv.Field(i).Int(), int64(100+i+1); got != want {
				t.Errorf("%s = %d, want %d", name, got, want)
			}
		case reflect.Float64:
			if got, want := dv.Field(i).Float(), float64(100+i+1); got != want {
				t.Errorf("%s = %v, want %v", name, got, want)
			}
		}
	}
	if len(counts) < 10 {
		t.Fatalf("the test found %d counts in UsageHour, want at least 10", len(counts))
	}
}

// TestKeyTotalsCopyEveryCount proves that keyTotals copies each count of a row,
// so that a count that is left out fails here.
func TestKeyTotalsCopyEveryCount(t *testing.T) {
	var sum apitypes.UsageHour
	v := reflect.ValueOf(&sum).Elem()
	counts := 0
	for i := range v.NumField() {
		switch f := v.Field(i); f.Kind() {
		case reflect.Int64:
			f.SetInt(int64(100 + i))
			counts++
		case reflect.Float64:
			f.SetFloat(float64(100 + i))
			counts++
		}
	}
	if counts < 10 {
		t.Fatalf("the row has %d counts, want at least 10", counts)
	}
	got := reflect.ValueOf(keyTotals(keyRef{id: "a1a1a1a1a1a1", recorded: true}, sum))
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		want := v.Field(i)
		switch want.Kind() {
		case reflect.Int64, reflect.Float64:
		default:
			continue
		}
		g := got.FieldByName(name)
		if !g.IsValid() {
			t.Errorf("UsageKeyTotals has no field %s", name)
			continue
		}
		if g.Interface() != want.Interface() {
			t.Errorf("%s = %v, want %v", name, g.Interface(), want.Interface())
		}
	}
}
