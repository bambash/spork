package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// fakeMachine is the Machine service of the tests.
type fakeMachine struct {
	profile apitypes.MachineProfile
	err     error
	// ctx is the context of the last call.
	ctx context.Context
	// calls counts the calls.
	calls int
}

func (m *fakeMachine) Read(ctx context.Context) (apitypes.MachineProfile, error) {
	m.ctx = ctx
	m.calls++
	return m.profile, m.err
}

var machineTime = time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)

// fullProfile is a profile with every part. Its values are invented.
func fullProfile() apitypes.MachineProfile {
	return apitypes.MachineProfile{
		Device: &apitypes.MachineDevice{Maker: "Example Maker", Model: "Example Laptop", FirmwareVersion: "1.0"},
		Processor: &apitypes.MachineProcessor{
			Name: "Example Arm Processor", Cores: 12, LogicalProcessors: 12,
			CoreClasses: []apitypes.MachineCoreClass{{EfficiencyClass: 1, Cores: 8}, {EfficiencyClass: 0, Cores: 4}},
		},
		Windows: &apitypes.MachineWindows{Version: "10.0", Build: 27777, Edition: "Professional", Architecture: apitypes.MachineArchARM64},
		GPU:     &apitypes.MachineGPU{Index: 0, Name: "Example GPU", DriverVersion: "700.01", MemoryShareBytes: 96 << 30},
		NPU:     &apitypes.MachineListedDevice{Index: 1, Name: "Example NPU", DriverVersion: "700.01"},
		Memory:  &apitypes.MachineMemory{VisibleBytes: 32 << 30},
		PageFiles: &apitypes.MachinePageFiles{
			Settings: []apitypes.MachinePageFileSetting{{Path: `K:\pagefile.sys`, Size: &apitypes.MachinePageFileSize{InitialBytes: 1 << 30, MaximumBytes: 2 << 30}}},
			Existing: []string{`\??\K:\pagefile.sys`},
		},
		Disks: []apitypes.MachineDisk{{
			Name: "K:", FreeBytes: 100 << 30, TotalBytes: 900 << 30,
			Folders: []apitypes.MachineDiskFolder{{Role: apitypes.MachineFolderHome, Path: `K:\spork-home`}},
		}},
		OtherGPUs:          []apitypes.MachineGPU{},
		OtherDevices:       []apitypes.MachineListedDevice{},
		FoldersWithoutDisk: []apitypes.MachineFolderWithoutDisk{},
		Verdict:            apitypes.MachineVerdict{Kind: apitypes.MachineVerdictSparkUntested, Reason: "Example reason."},
		ReadAt:             machineTime,
	}
}

// absentProfile is a profile whose parts are missing, each with its reason.
func absentProfile() apitypes.MachineProfile {
	missing := func(code apitypes.MachineAbsentCode) *apitypes.MachineAbsent {
		return &apitypes.MachineAbsent{Code: code, Message: "Example message."}
	}
	return apitypes.MachineProfile{
		DeviceAbsent:       missing(apitypes.MachineAbsentReadFailed),
		ProcessorAbsent:    missing(apitypes.MachineAbsentReadFailed),
		WindowsAbsent:      missing(apitypes.MachineAbsentNotSupported),
		GPUAbsent:          missing(apitypes.MachineAbsentToolMissing),
		NPUAbsent:          missing(apitypes.MachineAbsentToolMissing),
		MemoryAbsent:       missing(apitypes.MachineAbsentNotSupported),
		PageFilesAbsent:    missing(apitypes.MachineAbsentNotSupported),
		OtherGPUs:          []apitypes.MachineGPU{},
		OtherDevices:       []apitypes.MachineListedDevice{},
		Disks:              []apitypes.MachineDisk{},
		FoldersWithoutDisk: []apitypes.MachineFolderWithoutDisk{{Role: apitypes.MachineFolderHome, Path: `K:\spork-home`, Absent: *missing(apitypes.MachineAbsentTimedOut)}},
		Verdict:            apitypes.MachineVerdict{Kind: apitypes.MachineVerdictNotSpark, Reason: "Example reason."},
		ReadAt:             machineTime,
	}
}

func machineHarness(t *testing.T, service Machine) *harness {
	t.Helper()
	return newHarness(t, func(o *Options) { o.Services.Machine = service })
}

