package usage

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"
)

// TestTheDayRowsJoinBeforeTheReadReturns proves the order of the join of a day:
// when the read of the day file returns, the rows of the file are in the day in
// memory. The test calls the read with the decode function of the day.
func TestTheDayRowsJoinBeforeTheReadReturns(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2031, 3, 4, 22, 10, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	req := Record{Time: base, Model: "tern-9b", Route: "/v1/chat/completions", Status: 200,
		TokensKnown: true, PromptTokens: 3, OutputTokens: 5, Total: time.Second}

	first, err := New(Options{Dir: dir, Enabled: true, Now: clock, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	first.Add(req)
	if err := first.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	held := true
	read := func(p string) ([]byte, error) {
		if held {
			return nil, errors.New("held by another program")
		}
		return os.ReadFile(p)
	}
	second, err := New(Options{Dir: dir, Enabled: true, Now: clock, Logger: quiet, ReadFile: read})
	if err != nil {
		t.Fatal(err)
	}
	second.Add(req)

	held = false
	now = now.Add(2 * time.Second)
	name := base.Format(dayLayout)
	d := second.days[name]
	if d == nil {
		t.Fatal("the day is not in memory")
	}
	settled, err := d.file.Retry(d.join)
	if !settled || err != nil {
		t.Fatalf("Retry = %v, %v; want the day read", settled, err)
	}
	row := d.rows[rowKey{hourKey{base.Truncate(time.Hour).Unix(), "tern-9b"}, keyRef{recorded: true}}]
	if row == nil || row.Requests != 2 {
		t.Errorf("the row when the read returns = %+v, want 2 requests: the file's and the run's", row)
	}

}
