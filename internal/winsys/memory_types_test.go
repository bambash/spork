package winsys

import (
	"math"
	"slices"
	"testing"
)

// The drive letters, folders and sizes in this file are invented.

func TestParsePagingFile(t *testing.T) {
	const megabyte = 1 << 20
	tests := []struct {
		name  string
		entry string
		want  PageFileSetting
	}{
		{
			name:  "a path and two sizes",
			entry: `K:\pagefile.sys 4096 8192`,
			want:  PageFileSetting{Path: `K:\pagefile.sys`, InitialBytes: 4096 * megabyte, MaximumBytes: 8192 * megabyte},
		},
		{
			name:  "Windows chooses the drive and the size",
			entry: `?:\pagefile.sys`,
			want:  PageFileSetting{Path: `?:\pagefile.sys`},
		},
		{
			name:  "a path without sizes",
			entry: `K:\pagefile.sys`,
			want:  PageFileSetting{Path: `K:\pagefile.sys`},
		},
		{
			name:  "zero for both sizes",
			entry: `R:\pagefile.sys 0 0`,
			want:  PageFileSetting{Path: `R:\pagefile.sys`},
		},
		{
			name:  "a path with a space",
			entry: `R:\swap files\pagefile.sys 1024 2048`,
			want:  PageFileSetting{Path: `R:\swap files\pagefile.sys`, InitialBytes: 1024 * megabyte, MaximumBytes: 2048 * megabyte},
		},
		{
			name:  "a path with a space and no sizes",
			entry: `R:\swap files\pagefile.sys`,
			want:  PageFileSetting{Path: `R:\swap files\pagefile.sys`},
		},
		{
			name:  "more than one space between the fields",
			entry: `K:\pagefile.sys   512  768`,
			want:  PageFileSetting{Path: `K:\pagefile.sys`, InitialBytes: 512 * megabyte, MaximumBytes: 768 * megabyte},
		},
		{
			name:  "spaces around the entry",
			entry: `  K:\pagefile.sys 16 32  `,
			want:  PageFileSetting{Path: `K:\pagefile.sys`, InitialBytes: 16 * megabyte, MaximumBytes: 32 * megabyte},
		},
		{
			name:  "one number is not a pair of sizes",
			entry: `K:\pagefile.sys 4096`,
			want:  PageFileSetting{Path: `K:\pagefile.sys 4096`},
		},
		{
			name:  "a size with a sign is not a number here",
			entry: `K:\pagefile.sys -1 +2`,
			want:  PageFileSetting{Path: `K:\pagefile.sys -1 +2`},
		},
		{
			name:  "the largest sizes that fit",
			entry: `K:\pagefile.sys 17592186044415 17592186044415`,
			want:  PageFileSetting{Path: `K:\pagefile.sys`, InitialBytes: math.MaxUint64 - megabyte + 1, MaximumBytes: math.MaxUint64 - megabyte + 1},
		},
		{
			name:  "an empty entry",
			entry: ``,
			want:  PageFileSetting{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parsePagingFile(tt.entry)
			if err != nil {
				t.Fatalf("parsePagingFile(%q): %v", tt.entry, err)
			}
			if got != tt.want {
				t.Errorf("parsePagingFile(%q) = %+v, want %+v", tt.entry, got, tt.want)
			}
		})
	}
}

func TestParsePagingFileRefusesASizeThatDoesNotFit(t *testing.T) {
	bad := []string{
		// 2^44 megabytes are 2^64 bytes.
		`K:\pagefile.sys 17592186044416 17592186044416`,
		`K:\pagefile.sys 1 17592186044416`,
		// More than a 64-bit number of megabytes.
		`K:\pagefile.sys 99999999999999999999 1`,
		`K:\pagefile.sys 1 99999999999999999999`,
	}
	for _, entry := range bad {
		if got, err := parsePagingFile(entry); err == nil {
			t.Errorf("parsePagingFile(%q) = %+v, and no error", entry, got)
		}
	}
}

