package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// usageAPI is what the usage commands ask of the daemon. It only reads.
type usageAPI interface {
	UsageHistory(ctx context.Context, from, to time.Time) (apitypes.UsageHistoryResponse, error)
	UsageRequests(ctx context.Context) (apitypes.UsageRequestsResponse, error)
	GatewayKeys(ctx context.Context) ([]apitypes.GatewayKey, error)
	Close()
}

// usageDeps are the parts of the usage commands that tests replace.
type usageDeps struct {
	layout func() (config.Layout, error)
	api    func(config.Layout) (usageAPI, error)
	now    func() time.Time
}

const (
	codeUsageHistoryOff = "usage_history_off"
	codeUsageLogShort   = "usage_log_short"
	usageByModel        = "model"
	usageByKey          = "key"
	defaultUsageSince   = "24h"
	// maxUsageDays is the longest span, the longest retention that the config takes.
	maxUsageDays = 36500
	// usageReadTries is how often the log and the history are read again when
	// a request ended between the two reads.
	usageReadTries = 3
	// usageTimeLayout is a time for people, in local time.
	usageTimeLayout = "2006-01-02 15:04"
)

// defaultUsageDeps returns the real dependencies.
func defaultUsageDeps() *usageDeps {
	return &usageDeps{
		layout: func() (config.Layout, error) {
			layout, _, err := loadConfig()
			return layout, err
		},
		api: func(layout config.Layout) (usageAPI, error) {
			c, err := client.New(layout)
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		now: time.Now,
	}
}

// newUsageCmd returns spork usage. A nil deps means the real dependencies.
func newUsageCmd(deps *usageDeps) *cobra.Command {
	if deps == nil {
		deps = defaultUsageDeps()
	}
	var since, by string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show the requests and tokens by model or by key",
		Long: "Show the requests and the tokens that the gateway served, by model or by API key.\n" +
			"Spork must be running. The totals cover whole hours, as on the Usage page.\n\n" +
			"--by key reads the request log, which holds the last requests since Spork started.\n" +
			"When the log does not hold every request of the span, the command prints no totals.",
		Args:              usageArgs(0, 0),
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if by != usageByModel && by != usageByKey {
				return usageError{fmt.Errorf("usage: --by must be model or key, and it is %q", by)}
			}
			span, err := usageSince(since)
			if err != nil {
				return err
			}
			return runUsage(commandContext(cmd), deps, by, span, asJSON, cmd.OutOrStdout(), cmd.ErrOrStderr())
		},
	}
	cmd.Flags().StringVar(&since, "since", defaultUsageSince, "the length of the span up to now, such as 30m, 24h, or 7d")
	cmd.Flags().StringVar(&by, "by", usageByModel, "add up by model or by key")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the totals as JSON")
	_ = cmd.RegisterFlagCompletionFunc("by", cobra.FixedCompletions([]string{usageByModel, usageByKey}, cobra.ShellCompDirectiveNoFileComp))
	_ = cmd.RegisterFlagCompletionFunc("since", cobra.NoFileCompletions)
	cmd.AddCommand(newUsageRequestsCmd(deps))
	return cmd
}

