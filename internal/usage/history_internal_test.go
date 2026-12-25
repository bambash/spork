package usage

import (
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
// of the folder.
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
	if _, err := os.Stat(filepath.Join(dir, filePrefix+days[2]+fileSuffix)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the third day stat = %v, want it gone", err)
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
