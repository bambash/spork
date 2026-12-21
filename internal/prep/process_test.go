package prep

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/proc"
)

// realHarness returns a service whose converter is this test binary in the role,
// started by the real process manager. The script path names the role. The real
// verification reads the pack.
func realHarness(t *testing.T, role string) *harness {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return newHarness(t, nil, func(o *Options, h *harness) {
		h.engines.eng.Python = exe
		h.convs.conv.Script = filepath.Join(h.home, rolePrefix+role+".py")
		o.Procs = proc.New(nil)
		o.Verify = Verify
	})
}

func TestRealConverterSucceeds(t *testing.T) {
	h := realHarness(t, "ok")
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobDone {
		t.Fatalf("job ended with state %q code %q (%s)", end.State, end.Code, end.Message)
	}
	if _, err := os.Stat(filepath.Join(h.models, "Example-7B-Q4_K_M.basalt")); err != nil {
		t.Errorf("the pack is not published: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !os.IsNotExist(err) {
		t.Errorf("the work folder is still there: %v", err)
	}
}

func TestRealConverterFails(t *testing.T) {
	h := realHarness(t, "fail")
	if _, err := h.svc.Start(context.Background(), h.request()); err != nil {
		t.Fatal(err)
	}
	end := h.waitEnd()
	if end.State != apitypes.PrepJobFailed || end.Code != apitypes.PrepFailureConverter {
		t.Fatalf("job ended with state %q code %q", end.State, end.Code)
	}
	if end.Message != "example failure" {
		t.Errorf("message = %q, want the converter error", end.Message)
	}
}

func TestRealConverterCancel(t *testing.T) {
	h := realHarness(t, "hang")
	started, err := h.svc.Start(context.Background(), h.request())
	if err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(h.models, workFolder, started.ID, "out", ".example.partial")
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(partial); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the converter did not write its partial file")
		}
		time.Sleep(50 * time.Millisecond)
	}
	begin := time.Now()
	end, err := h.svc.Cancel(context.Background(), started.ID)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(begin); elapsed > 30*time.Second {
		t.Errorf("the cancel took %v", elapsed)
	}
	if end.State != apitypes.PrepJobCancelled {
		t.Errorf("state = %q, want cancelled", end.State)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Errorf("the partial pack is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.models, workFolder, started.ID)); !os.IsNotExist(err) {
		t.Errorf("the work folder is still there: %v", err)
	}
}