// usageSince reads --since: a Go duration, or a whole number of days such as 7d.
func usageSince(text string) (time.Duration, error) {
	bad := usageError{fmt.Errorf("usage: --since must be a time such as 30m, 24h, or 7d, up to %dd, and it is %q", maxUsageDays, text)}
	if days, ok := strings.CutSuffix(text, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 1 || n > maxUsageDays {
			return 0, bad
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(text)
	if err != nil || d <= 0 || d > maxUsageDays*24*time.Hour {
		return 0, bad
	}
	return d, nil
}

// usageSums are the totals of a model, of a key, or of the whole span.
type usageSums struct {
	Requests     int64 `json:"requests"`
	Errors       int64 `json:"errors"`
	PromptTokens int64 `json:"prompt_tokens"`
	CachedTokens int64 `json:"cached_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	// DecodeTokensPerSecond is null when no streamed reply has a speed.
	DecodeTokensPerSecond *float64 `json:"decode_tokens_per_second"`

	decodeRequests, decodeTokens int64
	decodeSeconds                float64
}

// addHour adds the totals of one model in one hour.
func (s *usageSums) addHour(h apitypes.UsageHour) {
	s.Requests += h.Requests
	s.Errors += h.Errors
	s.PromptTokens += h.PromptTokens
	s.CachedTokens += h.CachedTokens
	s.OutputTokens += h.OutputTokens
	s.decodeRequests += h.DecodeRequests
	s.decodeTokens += h.DecodeTokens
	s.decodeSeconds += h.DecodeSeconds
}

// addRequest adds one request of the log. Its decode parts follow the rule of
// the usage history: the output tokens after the first, over the time from
// the first byte to the end.
func (s *usageSums) addRequest(r apitypes.UsageRequest) {
	s.Requests++
	if r.Status >= 400 {
		s.Errors++
	}
	if r.PromptTokens != nil {
		s.PromptTokens += *r.PromptTokens
	}
	if r.CachedTokens != nil {
		s.CachedTokens += *r.CachedTokens
	}
	if r.OutputTokens != nil {
		s.OutputTokens += *r.OutputTokens
	}
	if r.DecodeTokensPerSecond != nil && r.OutputTokens != nil && r.FirstTokenSeconds != nil {
		s.decodeRequests++
		s.decodeTokens += *r.OutputTokens - 1
		s.decodeSeconds += r.TotalSeconds - *r.FirstTokenSeconds
	}
}

// settle sets the speed from the sums. The sums are divided once, as the Usage
// page does: a mean of speeds would weigh a short reply as much as a long one.
func (s *usageSums) settle() {
	if s.decodeRequests > 0 && s.decodeSeconds > 0 {
		v := float64(s.decodeTokens) / s.decodeSeconds
		s.DecodeTokensPerSecond = &v
	}
}

// usageModelRow is one model of spork usage.
type usageModelRow struct {
	Model string `json:"model"`
	usageSums
}

// usageKeyRow is one key of spork usage --by key.
type usageKeyRow struct {
	// KeyName is empty for the requests without a key.
	KeyName string `json:"key_name"`
	// KeyID is null when no one key of today fits the name (D1610-2).
	KeyID *string `json:"key_id"`
	usageSums
}

// usageModelsDoc is the JSON of spork usage.
type usageModelsDoc struct {
	By                string          `json:"by"`
	From              time.Time       `json:"from"`
	To                time.Time       `json:"to"`
	Total             usageSums       `json:"total"`
	UncountedRequests int64           `json:"uncounted_requests"`
	Models            []usageModelRow `json:"models"`
}

// usageKeysDoc is the JSON of spork usage --by key.
type usageKeysDoc struct {
	By                string        `json:"by"`
	From              time.Time     `json:"from"`
	To                time.Time     `json:"to"`
	Total             usageSums     `json:"total"`
	UncountedRequests int64         `json:"uncounted_requests"`
	Keys              []usageKeyRow `json:"keys"`
}

// usageLine is one row of the table for people.
type usageLine struct {
	label string
	sums  usageSums
}

// runUsage prints the totals of the span, by model or by key.
func runUsage(ctx context.Context, deps *usageDeps, by string, since time.Duration, asJSON bool, stdout, stderr io.Writer) error {
	layout, err := deps.layout()
	if err != nil {
		return err
	}
	api, err := deps.api(layout)
	if err != nil {
		return apiError(err)
	}
	defer api.Close()

	to := deps.now().UTC()
	from := to.Add(-since).Truncate(time.Hour)

	if by == usageByKey {
		log, capacity, history, short, start, err := readUsageByKey(ctx, api, from, to)
		if err != nil {
			return err
		}
		if !history.Enabled {
			return usageHistoryOff()
		}
		if short != nil {
			return usageShortError(start, to, capacity, log, *short)
		}
		if err := retentionNote(stderr, from, to, history.RetentionDays); err != nil {
			return err
		}
		keys, total, err := usageKeyRows(ctx, api, log)
		if err != nil {
			return err
		}
		uncounted := usageUncounted(history.Hours)
		if asJSON {
			return writeJSON(stdout, usageKeysDoc{By: by, From: start.UTC(), To: to, Total: total,
				UncountedRequests: uncounted, Keys: keys})
		}
		lines := make([]usageLine, 0, len(keys))
		for _, k := range keys {
			lines = append(lines, usageLine{label: usageKeyText(k.KeyName, k.KeyID), sums: k.usageSums})
		}
		return writeUsageText(stdout, "KEY", lines, total, start, uncounted)
	}

	history, err := bounded(ctx, func(c context.Context) (apitypes.UsageHistoryResponse, error) {
		return api.UsageHistory(c, from, to)
	})
	if err != nil {
		return apiError(err)
	}
	if !history.Enabled {
		return usageHistoryOff()
	}
	if err := retentionNote(stderr, from, to, history.RetentionDays); err != nil {
		return err
	}
	start := clampStart(from, to, history.RetentionDays)
	history.Hours = hoursFrom(history.Hours, start)
	models, total := usageModelRows(history.Hours)
	uncounted := usageUncounted(history.Hours)
	if asJSON {
		return writeJSON(stdout, usageModelsDoc{By: by, From: start.UTC(), To: to, Total: total,
			UncountedRequests: uncounted, Models: models})
	}
	lines := make([]usageLine, 0, len(models))
	for _, m := range models {
		lines = append(lines, usageLine{label: plain(m.Model), sums: m.usageSums})
	}
	return writeUsageText(stdout, "MODEL", lines, total, start, uncounted)
}

// usageHistoryOff is the refusal of a daemon whose usage history is off.
func usageHistoryOff() error {
	return serveError{exit: ExitError, code: codeUsageHistoryOff,
		message: "The usage history is off, so Spork has no totals. Turn it on with spork config set history.enabled true, then restart Spork. spork usage requests still prints the last requests."}
}

// retentionNote says on stderr when the span starts before the first day that
// the history keeps. The first day is midnight UTC.
func retentionNote(stderr io.Writer, from, to time.Time, days int) error {
	if days < 1 {
		return nil
	}
	if !from.Before(keptStart(to, days)) {
		return nil
	}
	_, err := fmt.Fprintf(stderr, "Spork keeps the usage history for %d days. The totals hold no request from before that.\n", days)
	return err
}

// keptStart is the first day that the history keeps, at midnight UTC. The
// daemon deletes the days before the day of now minus the retention, by the
// UTC day, so this is the same edge.
func keptStart(to time.Time, days int) time.Time {
	kept := to.UTC().AddDate(0, 0, -days)
	return time.Date(kept.Year(), kept.Month(), kept.Day(), 0, 0, 0, 0, time.UTC)
}

// clampStart moves the start of a span to the first kept day, when the span
// starts before it. The requests before that day are in no total, and the
// note on standard error says so.
func clampStart(from, to time.Time, days int) time.Time {
	if days < 1 {
		return from
	}
	if k := keptStart(to, days); from.Before(k) {
		return k
	}
	return from
}

// hoursFrom keeps the hours that start at or after start.
func hoursFrom(hours []apitypes.UsageHour, start time.Time) []apitypes.UsageHour {
	out := make([]apitypes.UsageHour, 0, len(hours))
	for _, h := range hours {
		if !h.Hour.Before(start) {
			out = append(out, h)
		}
	}
	return out
}

// usageModelRows adds up the hours by model, and the whole span. The rows are
// sorted by the most tokens first, then by name.
func usageModelRows(hours []apitypes.UsageHour) ([]usageModelRow, usageSums) {
	byName := map[string]*usageModelRow{}
	var total usageSums
	for _, h := range hours {
		row := byName[h.Model]
		if row == nil {
			row = &usageModelRow{Model: h.Model}
			byName[h.Model] = row
		}
		row.addHour(h)
		total.addHour(h)
	}
	rows := make([]usageModelRow, 0, len(byName))
	for _, row := range byName {
		row.settle()
		rows = append(rows, *row)
	}
	slices.SortFunc(rows, func(a, b usageModelRow) int {
		return compareUsage(a.Model, a.usageSums, b.Model, b.usageSums)
	})
	total.settle()
	return rows, total
}

// usageKeyRows adds up the requests of the log by key name, and the whole span.
// A key ID is set only when usageKeyID is sure of it. The keys are read only
// when a row has a key name.
func usageKeyRows(ctx context.Context, api usageAPI, log []apitypes.UsageRequest) ([]usageKeyRow, usageSums, error) {
	byName := map[string]*usageKeyRow{}
	oldest := map[string]time.Time{}
	var total usageSums
	named := false
	for _, r := range log {
		row := byName[r.KeyName]
		if row == nil {
			row = &usageKeyRow{KeyName: r.KeyName}
			byName[r.KeyName] = row
			oldest[r.KeyName] = r.At
		}
		if r.At.Before(oldest[r.KeyName]) {
			oldest[r.KeyName] = r.At
		}
		if r.KeyName != "" {
			named = true
		}
		row.addRequest(r)
		total.addRequest(r)
	}
	var keys []apitypes.GatewayKey
	if named {
		var err error
		keys, err = bounded(ctx, api.GatewayKeys)
		if err != nil {
			return nil, usageSums{}, apiError(err)
		}
	}
	rows := make([]usageKeyRow, 0, len(byName))
	for name, row := range byName {
		row.KeyID = usageKeyID(keys, name, oldest[name])
		row.settle()
		rows = append(rows, *row)
	}
	slices.SortFunc(rows, func(a, b usageKeyRow) int {
		return compareUsage(a.KeyName, a.usageSums, b.KeyName, b.usageSums)
	})
	total.settle()
	return rows, total, nil
}

// compareUsage orders two rows: the most prompt and output tokens first, then
// the name.
func compareUsage(an string, a usageSums, bn string, b usageSums) int {
	if c := cmp.Compare(b.PromptTokens+b.OutputTokens, a.PromptTokens+a.OutputTokens); c != 0 {
		return c
	}
	return strings.Compare(an, bn)
}

// usageUncounted adds up the replies without token counts in the span.
func usageUncounted(hours []apitypes.UsageHour) int64 {
	var n int64
	for _, h := range hours {
		n += h.UncountedRequests
	}
	return n
}

// readUsageByKey reads the request log and then the history, which counts every
// request. The log is read first: a request that ends between the two reads
// then makes the log look short, and never complete. The reads are made again
// for that case. short is the last hour of which the log lacks a request.
// start is the start of the span that the totals cover: from, or the first kept
// day when from is earlier. The log and the hours are kept from start on.
func readUsageByKey(ctx context.Context, api usageAPI, from, to time.Time) (
	log []apitypes.UsageRequest, capacity int, history apitypes.UsageHistoryResponse, short *time.Time, start time.Time, err error) {
	for range usageReadTries {
		answer, err := bounded(ctx, api.UsageRequests)
		if err != nil {
			return nil, 0, apitypes.UsageHistoryResponse{}, nil, from, apiError(err)
		}
		history, err = bounded(ctx, func(c context.Context) (apitypes.UsageHistoryResponse, error) {
			return api.UsageHistory(c, from, to)
		})
		if err != nil {
			return nil, 0, apitypes.UsageHistoryResponse{}, nil, from, apiError(err)
		}
		start = clampStart(from, to, history.RetentionDays)
		history.Hours = hoursFrom(history.Hours, start)
		log, capacity = usageInSpan(answer.Requests, start, to), answer.Capacity
		short = shortHour(log, history.Hours)
		if !history.Enabled || short == nil {
			break
		}
	}
	return log, capacity, history, short, start, nil
}

// usageInSpan keeps the requests that the history route counts for the span:
// it compares the start of the hour, not the time of the request.
func usageInSpan(requests []apitypes.UsageRequest, from, to time.Time) []apitypes.UsageRequest {
	var out []apitypes.UsageRequest
	for _, r := range requests {
		if h := r.At.UTC().Truncate(time.Hour); !h.Before(from) && h.Before(to) {
			out = append(out, r)
		}
	}
	return out
}

// shortHour returns the last hour in which the history counts more requests of
// a model than the log holds, or nil when the log holds them all.
func shortHour(log []apitypes.UsageRequest, hours []apitypes.UsageHour) *time.Time {
	type place struct {
		hour  int64
		model string
	}
	have := map[place]int64{}
	for _, r := range log {
		have[place{r.At.UTC().Truncate(time.Hour).Unix(), r.Model}]++
	}
	var last *time.Time
	for _, h := range hours {
		if have[place{h.Hour.Unix(), h.Model}] < h.Requests && (last == nil || h.Hour.After(*last)) {
			at := h.Hour.UTC()
			last = &at
		}
	}
	return last
}

// usageShortError is the refusal of --by key when the log lacks a request of the
// span. It names a shorter span that is complete, when the log holds one.
func usageShortError(from, to time.Time, capacity int, log []apitypes.UsageRequest, short time.Time) error {
	msg := fmt.Sprintf("The request log does not hold every request since %s, so Spork cannot add up the requests of each key. The log holds the last %d requests since Spork started.",
		from.Local().Format(usageTimeLayout), capacity)
	start := short.Add(time.Hour)
	offer, since := false, ""
	if usageLogReaches(log, start) {
		if hours := int(to.Truncate(time.Hour).Sub(start) / time.Hour); hours > 0 {
			offer, since = true, strconv.Itoa(hours)+"h"
		} else if !to.Add(-time.Minute).Before(start) {
			offer, since = true, "1m"
		}
	}
	if offer {
		msg += fmt.Sprintf(" It is complete since %s. Run spork usage --by key --since %s.",
			start.Local().Format(usageTimeLayout), since)
	} else {
		msg += " Run spork usage for the totals by model, or spork usage requests for the last requests."
	}
	return serveError{exit: ExitError, code: codeUsageLogShort, message: msg}
}

// usageLogReaches reports whether the log holds a request at or after start.
func usageLogReaches(log []apitypes.UsageRequest, start time.Time) bool {
	for _, r := range log {
		if !r.At.Before(start) {
			return true
		}
	}
	return false
}

// writeUsageText prints the table for people, the span line, and the line of
// the replies without token counts.
func writeUsageText(stdout io.Writer, head string, lines []usageLine, total usageSums, from time.Time, uncounted int64) error {
	if len(lines) == 0 {
		_, err := fmt.Fprintf(stdout, "No requests since %s.\n", from.Local().Format(usageTimeLayout))
		return err
	}
	tw := newTable(stdout)
	fmt.Fprintf(tw, "%s\tREQUESTS\tERRORS\tPROMPT TOKENS\tOUTPUT TOKENS\tREPLY SPEED\n", head)
	for _, l := range lines {
		writeUsageRow(tw, l.label, l.sums)
	}
	writeUsageRow(tw, "TOTAL", total)
	if err := tw.Flush(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "Since %s, in whole hours.\n", from.Local().Format(usageTimeLayout)); err != nil {
		return err
	}
	switch {
	case uncounted == 1:
		_, err := fmt.Fprintln(stdout, "One reply gave no token counts.")
		return err
	case uncounted > 1:
		_, err := fmt.Fprintf(stdout, "%s replies gave no token counts.\n", tokensText(uncounted))
		return err
	}
	return nil
}

// writeUsageRow writes one row of the table for people.
func writeUsageRow(w io.Writer, label string, s usageSums) {
	fmt.Fprintf(w, "%s\t%d\t%d\t%s\t%s\t%s\n", label, s.Requests, s.Errors,
		tokensText(s.PromptTokens), tokensText(s.OutputTokens), usageSpeedText(s.DecodeTokensPerSecond))
}

// usageSpeedText writes a speed as the Usage page does: one decimal below 10,
// and a whole number from 10 up.
func usageSpeedText(v *float64) string {
	switch {
	case v == nil:
		return "-"
	case *v > 0 && *v < 0.05:
		return "<0.1 tok/s"
	case *v < 9.95:
		return strings.TrimSuffix(strconv.FormatFloat(*v, 'f', 1, 64), ".0") + " tok/s"
	}
	return tokensText(int64(math.Round(*v))) + " tok/s"
}
