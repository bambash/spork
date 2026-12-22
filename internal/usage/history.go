package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// The name of a history file is filePrefix, the day in dayLayout, and
// fileSuffix.
const (
	filePrefix = "usage-"
	fileSuffix = ".jsonl"
	dayLayout  = "2006-01-02"
)

// day is the totals of one day, by model and hour.
type day struct {
	rows map[rowKey]*apitypes.UsageHour
	// dirty says that the totals changed since the file was written.
	dirty bool
}

// rowKey names one row: the start of the hour as Unix seconds, and the
// model.
type rowKey struct {
	hour  int64
	model string
}

// sorted returns the rows, oldest first and by model within an hour.
func (d *day) sorted() []apitypes.UsageHour {
	out := make([]apitypes.UsageHour, 0, len(d.rows))
	for _, row := range d.rows {
		out = append(out, *row)
	}
	sortHours(out)
	return out
}

func sortHours(hours []apitypes.UsageHour) {
	slices.SortFunc(hours, func(a, b apitypes.UsageHour) int {
		if c := a.Hour.Compare(b.Hour); c != 0 {
			return c
		}
		return strings.Compare(a.Model, b.Model)
	})
}

// path returns the file of a day.
func (r *Recorder) path(name string) string {
	return filepath.Join(r.dir, filePrefix+name+fileSuffix)
}

// addSat returns a + b, or math.MaxInt64 when the sum would be larger. A
// total never wraps around to a negative number.
func addSat(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// addHourLocked adds a request to the totals of its model and hour, in UTC.
func (r *Recorder) addHourLocked(rec Record) {
	at := rec.Time.UTC()
	d := r.dayLocked(at.Format(dayLayout))
	hour := at.Truncate(time.Hour)
	key := rowKey{hour.Unix(), rec.Model}
	row := d.rows[key]
	if row == nil {
		row = &apitypes.UsageHour{Hour: hour, Model: rec.Model}
		d.rows[key] = row
	}
	row.Requests = addSat(row.Requests, 1)
	if rec.Status >= 400 {
		row.Errors = addSat(row.Errors, 1)
	}
	if rec.TokensKnown {
		row.PromptTokens = addSat(row.PromptTokens, rec.PromptTokens)
		row.CachedTokens = addSat(row.CachedTokens, rec.CachedTokens)
		row.OutputTokens = addSat(row.OutputTokens, rec.OutputTokens)
	} else if rec.Status < 400 && rec.Route != CountTokensRoute {
		// A count of tokens answers with its count and no usage object. It is
		// not a reply that lacks counts.
		row.UncountedRequests = addSat(row.UncountedRequests, 1)
	}
	if tokens, seconds, ok := rec.decode(); ok {
		row.DecodeRequests = addSat(row.DecodeRequests, 1)
		row.DecodeTokens = addSat(row.DecodeTokens, tokens)
		row.DecodeSeconds += seconds
	}
	row.Seconds += rec.Total.Seconds()
	d.dirty = true
}

// dayLocked returns the totals of a day. On the first use it reads them
// from the file of the day, so that new requests add to them.
func (r *Recorder) dayLocked(name string) *day {
	if d, ok := r.days[name]; ok {
		return d
	}
	d := &day{rows: map[rowKey]*apitypes.UsageHour{}}
	rows, err := readDay(r.path(name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.log.Warn("a usage history file could not be read, so its day starts again from zero", "error", err)
	}
	for _, row := range rows {
		// Each iteration has its own row, so the pointer is safe.
		d.rows[rowKey{row.Hour.Unix(), row.Model}] = &row
	}
	r.days[name] = d
	return d
}

// flushLocked writes the file of each day that changed, forgets the days
// before today, and removes the files of the days before the retention.
func (r *Recorder) flushLocked(now time.Time) error {
	var errs []error
	today := now.UTC().Format(dayLayout)
	for name, d := range r.days {
		if d.dirty {
			if err := writeDay(r.path(name), d); err != nil {
				errs = append(errs, err)
				continue
			}
			d.dirty = false
		}
		if name != today {
			delete(r.days, name)
		}
	}
	if err := r.pruneLocked(now); err != nil {
		errs = append(errs, err)
	}
	r.flushed = now
	return errors.Join(errs...)
}

// pruneLocked removes the files and the totals of the days before the
// retention.
func (r *Recorder) pruneLocked(now time.Time) error {
	cutoff := now.UTC().AddDate(0, 0, -r.retention).Format(dayLayout)
	for name := range r.days {
		if name < cutoff {
			delete(r.days, name)
		}
	}
	names, err := r.dayNames()
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		if name >= cutoff {
			continue
		}
		if err := os.Remove(r.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove old usage history: %w", err))
		}
	}
	return errors.Join(errs...)
}

// dayNames returns the days that have a history file, oldest first. Other
// files in the folder do not count.
func (r *Recorder) dayNames() ([]string, error) {
	if r.dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return nil, fmt.Errorf("list the usage history: %w", err)
	}
	var names []string
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), filePrefix)
		if !ok || entry.IsDir() {
			continue
		}
		if name, ok = strings.CutSuffix(name, fileSuffix); !ok {
			continue
		}
		if _, err := time.Parse(dayLayout, name); err != nil {
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

// readDay reads the rows of a history file.
func readDay(path string) ([]apitypes.UsageHour, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the usage history: %w", err)
	}
	var rows []apitypes.UsageHour
	for line := range bytes.Lines(data) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var row apitypes.UsageHour
		if err := json.Unmarshal(line, &row); err != nil {
			return nil, fmt.Errorf("read the usage history %s: %w", filepath.Base(path), err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// writeDay writes the file of a day whole, in one step.
func writeDay(path string, d *day) error {
	var buf bytes.Buffer
	for _, row := range d.sorted() {
		line, err := json.Marshal(row)
		if err != nil {
			return fmt.Errorf("encode the usage history: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := store.WriteFileAtomic(path, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write the usage history %s: %w", filepath.Base(path), err)
	}
	return nil
}

// History returns the totals of each model in each hour from the hour of
// from up to to, oldest first. With the history off it has no hours.
func (r *Recorder) History(from, to time.Time) (apitypes.UsageHistoryResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := apitypes.UsageHistoryResponse{Enabled: r.enabled, RetentionDays: r.retention, Hours: []apitypes.UsageHour{}}
	if !r.enabled {
		return out, nil
	}
	names, err := r.dayNames()
	if err != nil {
		return out, err
	}
	for name := range r.days {
		names = append(names, name)
	}
	first, last := from.UTC().Format(dayLayout), to.UTC().Format(dayLayout)
	lower := from.UTC().Truncate(time.Hour)
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || name < first || name > last {
			continue
		}
		seen[name] = true
		var rows []apitypes.UsageHour
		if d, ok := r.days[name]; ok {
			rows = d.sorted()
		} else if rows, err = readDay(r.path(name)); err != nil {
			return out, err
		}
		for _, row := range rows {
			if !row.Hour.Before(lower) && row.Hour.Before(to) {
				out.Hours = append(out.Hours, row)
			}
		}
	}
	sortHours(out.Hours)
	return out, nil
}

// Clear empties the request log and removes every history file. It works
// with the history off too, for files that an earlier start left.
func (r *Recorder) Clear() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ring = make([]Record, len(r.ring))
	r.next, r.count = 0, 0
	r.days = map[string]*day{}
	names, err := r.dayNames()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var errs []error
	for _, name := range names {
		if err := os.Remove(r.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("clear the usage history: %w", err))
		}
	}
	return errors.Join(errs...)
}
