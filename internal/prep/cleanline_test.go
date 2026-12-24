package prep

import (
	"strings"
	"testing"
)

func TestCleanLine(t *testing.T) {
	win := newLineCleaner(true, folderName{`C:\models\Example-27B-NVFP4`, "the source folder"})
	posix := newLineCleaner(false, folderName{"/data/models/Example-27B-NVFP4", "the source folder"})
	unc := newLineCleaner(true, folderName{`\\server\share\models\Example-27B-NVFP4`, "the source folder"})
	spaced := newLineCleaner(true, folderName{`C:\my models\Example-27B-NVFP4`, "the source folder"})
	twoFolders := newLineCleaner(true,
		folderName{`C:\models\Example-27B-NVFP4`, "the source folder"},
		folderName{`C:\models\Example-27B-NVFP4\work`, "the work folder"})
	tests := []struct {
		name   string
		c      lineCleaner
		in     string
		want   string
		wantOK bool
	}{
		{"known folder with a file", win, `C:\models\Example-27B-NVFP4\config.json not found`, "config.json not found", true},
		{"known folder in quotes with doubled backslashes", win, `'C:\\models\\Example-27B-NVFP4\\config.json' not found`, `'config.json' not found`, true},
		{"known folder in lower case, fold on", win, `c:\models\example-27b-nvfp4\config.json not found`, "config.json not found", true},
		{"known folder in lower case, fold off", posix, `/data/models/example-27b-nvfp4/config.json not found`, "", false},
		{"known folder with a message", win, `C:\models\Example-27B-NVFP4: no model-NNNNN-of-NNNNN.safetensors shards`, "the source folder: no model-NNNNN-of-NNNNN.safetensors shards", true},
		{"known folder with a tensors folder", win, `C:\models\Example-27B-NVFP4\tensors\model-1-of-2.safetensors: x`, "tensors/model-1-of-2.safetensors: x", true},
		{"known folder with a space", spaced, `C:\my models\Example-27B-NVFP4\x.json: bad`, "x.json: bad", true},
		{"unknown folder with a space", spaced, `C:\my models\spare\x.json: bad`, "", false},
		{"known folder twice in one line", win, `C:\models\Example-27B-NVFP4\a.json and C:\models\Example-27B-NVFP4\b.json`, "a.json and b.json", true},
		{"forward-slash form of a Windows folder", win, `C:/models/Example-27B-NVFP4/x.json`, "x.json", true},
		{"UNC form of a known folder", unc, `\\server\share\models\Example-27B-NVFP4\x.json: bad`, "x.json: bad", true},
		{"line that is only a known folder", win, `C:\models\Example-27B-NVFP4`, "the source folder", true},
		{"nested known folder keeps its own words", twoFolders, `C:\models\Example-27B-NVFP4\work`, "the work folder", true},
		{"outer known folder keeps its words beside the nested one", twoFolders, `C:\models\Example-27B-NVFP4\y.json`, "y.json", true},
		{"sibling folder with a suffix", win, `C:\models\Example-27B-NVFP4-2\x.json`, "", false},
		{"sibling folder with a space and a name", win, `convert: C:\models\Example-27B-NVFP4 - Jane Doe: not a directory`, "", false},
		{"sibling folder with a space, forward slashes", win, `C:/models/Example-27B-NVFP4 old jane/x.json`, "", false},
		{"sibling folder with a space, posix", posix, `/data/models/Example-27B-NVFP4 old jane/x.json: bad`, "", false},
		{"sibling folder with a plus, posix", posix, `/data/models/Example-27B-NVFP4+jane/x.json: bad`, "", false},
		{"relative folder with a space after the known folder", win, `C:\models\Example-27B-NVFP4\sub dir\x.json`, "", false},
		{"relative folder with a space, forward slash", win, `C:\models\Example-27B-NVFP4\sub dir/x.json`, "", false},
		{"relative folder with a space, posix", posix, `/data/models/Example-27B-NVFP4/sub dir/x.json`, "", false},
		{"relative folder in the list ends with a colon", win, `C:\models\Example-27B-NVFP4\sub: x`, "sub: x", true},
		{"known folder before a comma", win, `C:\models\Example-27B-NVFP4, then`, "the source folder, then", true},
		{"other drive", win, `D:\spare\x`, "", false},
		{"UNC path of another share", win, `\\server\share\x`, "", false},
		{"POSIX path", win, `/home/someone/x`, "", false},
		{"home folder path", win, `~/x`, "", false},
		{"step to the parent of the known folder", win, `C:\models\Example-27B-NVFP4/../x`, "", false},
		{"tab", win, "a\tb", "", false},
		{"escape that is not a colour code", win, "\x1b[2J bad", "", false},
		{"non-ASCII letter", win, "é is bad", "", false},
		{"colour code alone", win, "\x1b[31m\x1b[0m", "", true},
		{"a folder name with a slash between two names stays", posix, "vision/mmproj is short", "vision/mmproj is short", true},
		{"converter line with a count of tensors stays whole", posix, "convert: checkpoint is missing 15 tensors: mtp.fc.weight and 14 more", "convert: checkpoint is missing 15 tensors: mtp.fc.weight and 14 more", true},
		{"zero cleaner drops a path", lineCleaner{}, `C:\models\Example-27B-NVFP4\x.json`, "", false},
		{"zero cleaner keeps plain text", lineCleaner{}, "plain text", "plain text", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.c.clean(tt.in)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("clean(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestReasonIsCut(t *testing.T) {
	long := strings.Repeat("ab ", 134)
	got := lineCleaner{}.reason(long)
	if len(got) != maxTailLine || !strings.HasSuffix(got, "...") {
		t.Fatalf("reason has %d characters and ends %q; want %d characters ending in ...", len(got), got[len(got)-3:], maxTailLine)
	}
	if got := (lineCleaner{}).reason(`C:\models\x.json`); got != "" {
		t.Errorf("reason of a path = %q, want empty", got)
	}
}
