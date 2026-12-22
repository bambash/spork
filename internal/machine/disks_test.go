package machine

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

func TestVolumeName(t *testing.T) {
	tests := []struct{ goos, path, want string }{
		{"windows", `K:\spork-home`, "K:"},
		{"windows", `k:\spork-home\models`, "K:"},
		{"windows", `K:/spork-home`, "K:"},
		{"windows", `K:`, "K:"},
		{"windows", `\\example-server\models\gguf`, `\\example-server\models`},
		{"windows", `//example-server/models/gguf`, `\\example-server\models`},
		{"windows", `\\example-server\models`, `\\example-server\models`},
		{"windows", `\\?\K:\spork-home`, "K:"},
		{"windows", `\\?\UNC\example-server\models\gguf`, `\\example-server\models`},
		{"windows", `\\?\Volume{00000000-0000-0000-0000-000000000000}\folder`, `\\?\Volume{00000000-0000-0000-0000-000000000000}`},
		{"windows", `\\example-server`, ""},
		{"windows", `\\example-server\`, ""},
		{"windows", `\\?\`, ""},
		{"windows", `relative\folder`, ""},
		{"windows", `\rooted`, ""},
		{"windows", `1:\folder`, ""},
		{"windows", ``, ""},
		// A path with one leading slash is not a full path on Windows.
		{"windows", `/srv/example-models`, ""},
		{"windows", `/`, ""},
		{"linux", `/srv/example-models`, "/"},
		{"linux", `/`, "/"},
		{"linux", `//srv/x`, "/"},
		{"linux", `relative/x`, ""},
		{"linux", ``, ""},
	}
	for _, tt := range tests {
		if got := volumeName(tt.goos, tt.path); got != tt.want {
			t.Errorf("volumeName(%q, %q) = %q, want %q", tt.goos, tt.path, got, tt.want)
		}
	}
}

func TestFoldersFrom(t *testing.T) {
	extra := []string{extraFolder}
	got := FoldersFrom(config.Layout{Home: homeFolder}, config.Models{Dir: modelsFolder, ExtraDirs: extra})
	extra[0] = "changed"
	if got.Home != homeFolder || got.Models != modelsFolder || len(got.ExtraModels) != 1 || got.ExtraModels[0] != extraFolder {
		t.Errorf("FoldersFrom = %+v", got)
	}
	list := Folders{Home: "H", ExtraModels: []string{"X", "", "Y"}}.list()
	want := []DiskFolder{{Role: FolderHome, Path: "H"}, {Role: FolderExtraModels, Path: "X"}, {Role: FolderExtraModels, Path: "Y"}}
	if len(list) != len(want) {
		t.Fatalf("list = %+v, want %+v", list, want)
	}
	for i := range want {
		if list[i] != want[i] {
			t.Errorf("list[%d] = %+v, want %+v", i, list[i], want[i])
		}
	}
}

func diskReader(facts *fakeFacts, folders Folders) *Reader {
	reader := newTestReader(facts, &fakeTool{output: referenceListing}, folders)
	reader.diskTimeout = 100 * time.Millisecond
	return reader
}

// TestDisksOfALinuxSystem gives the two Linux folders the sizes of one file
// system, and then sizes of two file systems. The folders are invented.
func TestDisksOfALinuxSystem(t *testing.T) {
	const home, models = "/example/home/spork", "/example/models"
	big := winsys.DiskSpace{FreeBytes: 100 << 30, TotalBytes: 900 << 30}
	tests := []struct {
		name   string
		models winsys.DiskSpace
		disks  int
	}{
		{"two folders on one file system", big, 1},
		{"equal sizes and other free space", winsys.DiskSpace{FreeBytes: 40 << 30, TotalBytes: 900 << 30}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facts := &fakeFacts{disks: map[string]winsys.DiskSpace{home: big, models: tt.models}}
			folders := Folders{Home: home, Models: models}
			reader := diskReader(facts, folders)
			reader.deps.GOOS = "linux"
			disks, without := reader.disks(context.Background(), folders.list())
			if len(without) != 0 {
				t.Errorf("folders without a disk = %+v", without)
			}
			if len(disks) != tt.disks {
				t.Fatalf("Disks = %+v, want %d disks", disks, tt.disks)
			}
			for _, disk := range disks {
				if disk.Name != "/" {
					t.Errorf("disk name = %q, want /", disk.Name)
				}
			}
		})
	}
}

