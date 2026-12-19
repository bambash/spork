package winsys

import (
	"strings"
	"testing"
)

// shortPath keeps the drive and the file name of a path and leaves the
// folders out, so that a log line holds no name of a personal folder.
func shortPath(path string) string {
	last := strings.LastIndex(path, `\`)
	first := strings.Index(path, `\`)
	if first < 0 || first == last {
		return path
	}
	return path[:first] + `\...` + path[last:]
}

// The test reads the memory counters, the page file settings and the list of
// the page files that exist, each of them once, and checks that the three
// agree.
func TestMemoryAndPageFiles(t *testing.T) {
	needHardware(t)

	status, err := Memory()
	if err != nil {
		t.Fatalf("Memory: %v", err)
	}
	if status.PhysicalTotalBytes == 0 {
		t.Error("PhysicalTotalBytes = 0")
	}
	if status.PhysicalAvailableBytes > status.PhysicalTotalBytes {
		t.Errorf("PhysicalAvailableBytes = %d, more than PhysicalTotalBytes = %d",
			status.PhysicalAvailableBytes, status.PhysicalTotalBytes)
	}
	if status.CommitLimitBytes == 0 {
		t.Error("CommitLimitBytes = 0")
	}
	if status.CommitChargeBytes == 0 || status.CommitChargeBytes > status.CommitLimitBytes {
		t.Errorf("CommitChargeBytes = %d, want more than 0 and at most CommitLimitBytes = %d",
			status.CommitChargeBytes, status.CommitLimitBytes)
	}
	t.Logf("physical memory: %s total, %s available; commit: %s charge, %s limit",
		gibibytes(status.PhysicalTotalBytes), gibibytes(status.PhysicalAvailableBytes),
		gibibytes(status.CommitChargeBytes), gibibytes(status.CommitLimitBytes))

	settings, err := PageFileSettings()
	if err != nil {
		t.Fatalf("PageFileSettings: %v", err)
	}
	t.Logf("page file settings: %d", len(settings))
	for _, setting := range settings {
		if setting.Path == "" {
			t.Errorf("a page file setting has no path: %+v", setting)
		}
		if setting.MaximumBytes < setting.InitialBytes {
			t.Errorf("a page file setting has a maximum size below its initial size: %d < %d",
				setting.MaximumBytes, setting.InitialBytes)
		}
		t.Logf("page file setting: %s; any drive: %v; system managed: %v; initial %s; maximum %s",
			shortPath(setting.Path), setting.AnyDrive(), setting.SystemManaged(),
			gibibytes(setting.InitialBytes), gibibytes(setting.MaximumBytes))
	}

	existing, err := ExistingPageFiles()
	if err != nil {
		t.Fatalf("ExistingPageFiles: %v", err)
	}
	t.Logf("existing page files: %d", len(existing))
	for _, path := range existing {
		if path == "" || strings.HasPrefix(path, `\??\`) {
			t.Errorf("existing page file %q, want a path in the form that programs use", shortPath(path))
		}
		t.Logf("existing page file: %s", shortPath(path))
	}

	// A registry value that Windows does not hold reads as an empty list
	// without an error, and so does a wrong value name in the code. The two
	// checks below tell an empty list that is true from one that is not.
	//
	// The commit limit is the physical memory plus the page files, so a
	// limit above the physical memory means that Windows uses a page file.
	if status.CommitLimitBytes > status.PhysicalTotalBytes && len(existing) == 0 {
		t.Error("the commit limit is above the physical memory, so Windows uses a page file, and ExistingPageFiles is empty")
	}
	// Windows makes its page files from the settings when it starts.
	if len(existing) > 0 && len(settings) == 0 {
		t.Error("Windows uses a page file, and PageFileSettings is empty: that is right only when the settings changed after Windows started")
	}
}
