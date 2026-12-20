package doctor

import (
	"context"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/machine"
)

// TestStorageSpace checks the grade of storage.space for each set of disks.
// The disks and the folders are invented; no finding may show a volume name
// or the user folder of the fixture.
func TestStorageSpace(t *testing.T) {
	home := fixtureFolder + `\Spork`
	models := fixtureFolder + `\Models`
	extra := fixtureFolder + `\Extra`
	cases := []struct {
		name    string
		disks   []machine.Disk
		without []apitypes.MachineFolderWithoutDisk
		status  apitypes.DoctorStatus
		text    string
	}{
		{
			name: "ample",
			disks: []machine.Disk{{Name: "vol-1", FreeBytes: 100 << 30, TotalBytes: 200 << 30,
				Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: home}, {Role: machine.FolderModels, Path: models}}}},
			status: apitypes.DoctorOK, text: "Each disk",
		},
		{
			name: "models disk short",
			disks: []machine.Disk{
				{Name: "vol-1", FreeBytes: 10 << 30, TotalBytes: 200 << 30,
					Folders: []machine.DiskFolder{{Role: machine.FolderModels, Path: models}}},
				{Name: "vol-2", FreeBytes: 100 << 30, TotalBytes: 200 << 30,
					Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: home}}},
			},
			status: apitypes.DoctorWarn, text: "The models disk has",
		},
		{
			name: "home disk short",
			disks: []machine.Disk{
				{Name: "vol-1", FreeBytes: 5 << 30, TotalBytes: 200 << 30,
					Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: home}}},
				{Name: "vol-2", FreeBytes: 100 << 30, TotalBytes: 200 << 30,
					Folders: []machine.DiskFolder{{Role: machine.FolderModels, Path: models}}},
			},
			status: apitypes.DoctorWarn, text: "The home disk has",
		},
		{
			name: "shared disk short",
			disks: []machine.Disk{{Name: "vol-1", FreeBytes: 20 << 30, TotalBytes: 200 << 30,
				Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: home}, {Role: machine.FolderModels, Path: models}}}},
			status: apitypes.DoctorWarn, text: "models and home disk",
		},
		{
			name: "extra disk small",
			disks: []machine.Disk{
				{Name: "vol-1", FreeBytes: 100 << 30, TotalBytes: 200 << 30,
					Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: home}, {Role: machine.FolderModels, Path: models}}},
				{Name: "vol-2", FreeBytes: 1 << 30, TotalBytes: 200 << 30,
					Folders: []machine.DiskFolder{{Role: machine.FolderExtraModels, Path: extra}}},
			},
			status: apitypes.DoctorOK, text: "a disk of other model folders",
		},
		{
			name: "folder without disk",
			disks: []machine.Disk{{Name: "vol-1", FreeBytes: 100 << 30, TotalBytes: 200 << 30,
				Folders: []machine.DiskFolder{{Role: machine.FolderHome, Path: home}}}},
			without: []apitypes.MachineFolderWithoutDisk{{Role: machine.FolderModels, Path: models,
				Absent: machine.Absent{Code: machine.AbsentNotFound, Message: "Example: this folder does not exist."}}},
			status: apitypes.DoctorOK, text: "not read: Example",
		},
		{
			name:   "no disks",
			status: apitypes.DoctorInfo, text: "no folder",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := machine.Profile{Disks: tc.disks, FoldersWithoutDisk: tc.without}
			r := storageSpace(fixedProfile(p)).Run(context.Background())
			if r.Status != tc.status {
				t.Errorf("status = %v, want %v (summary %q)", r.Status, tc.status, r.Summary)
			}
			text := resultText(r)
			if !strings.Contains(text, tc.text) {
				t.Errorf("result %q does not contain %q", text, tc.text)
			}
			for _, name := range []string{"vol-1", "vol-2", "fixture-user"} {
				if strings.Contains(text, name) {
					t.Errorf("result %q shows %q", text, name)
				}
			}
		})
	}
}

// TestStorageSpaceInfoWhenTheProfileFails checks that a failed profile read
// gives information and no grade.
func TestStorageSpaceInfoWhenTheProfileFails(t *testing.T) {
	r := storageSpace(failingProfile()).Run(context.Background())
	if r.Status != apitypes.DoctorInfo {
		t.Errorf("status = %v, want info", r.Status)
	}
}
