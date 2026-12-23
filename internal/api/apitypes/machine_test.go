package apitypes

import (
	"encoding/json"
	"strings"
	"testing"
)

// A part that is missing is left out, and its reason stands in its place. A
// list is a list when it is empty.
func TestMachineProfileWireForm(t *testing.T) {
	// Read always sets the system and the kind of memory, so the form has them.
	// The architecture is missing here, and it is left out.
	profile := MachineProfile{
		OS:                 MachineOSWindows,
		MemoryKind:         MachineMemoryUnknown,
		GPUAbsent:          &MachineAbsent{Code: MachineAbsentToolMissing, Message: "Example message."},
		OtherGPUs:          []MachineGPU{},
		OtherDevices:       []MachineListedDevice{},
		Disks:              []MachineDisk{},
		FoldersWithoutDisk: []MachineFolderWithoutDisk{},
		Verdict:            MachineVerdict{Kind: MachineVerdictNotSpark, Reason: "Example reason."},
	}
	got, err := json.Marshal(profile)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	want := `{"os":"windows","memory_kind":"unknown","gpu_absent":{"code":"tool_missing","message":"Example message."},"other_gpus":[],"other_devices":[],` +
		`"disks":[],"folders_without_disk":[],"verdict":{"kind":"not_spark","reason":"Example reason."},"read_at":"0001-01-01T00:00:00Z"}`
	if string(got) != want {
		t.Errorf("JSON = %s\nwant   %s", got, want)
	}
	for _, part := range []string{`"gpu"`, `"device"`, `"memory"`} {
		if strings.Contains(string(got), part) {
			t.Errorf("JSON holds %s, which is missing", part)
		}
	}
}

// The codes and the names that the workbench reads are part of the API.
func TestMachineNames(t *testing.T) {
	names := map[string]string{
		string(MachineAbsentNotSupported):   "not_supported",
		string(MachineAbsentReadFailed):     "read_failed",
		string(MachineAbsentNotFound):       "not_found",
		string(MachineAbsentToolMissing):    "tool_missing",
		string(MachineAbsentToolFailed):     "tool_failed",
		string(MachineAbsentTimedOut):       "timed_out",
		string(MachineAbsentBadOutput):      "bad_output",
		string(MachineFolderHome):           "home",
		string(MachineFolderModels):         "models",
		string(MachineFolderExtraModels):    "extra_models",
		string(MachineVerdictSpark):         "spark",
		string(MachineVerdictSparkUntested): "spark_untested",
		string(MachineVerdictRTXLinux):      "rtx_linux",
		string(MachineVerdictSparkWSL2):     "spark_wsl2",
		string(MachineVerdictNotSpark):      "not_spark",
		string(MachineVerdictUnknown):       "unknown",
		MachineArchARM64:                    "arm64",
		MachineArchAMD64:                    "amd64",
		MachineArchX86:                      "386",
	}
	for got, want := range names {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
