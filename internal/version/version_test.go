package version

import "testing"

func TestInfoString(t *testing.T) {
	tests := []struct {
		name string
		info Info
		want string
	}{
		{"release", Info{Version: "0.1.0", Commit: "0123456789abcdef", OS: "windows", Arch: "arm64"}, "spork 0.1.0 (0123456, windows/arm64)"},
		{"short commit", Info{Version: "0.1.0", Commit: "abc", OS: "linux", Arch: "amd64"}, "spork 0.1.0 (abc, linux/amd64)"},
		{"development", Info{Version: "0.0.0-dev", OS: "windows", Arch: "arm64"}, "spork 0.0.0-dev (windows/arm64)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.info.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestGetFillsRuntime(t *testing.T) {
	info := Get()
	if info.Go == "" || info.OS == "" || info.Arch == "" {
		t.Errorf("Get() left a runtime field empty: %+v", info)
	}
	if info.Version == "" {
		t.Error("Get() returned an empty version")
	}
}

func TestReleasePageURL(t *testing.T) {
	tests := []struct {
		tag  string
		want string
	}{
		{"v0.2.0", "https://github.com/bambash/spork/releases/tag/v0.2.0"},
		{"1.0", "https://github.com/bambash/spork/releases/tag/1.0"},
	}
	for _, tt := range tests {
		if got := ReleasePageURL(tt.tag); got != tt.want {
			t.Errorf("ReleasePageURL(%q) = %q, want %q", tt.tag, got, tt.want)
		}
	}
}

func TestNewIssueURL(t *testing.T) {
	want := "https://github.com/" + ReleaseOwner + "/" + ReleaseRepo + "/issues/new"
	if got := NewIssueURL(); got != want {
		t.Errorf("NewIssueURL() = %q, want %q", got, want)
	}
}