func TestParsePagingFiles(t *testing.T) {
	const megabyte = 1 << 20
	sized := PageFileSetting{Path: `K:\pagefile.sys`, InitialBytes: 16 * megabyte, MaximumBytes: 32 * megabyte}
	anyDrive := PageFileSetting{Path: `?:\pagefile.sys`}
	tests := []struct {
		name    string
		entries []string
		want    []PageFileSetting
	}{
		{"no entry", nil, nil},
		{"one empty entry", []string{""}, nil},
		{"only blanks", []string{"   ", "\t", " \t "}, nil},
		{"one real entry", []string{`K:\pagefile.sys 16 32`}, []PageFileSetting{sized}},
		{
			"an empty entry between two real ones",
			[]string{`K:\pagefile.sys 16 32`, "", `?:\pagefile.sys`},
			[]PageFileSetting{sized, anyDrive},
		},
		{
			"blank entries around a real one",
			[]string{" ", `?:\pagefile.sys`, ""},
			[]PageFileSetting{anyDrive},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parsePagingFiles(tt.entries)
			if err != nil {
				t.Fatalf("parsePagingFiles(%q): %v", tt.entries, err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("parsePagingFiles(%q) = %+v, want %+v", tt.entries, got, tt.want)
			}
			// No setting of the result reads as a page file without a path.
			for _, setting := range got {
				if setting.Path == "" {
					t.Errorf("parsePagingFiles(%q) holds a setting without a path: %+v", tt.entries, setting)
				}
			}
		})
	}
}

func TestParsePagingFilesRefusesASizeThatDoesNotFit(t *testing.T) {
	entries := []string{`?:\pagefile.sys`, `K:\pagefile.sys 1 17592186044416`}
	if got, err := parsePagingFiles(entries); err == nil {
		t.Errorf("parsePagingFiles(%q) = %+v, and no error", entries, got)
	}
}

func TestWin32Paths(t *testing.T) {
	tests := []struct {
		name    string
		entries []string
		want    []string
	}{
		{"no entry", nil, nil},
		{"one empty entry", []string{""}, nil},
		{"only blanks", []string{"  ", "\t"}, nil},
		{"one path in the form of the kernel", []string{`\??\K:\pagefile.sys`}, []string{`K:\pagefile.sys`}},
		{
			"an empty entry between two real ones",
			[]string{`\??\K:\pagefile.sys`, "", `\??\R:\swap files\pagefile.sys`},
			[]string{`K:\pagefile.sys`, `R:\swap files\pagefile.sys`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := win32Paths(tt.entries); !slices.Equal(got, tt.want) {
				t.Errorf("win32Paths(%q) = %q, want %q", tt.entries, got, tt.want)
			}
		})
	}
}

func TestPageFileSettingSystemManaged(t *testing.T) {
	tests := []struct {
		setting PageFileSetting
		want    bool
	}{
		{PageFileSetting{Path: `?:\pagefile.sys`}, true},
		{PageFileSetting{Path: `K:\pagefile.sys`}, true},
		{PageFileSetting{Path: `K:\pagefile.sys`, InitialBytes: 1 << 30, MaximumBytes: 1 << 31}, false},
		{PageFileSetting{Path: `K:\pagefile.sys`, MaximumBytes: 1 << 31}, false},
	}
	for _, tt := range tests {
		if got := tt.setting.SystemManaged(); got != tt.want {
			t.Errorf("%+v: SystemManaged() = %v, want %v", tt.setting, got, tt.want)
		}
	}
}

func TestPageFileSettingAnyDrive(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{`?:\pagefile.sys`, true},
		{`K:\pagefile.sys`, false},
		{`K:\what?\pagefile.sys`, false},
		{``, false},
	}
	for _, tt := range tests {
		if got := (PageFileSetting{Path: tt.path}).AnyDrive(); got != tt.want {
			t.Errorf("path %q: AnyDrive() = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestWin32Path(t *testing.T) {
	tests := []struct {
		kernelPath string
		want       string
	}{
		{`\??\K:\pagefile.sys`, `K:\pagefile.sys`},
		{`K:\pagefile.sys`, `K:\pagefile.sys`},
		{`\??\R:\swap files\pagefile.sys`, `R:\swap files\pagefile.sys`},
		{``, ``},
	}
	for _, tt := range tests {
		if got := win32Path(tt.kernelPath); got != tt.want {
			t.Errorf("win32Path(%q) = %q, want %q", tt.kernelPath, got, tt.want)
		}
	}
}

func TestMultiply(t *testing.T) {
	tests := []struct {
		a, b     uint64
		want     uint64
		wantFits bool
	}{
		{0, math.MaxUint64, 0, true},
		{3, 4096, 12288, true},
		{1 << 32, 1 << 31, 1 << 63, true},
		{math.MaxUint64, 1, math.MaxUint64, true},
		{1 << 32, 1 << 32, 0, false},
		{math.MaxUint64, 2, 0, false},
	}
	for _, tt := range tests {
		got, fits := multiply(tt.a, tt.b)
		if fits != tt.wantFits {
			t.Errorf("multiply(%d, %d): fits = %v, want %v", tt.a, tt.b, fits, tt.wantFits)
			continue
		}
		if fits && got != tt.want {
			t.Errorf("multiply(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}
