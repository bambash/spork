package winsys

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The numbers and the names of the fixtures in this file are invented.

const (
	fixtureGiB = 1 << 30
	// fixtureUnit is the control group of the service that runs Spork, as a
	// line of /proc/self/cgroup gives it. Its folders are below fixtureRoot.
	fixtureUnit = "/user.slice/user-1000.slice/user@1000.service/app.slice/example.service"
	// The folders of the groups above the unit, relative to the cgroup root.
	fixtureUser    = "user.slice/user-1000.slice/user@1000.service"
	fixtureApp     = fixtureUser + "/app.slice"
	fixtureService = fixtureApp + "/example.service"
)

// group returns the files of one group with a limit, a use and no file cache.
func group(dir, limit, current string) map[string]string {
	return map[string]string{
		dir + "/memory.max":     limit + "\n",
		dir + "/memory.current": current + "\n",
		dir + "/memory.stat":    "anon 1000\nfile 0\n",
	}
}

// merge adds the entries of each map to one map.
func merge(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// writeCgroupTree writes each file of files under root. A file name holds the
// folders of the tree. A name whose value is "" makes a folder of that name,
// which no read of a file can open.
func writeCgroupTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if text == "" {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeProcCgroup writes the file cgroup of the process pid under procRoot.
func writeProcCgroup(t *testing.T, procRoot, pid, text string) {
	t.Helper()
	dir := filepath.Join(procRoot, pid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cgroup"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadMemoryLimit(t *testing.T) {
	v2Unit := "0::" + fixtureUnit + "\n"
	tests := []struct {
		name      string
		cgroup    string
		files     map[string]string
		wantLimit uint64
		wantAvail uint64
	}{
		{
			name:      "limit on the unit",
			cgroup:    v2Unit,
			files:     group(fixtureService, "8589934592", "1073741824"),
			wantLimit: 8 * fixtureGiB, wantAvail: 7 * fixtureGiB,
		},
		{
			name:   "limit on a parent slice binds too",
			cgroup: v2Unit,
			files: merge(group(fixtureService, "max", "1073741824"),
				group(fixtureApp, "4294967296", "1073741824")),
			wantLimit: 4 * fixtureGiB, wantAvail: 3 * fixtureGiB,
		},
		{
			name:   "the smallest of two limits wins, and the smallest free of two groups",
			cgroup: v2Unit,
			files: merge(group(fixtureService, "8589934592", "1073741824"),
				group(fixtureUser, "6442450944", "5905580032")),
			wantLimit: 6 * fixtureGiB, wantAvail: fixtureGiB / 2,
		},
		{
			name:      "max on every group is no limit",
			cgroup:    v2Unit,
			files:     merge(group(fixtureService, "max", "1"), group(fixtureApp, "max", "1")),
			wantLimit: 0, wantAvail: 0,
		},
		{
			name:      "zero is no limit",
			cgroup:    v2Unit,
			files:     group(fixtureService, "0", "1"),
			wantLimit: 0, wantAvail: 0,
		},
		{
			name:   "zero on the unit does not hide the limit of the parent",
			cgroup: v2Unit,
			files: merge(group(fixtureService, "0", "1"),
				group(fixtureApp, "8589934592", "1073741824")),
			wantLimit: 8 * fixtureGiB, wantAvail: 7 * fixtureGiB,
		},
		{
			name:      "no memory file at all",
			cgroup:    v2Unit,
			files:     map[string]string{},
			wantLimit: 0, wantAvail: 0,
		},
		{
			name:      "the root group",
			cgroup:    "0::/\n",
			files:     map[string]string{"memory.max": "3221225472\n", "memory.current": "1\n", "memory.stat": "file 0\n"},
			wantLimit: 3 * fixtureGiB, wantAvail: 3*fixtureGiB - 1,
		},
		{
			name:      "a path with dots stays under the cgroup root",
			cgroup:    "0::/../../\n",
			files:     map[string]string{"../memory.max": "1073741824\n"},
			wantLimit: 0, wantAvail: 0,
		},
		{
			name:   "a memory.max that cannot be read is no limit of its group",
			cgroup: v2Unit,
			files: merge(map[string]string{fixtureService + "/memory.max": ""},
				group(fixtureApp, "8589934592", "1073741824")),
			wantLimit: 8 * fixtureGiB, wantAvail: 7 * fixtureGiB,
		},
		{
			name:   "a readable limit with an unreadable use still bounds the available memory",
			cgroup: v2Unit,
			files: map[string]string{
				fixtureService + "/memory.max":     "8589934592\n",
				fixtureService + "/memory.current": "",
				fixtureService + "/memory.stat":    "file 0\n",
			},
			wantLimit: 8 * fixtureGiB, wantAvail: 8 * fixtureGiB,
		},
		{
			name:   "a readable limit with an unreadable memory.stat still bounds the available memory",
			cgroup: v2Unit,
			files: map[string]string{
				fixtureService + "/memory.max":     "8589934592\n",
				fixtureService + "/memory.current": "1073741824\n",
				fixtureService + "/memory.stat":    "",
			},
			wantLimit: 8 * fixtureGiB, wantAvail: 8 * fixtureGiB,
		},
		{
			name:   "an unreadable use of one group does not hide a smaller free memory of another",
			cgroup: v2Unit,
			files: merge(map[string]string{
				fixtureService + "/memory.max":     "8589934592\n",
				fixtureService + "/memory.current": "",
			}, group(fixtureApp, "6442450944", "5905580032")),
			wantLimit: 6 * fixtureGiB, wantAvail: fixtureGiB / 2,
		},
		{
			name:      "a folder that does not exist has no limit",
			cgroup:    "0::/missing.slice/example.service\n",
			files:     group(fixtureApp, "4294967296", "1"),
			wantLimit: 0, wantAvail: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			procRoot, cgroupRoot := t.TempDir(), t.TempDir()
			writeProcCgroup(t, procRoot, "self", tt.cgroup)
			writeCgroupTree(t, cgroupRoot, tt.files)
			limit, avail, err := readMemoryLimit(procRoot, cgroupRoot, "self")
			if err != nil {
				t.Fatalf("readMemoryLimit: %v", err)
			}
			if limit != tt.wantLimit || avail != tt.wantAvail {
				t.Errorf("readMemoryLimit = %d, %d; want %d, %d", limit, avail, tt.wantLimit, tt.wantAvail)
			}
		})
	}
}

func TestReadMemoryLimitDoesNotReadOutsideTheRoot(t *testing.T) {
	base := t.TempDir()
	cgroupRoot := filepath.Join(base, "cgroup")
	// A limit above the cgroup root must not count for a path that climbs out.
	writeCgroupTree(t, base, map[string]string{"memory.max": "1073741824\n"})
	procRoot := t.TempDir()
	writeProcCgroup(t, procRoot, "self", "0::/../../../\n")
	limit, _, err := readMemoryLimit(procRoot, cgroupRoot, "self")
	if err != nil {
		t.Fatalf("readMemoryLimit: %v", err)
	}
	if limit != 0 {
		t.Errorf("limit = %d, want no limit: the reader read outside the cgroup root", limit)
	}
}

func TestReadMemoryLimitErrors(t *testing.T) {
	tests := []struct {
		name   string
		cgroup string
		files  map[string]string
	}{
		{"cgroup v1 line", "12:memory:/user.slice\n0::/x\n", nil},
		{"cgroup v1 only", "4:memory,cpu:/user.slice\n", nil},
		{"no version 2 line", "1:name=systemd:/x\n", nil},
		{"a number that does not parse", "0::" + fixtureService + "\n",
			group(fixtureService, "8G", "1")},
		{"a use that does not parse", "0::" + fixtureService + "\n",
			map[string]string{
				fixtureService + "/memory.max":     "8589934592\n",
				fixtureService + "/memory.current": "many\n",
				fixtureService + "/memory.stat":    "file 0\n",
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			procRoot, cgroupRoot := t.TempDir(), t.TempDir()
			writeProcCgroup(t, procRoot, "self", tt.cgroup)
			writeCgroupTree(t, cgroupRoot, tt.files)
			_, _, err := readMemoryLimit(procRoot, cgroupRoot, "self")
			if err == nil {
				t.Fatal("readMemoryLimit gave no error")
			}
			for _, secret := range []string{"8G", "many", fixtureService, cgroupRoot} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error %q holds %q, which is content or a path", err, secret)
				}
			}
		})
	}
}

