package client_test

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

func TestStopRecordRoundTrip(t *testing.T) {
	layout := newLayout(t)
	want := apitypes.DaemonStopRecord{PID: 4242, InFlight: 2, Cut: 1, WaitedMS: 1500}
	if err := client.WriteStopRecord(layout, want); err != nil {
		t.Fatalf("WriteStopRecord: %v", err)
	}
	got, err := client.ReadStopRecord(layout)
	if err != nil {
		t.Fatalf("ReadStopRecord: %v", err)
	}
	if got != want {
		t.Errorf("ReadStopRecord = %+v, want %+v", got, want)
	}
}

func TestStopRecordIsMissingUntilWritten(t *testing.T) {
	layout := newLayout(t)
	if _, err := client.ReadStopRecord(layout); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadStopRecord with no record: %v, want fs.ErrNotExist", err)
	}
	if err := client.RemoveStopRecord(layout); err != nil {
		t.Errorf("RemoveStopRecord with no record: %v, want no error", err)
	}
}

func TestRemoveStopRecordRemovesTheRecord(t *testing.T) {
	layout := newLayout(t)
	if err := client.WriteStopRecord(layout, apitypes.DaemonStopRecord{PID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := client.RemoveStopRecord(layout); err != nil {
		t.Fatalf("RemoveStopRecord: %v", err)
	}
	if _, err := os.Stat(client.StopRecordFile(layout)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
}
