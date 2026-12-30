package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"math"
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

// day is the totals of one day, by model, hour and key.
type day struct {
	rows map[rowKey]*savedRow
	// dirty says that the totals changed since the file was written.
	dirty bool
	// file is the history file of the day. A damaged file is replaced by the
	// next write, as the totals of a day cannot be kept aside.
	file *store.File
}

// savedRow is one line of a history file: the totals of one model and one key
// in one hour.
type savedRow struct {
	apitypes.UsageHour
	// KeyID is the ID of the key, and empty for the requests without a key. It
	// is null in a line of an earlier version, which kept no key.
	KeyID *string `json:"key_id"`
}

// ref returns the key of the row.
func (r savedRow) ref() keyRef {
	if r.KeyID == nil {
		return keyRef{}
	}
	return keyRef{id: *r.KeyID, recorded: true}
}

// keyRef names a key in a map. recorded is false for a row of an earlier
// version, whose key is not known. It is true with an empty ID for a request
// without a key.
type keyRef struct {
	id       string
	recorded bool
}

// wire returns the ID as the file and the API write it.
func (k keyRef) wire() *string {
	if !k.recorded {
		return nil
	}
	return ptr(k.id)
}

// compareRefs orders the requests without a key first, then the keys by ID,
// then the requests whose key is not recorded.
func compareRefs(a, b keyRef) int {
	if a.recorded != b.recorded {
		if a.recorded {
			return -1
		}
		return 1
	}
	return strings.Compare(a.id, b.id)
}

// hourKey names one row of the answer: the start of the hour as Unix seconds,
// and the model.
type hourKey struct {
	hour  int64
	model string
}

// rowKey names one saved row: the hour, the model and the key.
type rowKey struct {
	hourKey
	key keyRef
}

// sorted returns the rows, oldest first, then by model, then by key.
func (d *day) sorted() []savedRow {
	out := make([]savedRow, 0, len(d.rows))
	for _, row := range d.rows {
		out = append(out, *row)
	}
	slices.SortFunc(out, func(a, b savedRow) int {
		if c := a.Hour.Compare(b.Hour); c != 0 {
			return c
		}
		if c := strings.Compare(a.Model, b.Model); c != 0 {
			return c
		}
		return compareRefs(a.ref(), b.ref())
	})
	return out
}

// join adds the rows of the file to the rows in memory. It runs under the lock
// of the file, and the caller holds the lock of the recorder. A row of the
// file is added once: the file counts as read after this, so no second read
// adds it again. A file that does not decode returns its error, and the rows
// stay.
func (d *day) join(data []byte) error {
	rows, err := parseDay(data)
	if err != nil {
		return err
	}
	for _, row := range rows {
		key := rowKey{hourKey{row.Hour.Unix(), row.Model}, row.ref()}
		if dst, ok := d.rows[key]; ok {
			addRow(&dst.UsageHour, row.UsageHour)
			continue
		}
		d.rows[key] = &row
	}
	if len(rows) > 0 {
		d.dirty = true
	}
	return nil
}