func TestReadMemoryLimitMissingProcess(t *testing.T) {
	if _, _, err := readMemoryLimit(t.TempDir(), t.TempDir(), "4242"); err == nil {
		t.Error("readMemoryLimit gave no error for a process without a cgroup file")
	}
}

func TestCgroupV2Path(t *testing.T) {
	got, err := cgroupV2Path("0::/user.slice/x.service\r\n")
	if err != nil || got != "/user.slice/x.service" {
		t.Errorf("cgroupV2Path = %q, %v; want the path", got, err)
	}
	if _, err := cgroupV2Path("0::/a\n1:cpu,memory:/b\n"); !errors.Is(err, errCgroupV1) {
		t.Errorf("hybrid with a memory controller: error = %v, want errCgroupV1", err)
	}
}

func TestGroupFolders(t *testing.T) {
	root := filepath.Join("r", "cgroup")
	got := groupFolders(root, "/a/b")
	want := []string{
		filepath.Join(root, "a", "b"),
		filepath.Join(root, "a"),
		root,
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("groupFolders = %v, want %v", got, want)
	}
	if got := groupFolders(root, "/"); len(got) != 1 || got[0] != root {
		t.Errorf("groupFolders of the root = %v, want the root only", got)
	}
}

func TestFreeUnderLimit(t *testing.T) {
	tests := []struct {
		name    string
		limit   uint64
		current uint64
		stat    cgroupStat
		want    uint64
	}{
		{
			name:  "clean cache is free, locked memory is not",
			limit: 9 * fixtureGiB, current: 8 * fixtureGiB,
			stat: cgroupStat{file: 5 * fixtureGiB, shmem: fixtureGiB},
			// The cache that counts is file less shmem: 4 GiB. Free is 9 - (8 - 4) = 5 GiB,
			// less the part that is kept back: min(4/2 GiB, 9/64 GiB).
			want: 5*fixtureGiB - 9*fixtureGiB/64,
		},
		{
			name:  "dirty pages are not free",
			limit: 9 * fixtureGiB, current: 8 * fixtureGiB,
			// Without the dirty part the free memory would be 6 GiB less the reserve.
			stat: cgroupStat{file: 5 * fixtureGiB, fileDirty: fixtureGiB},
			want: 5*fixtureGiB - 9*fixtureGiB/64,
		},
		{
			name:  "no cache: free is the limit less the use",
			limit: 9 * fixtureGiB, current: 8 * fixtureGiB,
			want: fixtureGiB,
		},
		{
			name:  "use above the limit leaves nothing",
			limit: 4 * fixtureGiB, current: 5 * fixtureGiB,
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := freeUnderLimit(tt.limit, tt.current, tt.stat); got != tt.want {
				t.Errorf("freeUnderLimit = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestMemoryFromProcWithCgroupLimit(t *testing.T) {
	const gib = fixtureGiB
	meminfo := "MemTotal: 33554432 kB\nMemAvailable: 25165824 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n" +
		"CommitLimit: 25367150 kB\nCommitted_AS: 30000000 kB\n"
	tests := []struct {
		name      string
		cgroup    string
		files     map[string]string
		wantLimit uint64
		wantRead  bool
	}{
		{"a limit is read", "0::" + fixtureService + "\n", group(fixtureService, "9663676416", "1"), 9 * gib, true},
		{"a limit above the RAM is no limit", "0::" + fixtureService + "\n", group(fixtureService, "68719476736", "1"), 0, true},
		{"cgroup v1 gives no limit and no error", "1:memory:/x\n", nil, 0, false},
		{"a number that does not parse gives no limit", "0::" + fixtureService + "\n", group(fixtureService, "9G", "1"), 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			procRoot, cgroupRoot := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(procRoot, meminfoFile), []byte(meminfo), 0o644); err != nil {
				t.Fatal(err)
			}
			writeProcCgroup(t, procRoot, "4242", tt.cgroup)
			writeCgroupTree(t, cgroupRoot, tt.files)
			got, err := memoryFromProc(procRoot, cgroupRoot, "4242")
			if err != nil {
				t.Fatalf("memoryFromProc: %v", err)
			}
			if got.Linux == nil || got.Linux.LimitRead != tt.wantRead || got.Linux.LimitBytes != tt.wantLimit {
				t.Errorf("Linux = %+v, want LimitRead %v and LimitBytes %d", got.Linux, tt.wantRead, tt.wantLimit)
			}
			if got.PhysicalTotalBytes != 33554432*1024 {
				t.Errorf("PhysicalTotalBytes = %d: the system counter must not change", got.PhysicalTotalBytes)
			}
		})
	}
}

// TestReadMemoryLimitPageCache checks that each counter of memory.stat that
// the free memory uses changes the result. A typo in a key name would leave a
// counter at zero, and the result would differ from the one here.
func TestReadMemoryLimitPageCache(t *testing.T) {
	const reserve = 9 * fixtureGiB / 64 // min(reclaimable/2, limit/64) for a limit of 9 GiB
	tests := []struct {
		name string
		stat string
		want uint64
	}{
		{
			name: "shmem is not cache",
			stat: "file 5368709120\nshmem 1073741824\n",
			want: 5*fixtureGiB - reserve,
		},
		{
			name: "inactive_file counts when it is the larger",
			stat: "file 3221225472\nshmem 1073741824\ninactive_file 2684354560\n",
			// The cache is max(3 GiB - 1 GiB, 2.5 GiB) = 2.5 GiB: free is 9 - (8 - 2.5) = 3.5 GiB.
			want: 7*fixtureGiB/2 - reserve,
		},
		{
			name: "dirty pages are not free",
			stat: "file 5368709120\nfile_dirty 1073741824\n",
			want: 5*fixtureGiB - reserve,
		},
		{
			name: "written-back pages are not free",
			stat: "file 5368709120\nfile_writeback 1073741824\n",
			want: 5*fixtureGiB - reserve,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			procRoot, cgroupRoot := t.TempDir(), t.TempDir()
			writeProcCgroup(t, procRoot, "self", "0::"+fixtureService+"\n")
			writeCgroupTree(t, cgroupRoot, map[string]string{
				fixtureService + "/memory.max":     "9663676416\n",
				fixtureService + "/memory.current": "8589934592\n",
				fixtureService + "/memory.stat":    tt.stat,
			})
			_, avail, err := readMemoryLimit(procRoot, cgroupRoot, "self")
			if err != nil {
				t.Fatalf("readMemoryLimit: %v", err)
			}
			if avail != tt.want {
				t.Errorf("available = %d, want %d", avail, tt.want)
			}
		})
	}
}