func TestDisksOfOneDriveAreOneDisk(t *testing.T) {
	got := mustRead(t, diskReader(sparkFacts(), sparkFolders()))
	checkProfile(t, got)
	if len(got.Disks) != 3 || len(got.Disks[1].Folders) != 2 {
		t.Fatalf("Disks = %+v, want three disks and two folders on the second", got.Disks)
	}
}

// A volume that is mounted in a folder of a drive has the name of the drive
// and another size. It is a disk of its own.
func TestDisksWithAnotherSizeOnTheSameDriveName(t *testing.T) {
	facts := sparkFacts()
	facts.disks[extraFolder] = winsys.DiskSpace{FreeBytes: uint64(gib), TotalBytes: uint64(10 * gib)}
	got := mustRead(t, diskReader(facts, sparkFolders()))
	checkProfile(t, got)
	if len(got.Disks) != 4 {
		t.Errorf("Disks = %+v, want four disks", got.Disks)
	}
}

func TestDisksThatCannotBeRead(t *testing.T) {
	tests := []struct {
		name string
		edit func(*fakeFacts)
		want AbsentCode
	}{
		{"a folder that is not there", func(f *fakeFacts) { delete(f.disks, modelsFolder) }, AbsentNotFound},
		{"a refusal", func(f *fakeFacts) { f.diskErrs[modelsFolder] = systemError("Example refusal.") }, AbsentReadFailed},
		{"a size of zero", func(f *fakeFacts) { f.disks[modelsFolder] = winsys.DiskSpace{} }, AbsentReadFailed},
		{"more free than total", func(f *fakeFacts) {
			f.disks[modelsFolder] = winsys.DiskSpace{FreeBytes: 5, TotalBytes: 4}
		}, AbsentReadFailed},
		{"a size that does not fit", func(f *fakeFacts) {
			f.disks[modelsFolder] = winsys.DiskSpace{FreeBytes: 1, TotalBytes: 1 << 63}
		}, AbsentReadFailed},
		{"a disk that does not answer", func(f *fakeFacts) { f.diskHold[modelsFolder] = make(chan struct{}) }, AbsentTimedOut},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facts := sparkFacts()
			facts.diskErrs, facts.diskHold = map[string]error{}, map[string]chan struct{}{}
			tt.edit(facts)
			defer func() {
				for _, hold := range facts.diskHold {
					close(hold)
				}
			}()
			got := mustRead(t, diskReader(facts, sparkFolders()))
			checkProfile(t, got)
			if len(got.FoldersWithoutDisk) != 1 || got.FoldersWithoutDisk[0].Path != modelsFolder ||
				got.FoldersWithoutDisk[0].Absent.Code != tt.want {
				t.Errorf("FoldersWithoutDisk = %+v, want %s with the code %q", got.FoldersWithoutDisk, modelsFolder, tt.want)
			}
			if len(got.Disks) != 3 {
				t.Errorf("Disks = %d, want the disks of the other folders to stay", len(got.Disks))
			}
		})
	}
}

func TestDiskOfAFolderWithoutAVolume(t *testing.T) {
	facts := sparkFacts()
	facts.disks[`relative\folder`] = winsys.DiskSpace{FreeBytes: 1, TotalBytes: 2}
	got := mustRead(t, diskReader(facts, Folders{Home: `relative\folder`}))
	checkProfile(t, got)
	if len(got.Disks) != 0 || len(got.FoldersWithoutDisk) != 1 || got.FoldersWithoutDisk[0].Absent.Code != AbsentReadFailed {
		t.Errorf("got %+v and %+v, want the folder without a disk", got.Disks, got.FoldersWithoutDisk)
	}
}

func TestDiskReadsEndWithTheContext(t *testing.T) {
	facts := sparkFacts()
	hold := make(chan struct{})
	defer close(hold)
	facts.diskHold = map[string]chan struct{}{homeFolder: hold}
	reader := diskReader(facts, sparkFolders())
	reader.diskTimeout = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := reader.Read(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Read error = %v, want the end of the context", err)
	}
}