func TestMachineAnswersWithTheFullProfile(t *testing.T) {
	service := &fakeMachine{profile: fullProfile()}
	h := machineHarness(t, service)
	rec := h.serve(request(http.MethodGet, "/api/v1/machine", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)

	var got apitypes.MachineProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	if !reflect.DeepEqual(got, fullProfile()) {
		t.Errorf("profile = %+v, want %+v", got, fullProfile())
	}
	body := rec.Body.String()
	for _, name := range []string{`"memory_share_bytes":103079215104`, `"visible_bytes"`, `"core_classes"`, `"free_bytes"`, `"read_at":"2031-03-04T05:06:07Z"`} {
		if !strings.Contains(body, name) {
			t.Errorf("body = %s, want %s", body, name)
		}
	}
	for _, name := range []string{"_absent"} {
		if strings.Contains(body, name) {
			t.Errorf("a full profile has %s in its body: %s", name, body)
		}
	}
	if service.calls != 1 {
		t.Errorf("the service read %d times, want 1", service.calls)
	}
}

// A part that is missing is not in the answer, and its reason is. The
// workbench never sees a zero in the place of a part.
func TestMachineAnswersWithAProfileThatHasAbsentParts(t *testing.T) {
	h := machineHarness(t, &fakeMachine{profile: absentProfile()})
	rec := h.serve(request(http.MethodGet, "/api/v1/machine", withBearer(h.token)))
	wantStatus(t, rec, http.StatusOK)

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	for _, part := range []string{"device", "processor", "windows", "gpu", "npu", "memory", "page_files"} {
		if _, there := fields[part]; there {
			t.Errorf("the answer holds %q, which is missing", part)
		}
		if reason, there := fields[part+"_absent"]; !there || !strings.Contains(string(reason), `"code"`) || !strings.Contains(string(reason), `"message"`) {
			t.Errorf("%s_absent = %s, want a code and a message", part, reason)
		}
	}
	// A list is a list, also when it is empty.
	for _, list := range []string{"other_gpus", "other_devices", "disks", "folders_without_disk"} {
		if raw := string(fields[list]); !strings.HasPrefix(raw, "[") {
			t.Errorf("%s = %s, want a list", list, raw)
		}
	}
	var got apitypes.MachineProfile
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, absentProfile()) {
		t.Errorf("profile = %+v, want %+v", got, absentProfile())
	}
}

func TestMachineWithoutTheServiceIsNotAvailable(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodGet, "/api/v1/machine", withBearer(h.token)))
	info := wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	if info.Detail["feature"] != "machine" {
		t.Errorf("detail = %v, want the feature machine", info.Detail)
	}
}

func TestMachineNeedsASignIn(t *testing.T) {
	service := &fakeMachine{profile: fullProfile()}
	h := machineHarness(t, service)
	rec := h.serve(request(http.MethodGet, "/api/v1/machine"))
	wantError(t, rec, http.StatusUnauthorized, apitypes.CodeUnauthorized)
	if service.calls != 0 {
		t.Errorf("the service read %d times without a sign-in", service.calls)
	}
}

func TestMachineTakesOnlyGET(t *testing.T) {
	h := machineHarness(t, &fakeMachine{profile: fullProfile()})
	rec := h.serve(request(http.MethodPost, "/api/v1/machine", withBearer(h.token)))
	wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
}

func TestMachineReadFailureIsAnInternalError(t *testing.T) {
	h := machineHarness(t, &fakeMachine{err: errors.New("read the machine profile: Example failure")})
	rec := h.serve(request(http.MethodGet, "/api/v1/machine", withBearer(h.token)))
	wantError(t, rec, http.StatusInternalServerError, apitypes.CodeInternalError)
	if strings.Contains(rec.Body.String(), "Example failure") {
		t.Errorf("the answer holds the cause: %s", rec.Body.String())
	}
	if !strings.Contains(h.logs.String(), "Example failure") {
		t.Errorf("the log does not hold the cause: %s", h.logs.String())
	}
}

func TestMachineReadsWithTheContextOfTheRequest(t *testing.T) {
	service := &fakeMachine{profile: fullProfile()}
	h := machineHarness(t, service)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := request(http.MethodGet, "/api/v1/machine", withBearer(h.token)).WithContext(ctx)
	h.serve(req)
	if service.ctx == nil || service.ctx.Done() == nil {
		t.Fatal("the service got no context that can end")
	}
	cancel()
	if service.ctx.Err() == nil {
		t.Error("the context of the service did not end with the context of the request")
	}
}

func TestMachineIsAFeature(t *testing.T) {
	h := machineHarness(t, &fakeMachine{profile: fullProfile()})
	rec := h.serve(request(http.MethodGet, "/api/v1/meta", withBearer(h.token)))
	var meta apitypes.Meta
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(meta.Features, []string{"daemon", "machine", "events"}) {
		t.Errorf("Features = %v, want daemon, machine and events", meta.Features)
	}
}
