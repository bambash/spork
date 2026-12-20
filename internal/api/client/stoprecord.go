package client

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/store"
)

// stopRecordName is the name of the stop record in the run folder.
const stopRecordName = "stop.json"

// StopRecordFile returns the path of the stop record of the layout. The
// daemon writes it in the run folder, beside the run file.
func StopRecordFile(layout config.Layout) string {
	return filepath.Join(layout.RunDir(), stopRecordName)
}

// WriteStopRecord writes the stop record of the layout in one step, as
// WriteRunInfo writes the run file. The run folder must exist: call
// Layout.Ensure first.
func WriteStopRecord(layout config.Layout, rec apitypes.DaemonStopRecord) error {
	if err := store.WriteJSON(StopRecordFile(layout), rec, runFileMode); err != nil {
		return fmt.Errorf("write the stop record: %w", err)
	}
	return nil
}

// ReadStopRecord reads the stop record of the layout. When there is no
// record, the error satisfies errors.Is for fs.ErrNotExist.
func ReadStopRecord(layout config.Layout) (apitypes.DaemonStopRecord, error) {
	var rec apitypes.DaemonStopRecord
	if err := store.ReadJSON(StopRecordFile(layout), &rec); err != nil {
		return apitypes.DaemonStopRecord{}, fmt.Errorf("read the stop record: %w", err)
	}
	return rec, nil
}

// RemoveStopRecord removes the stop record of the layout. A missing record
// is no error.
func RemoveStopRecord(layout config.Layout) error {
	err := os.Remove(StopRecordFile(layout))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the stop record: %w", err)
	}
	return nil
}