// addRow adds the counts of src to dst. The hour and the model are the same in
// both rows, so they are left as they are.
func addRow(dst *apitypes.UsageHour, src apitypes.UsageHour) {
	dst.Requests = addSat(dst.Requests, src.Requests)
	dst.Errors = addSat(dst.Errors, src.Errors)
	dst.PromptTokens = addSat(dst.PromptTokens, src.PromptTokens)
	dst.CachedTokens = addSat(dst.CachedTokens, src.CachedTokens)
	dst.OutputTokens = addSat(dst.OutputTokens, src.OutputTokens)
	dst.UncountedRequests = addSat(dst.UncountedRequests, src.UncountedRequests)
	dst.DecodeRequests = addSat(dst.DecodeRequests, src.DecodeRequests)
	dst.DecodeTokens = addSat(dst.DecodeTokens, src.DecodeTokens)
	dst.Seconds += src.Seconds
	dst.DecodeSeconds += src.DecodeSeconds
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
	ref := keyRef{id: rec.KeyID, recorded: true}
	key := rowKey{hourKey{hour.Unix(), rec.Model}, ref}
	row := d.rows[key]
	if row == nil {
		row = &savedRow{UsageHour: apitypes.UsageHour{Hour: hour, Model: rec.Model}, KeyID: ref.wire()}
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

// dayLocked returns the totals of a day. On the first use it makes one try to
// read the file of the day, without a wait, so that new requests add to the
// rows of the file. The caller holds r.mu.
func (r *Recorder) dayLocked(name string) *day {
	if d, ok := r.days[name]; ok {
		return d
	}
	d := &day{
		rows: map[rowKey]*savedRow{},
		file: r.dayFile(name),
	}
	r.days[name] = d
	r.settleDayLocked(d, true)
	return d
}

// dayFile returns the file of a day, read through the read seam of the recorder.
func (r *Recorder) dayFile(name string) *store.File {
	return store.NewFile(r.path(name), store.FileOptions{Damaged: store.ReplaceDamaged, Now: r.now, ReadFile: r.readFile})
}

// settleDayLocked tries to read the file of a day that was not read, without a
// wait. When the read settles, the rows of the file join the rows in memory. The
// first try logs a file that was not read; a later try logs only a read that
// succeeds, so the log has one line for each change of state. It returns at
// once when the file is read, and when the last try is less than a second ago.
// The caller holds r.mu.
func (r *Recorder) settleDayLocked(d *day, first bool) {
	if d.file.Unread() == nil {
		return
	}
	settled, err := d.file.Retry(d.join)
	if !settled {
		if first {
			logRead(r.log, d.file, err, false)
		}
		return
	}
	logRead(r.log, d.file, err, !first)
}

// flushLocked writes the file of each day that changed, forgets the days
// before today that have no change to write, and removes the files of the days
// before the retention. A day whose file is not read keeps its totals in
// memory, and it is tried again at the next flush. The caller holds r.mu.
func (r *Recorder) flushLocked(now time.Time) error {
	var errs []error
	today := now.UTC().Format(dayLayout)
	for name, d := range r.days {
		r.settleDayLocked(d, false)
		if d.dirty {
			if err := writeDay(d.file, d); err != nil {
				// A file that was not read keeps its totals in memory, and the
				// warning came at the read: no error is logged each minute.
				if !unreadErr(err) {
					errs = append(errs, err)
				}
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

// unreadErr reports whether err says that a file exists and was not read.
func unreadErr(err error) bool {
	var unread *store.NotReadError
	return errors.As(err, &unread)
}

// keptFrom is the first day that the retention keeps, at midnight UTC.
func (r *Recorder) keptFrom(now time.Time) time.Time {
	y, m, d := now.UTC().AddDate(0, 0, -r.retention).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// pruneLocked removes the files and the totals of the days before the
// retention.
func (r *Recorder) pruneLocked(now time.Time) error {
	cutoff := r.keptFrom(now).Format(dayLayout)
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
		if err := r.remove(r.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			// The error of the system holds the full path. The name of the file says which day stays.
			errs = append(errs, fmt.Errorf("remove old usage history %s: %w", filePrefix+name+fileSuffix, store.Cause(err)))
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
	entries, err := r.readDir(r.dir)
	if err != nil {
		return nil, fmt.Errorf("list the usage history: %w", store.Cause(err))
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

// readDay reads the rows of a history file that is not in memory, with one try
// and no wait. A file that is gone has no rows. A file that cannot be read is a
// *store.NotReadError. A damaged file is an error, and it stays as it is.
func (r *Recorder) readDay(name string) ([]savedRow, error) {
	var rows []savedRow
	_, err := r.dayFile(name).Retry(func(data []byte) (err error) {
		rows, err = parseDay(data)
		return err
	})
	switch {
	case err == nil:
		return rows, nil
	case unreadErr(err):
		return nil, err
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	}
	return nil, fmt.Errorf("read the usage history: %w", err)
}

// parseDay decodes the lines of a history file. It holds no name of the file.
func parseDay(data []byte) ([]savedRow, error) {
	var rows []savedRow
	for line := range bytes.Lines(data) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var row savedRow
		if err := json.Unmarshal(line, &row); err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// writeDay writes the file of a day whole, in one step. A file that was not
// read is not written, and its error is a *store.NotReadError.
func writeDay(file *store.File, d *day) error {
	var buf bytes.Buffer
	for _, row := range d.sorted() {
		line, err := json.Marshal(row)
		if err != nil {
			return fmt.Errorf("encode the usage history: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	err := file.Save(func(path string) error { return store.WriteFileAtomic(path, buf.Bytes(), 0o600) })
	if err != nil {
		return fmt.Errorf("write the usage history: %w", err)
	}
	return nil
}

// History returns the totals of each model in each hour from the hour of
// from up to to, oldest first, and the totals of each key over that span. With
// the history off it has no hours and no keys. A day in memory whose file is
// not read is an error: a sum without that file looks like a loss.
func (r *Recorder) History(from, to time.Time) (apitypes.UsageHistoryResponse, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := apitypes.UsageHistoryResponse{
		Enabled:       r.enabled,
		RetentionDays: r.retention,
		Hours:         []apitypes.UsageHour{},
		Keys:          []apitypes.UsageKeyTotals{},
	}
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
	lower := from.UTC().Truncate(time.Hour)
	// A day before the retention can still have its file until the next write.
	if kept := r.keptFrom(r.now()); lower.Before(kept) {
		lower = kept
	}
	first, last := lower.Format(dayLayout), to.UTC().Format(dayLayout)
	hours := map[hourKey]*apitypes.UsageHour{}
	keys := map[keyRef]*apitypes.UsageHour{}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || name < first || name > last {
			continue
		}
		seen[name] = true
		var rows []savedRow
		if d, ok := r.days[name]; ok {
			r.settleDayLocked(d, false)
			if err := d.file.Unread(); err != nil {
				return out, err
			}
			rows = d.sorted()
		} else if rows, err = r.readDay(name); err != nil {
			return out, err
		}
		for _, row := range rows {
			if row.Hour.Before(lower) || !row.Hour.Before(to) {
				continue
			}
			addTo(hours, hourKey{row.Hour.Unix(), row.Model}, row.UsageHour)
			addTo(keys, row.ref(), row.UsageHour)
		}
	}
	for _, sum := range hours {
		out.Hours = append(out.Hours, *sum)
	}
	sortHours(out.Hours)
	for _, ref := range slices.SortedFunc(maps.Keys(keys), compareRefs) {
		out.Keys = append(out.Keys, keyTotals(ref, *keys[ref]))
	}
	return out, nil
}

// addTo adds a row to the sum under its key.
func addTo[K comparable](sums map[K]*apitypes.UsageHour, key K, row apitypes.UsageHour) {
	if sum, ok := sums[key]; ok {
		addRow(sum, row)
		return
	}
	sums[key] = &row
}

// keyTotals returns the totals of one key. The hour and the model of a sum by
// key mean nothing, so they are not copied.
func keyTotals(ref keyRef, sum apitypes.UsageHour) apitypes.UsageKeyTotals {
	return apitypes.UsageKeyTotals{
		KeyID:             ref.wire(),
		Requests:          sum.Requests,
		Errors:            sum.Errors,
		PromptTokens:      sum.PromptTokens,
		CachedTokens:      sum.CachedTokens,
		OutputTokens:      sum.OutputTokens,
		Seconds:           sum.Seconds,
		UncountedRequests: sum.UncountedRequests,
		DecodeRequests:    sum.DecodeRequests,
		DecodeTokens:      sum.DecodeTokens,
		DecodeSeconds:     sum.DecodeSeconds,
	}
}

// NotClearedError says that a clear did not delete every day of the history.
// The request log is empty. Files names each file that stays, as a name in
// the home folder such as history\usage-2031-03-04.jsonl, and every other day
// is gone. Files is empty when the folder of the history could not be listed:
// then no file was deleted, and the days that stay are not known. Err holds no
// path.
type NotClearedError struct {
	Files []string
	Err   error
}

// Error names the number of files that stay, the first file and its cause.
// The other files have a cause each, often the same one, so the line of the
// request log names one.
func (e *NotClearedError) Error() string {
	cause := e.Err
	var joined interface{ Unwrap() []error }
	if errors.As(e.Err, &joined) && len(joined.Unwrap()) > 0 {
		cause = joined.Unwrap()[0]
	}
	switch len(e.Files) {
	case 0:
		return fmt.Sprintf("clear the usage history: no file was deleted: %v", cause)
	case 1:
		return fmt.Sprintf("clear the usage history: the file %s stays: %v", e.Files[0], cause)
	default:
		return fmt.Sprintf("clear the usage history: %d files stay, the first is %s: %v", len(e.Files), e.Files[0], cause)
	}
}

// Unwrap returns the cause of the files that stay.
func (e *NotClearedError) Unwrap() error { return e.Err }

// KeptFiles returns the names of the files that stay, in the order of the
// days. The list is empty, and not nil, when the folder could not be listed.
func (e *NotClearedError) KeptFiles() []string {
	if e.Files == nil {
		return []string{}
	}
	return e.Files
}

// Clear empties the request log and removes every history file, also a day that
// was not read: the person asked to delete the history. A file that the system
// does not let go stays. Clear still removes the other files, and then it returns
// a *NotClearedError that names each file that stays. When the folder cannot be
// listed, the request log and the totals in memory are empty, no file is
// deleted, and the *NotClearedError names no file. It works with the history
// off too, for files that an earlier start left.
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
		return &NotClearedError{Err: err}
	}
	var kept []string
	var causes []error
	for _, name := range names {
		err := r.remove(r.path(name))
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			continue
		}
		kept = append(kept, filepath.Join(filepath.Base(r.dir), filePrefix+name+fileSuffix))
		causes = append(causes, store.Cause(err))
	}
	if len(kept) > 0 {
		return &NotClearedError{Files: kept, Err: errors.Join(causes...)}
	}
	return nil
}

// logRead writes the line of a read of a history file: a warning when the file
// was not read or was damaged, and an information line when a later read
// succeeded. A file that does not exist writes nothing.
func logRead(log *slog.Logger, file *store.File, err error, again bool) {
	var unread *store.NotReadError
	var damaged *store.DamagedError
	switch {
	case errors.As(err, &unread):
		log.Warn("the usage history file cannot be read, so Spork changes nothing in the file until it can",
			"file", file.Name(), "error", unread.Err.Error())
	case errors.As(err, &damaged):
		log.Warn("the usage history file is damaged, so the next write replaces it",
			"file", file.Name(), "error", damaged.Err.Error())
	case err == nil && again:
		log.Info("the usage history file can be read now", "file", file.Name())
	}
}
