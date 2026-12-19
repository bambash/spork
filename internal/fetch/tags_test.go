package fetch

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompareTags(t *testing.T) {
	// Each list is in order, the oldest first. Tags on one line are equal.
	orders := []struct {
		name  string
		kind  TagKind
		order [][]string
	}{
		{"versions", VersionTags, [][]string{
			{"0.9"},
			{"0.9.1"},
			{"v0.10", "0.10.0", "V0.10.0.0"},
			{"1.0.0-alpha"},
			{"1.0.0-alpha.1"},
			{"1.0.0-alpha.beta"},
			{"1.0.0-beta"},
			{"1.0.0-beta.2"},
			{"1.0.0-beta.11"},
			{"1.0.0-rc.1", "v1.0.0-rc.1", "1.0.0rc.1", "1.0-rc.1"},
			{"1.0.0", "v1.0.0", "1", "v1.0", "1.0.0+build.7", "v01.00.000"},
			{"1.0.1"},
			{"1.2.rc1"},
			{"1.2", "1.2.0"},
			{"1.9.9"},
			{"1.10.0"},
			{"2.0.0-rc1"},
			{"2.0.0"},
			{"2031.03.04"},
			{"99999999999999999999999.0"},
			{"100000000000000000000000.0"},
		}},
		{"builds", BuildTags, [][]string{
			{"b1"},
			{"b99", "B99", "b0099"},
			{"b100"},
			{"b1234"},
			{"b12345"},
			{"b99999999999999999999999"},
		}},
		// A tag of another form is older than every tag of the feed, so it
		// cannot be the newest release. Among themselves such tags compare
		// as text.
		{"tags that are no versions", VersionTags, [][]string{
			{""},
			{"-"},
			{"1.0.0-"},
			{"b"},
			{"b1234"},
			{"b12x"},
			{"b99999"},
			{"beta"},
			{"latest"},
			{"nightly-2031-03-04"},
			{"v"},
			{"vnext"},
			{"0.0.1-alpha"},
			{"0.0.1"},
		}},
		{"tags that are no builds", BuildTags, [][]string{
			{""},
			{"0.0.1"},
			{"1234"},
			{"99999"},
			{"b"},
			{"b12-rc1"},
			{"b12.3"},
			{"b12x"},
			{"build1234"},
			{"latest"},
			{"v0.0.1"},
			{"v99999"},
			{"b0"},
			{"b1"},
		}},
		{"a kind that is none", TagKind(0), [][]string{
			{"1.0.0"},
			{"b1"},
			{"b2"},
			{"v0.1"},
		}},
	}
	sign := func(n int) int {
		switch {
		case n < 0:
			return -1
		case n > 0:
			return 1
		}
		return 0
	}
	for _, tt := range orders {
		t.Run(tt.name, func(t *testing.T) {
			for i, older := range tt.order {
				for j, newer := range tt.order {
					for _, a := range older {
						for _, b := range newer {
							want := sign(i - j)
							if got := sign(CompareTags(tt.kind, a, b)); got != want {
								t.Errorf("CompareTags(%q, %q) = %d, want %d", a, b, got, want)
							}
						}
					}
				}
			}
		})
	}
}

func release(tag string, day int, prerelease bool) Release {
	return Release{Tag: tag, Prerelease: prerelease, PublishedAt: time.Date(2031, time.March, day, 12, 0, 0, 0, time.UTC)}
}

func TestNewest(t *testing.T) {
	versions := []Release{
		release("v1.4.0", 10, false),
		release("v1.5.0-rc.1", 12, true),
		release("v1.3.9", 14, false),
		release("v1.5.0-rc.2", 15, true),
	}
	builds := []Release{
		release("b998", 1, false),
		release("b1002", 2, false),
		release("b999", 3, false),
	}
	tests := []struct {
		name        string
		releases    []Release
		kind        TagKind
		prereleases bool
		want        string
		ok          bool
	}{
		{"prereleases are passed over", versions, VersionTags, false, "v1.4.0", true},
		{"prereleases count", versions, VersionTags, true, "v1.5.0-rc.2", true},
		{"only prereleases, and they are passed over", versions[1:2], VersionTags, false, "", false},
		{"only prereleases, and they count", versions[1:2], VersionTags, true, "v1.5.0-rc.1", true},
		{"no release", nil, VersionTags, true, "", false},
		{"the version counts, whatever the dates say", []Release{
			release("v1.9.0", 20, false),
			release("v1.10.0", 3, false),
			release("v2.0.0", 1, false),
			release("1.9.5", 25, false),
		}, VersionTags, false, "v2.0.0", true},
		{"builds", builds, BuildTags, false, "b1002", true},

		// The publisher forgot the mark, or a forge does not have one.
		{"a candidate without the mark of the publisher", []Release{
			release("1.9.0", 1, false),
			release("2.0.0-rc.1", 2, false),
		}, VersionTags, false, "1.9.0", true},
		{"a beta without the mark of the publisher", []Release{
			release("v1.9.0", 1, false),
			release("v2.0.0-beta", 2, false),
			release("v2.0.0rc1", 3, false),
		}, VersionTags, false, "v1.9.0", true},
		{"a candidate without the mark, and prereleases count", []Release{
			release("1.9.0", 1, false),
			release("2.0.0-rc.1", 2, false),
		}, VersionTags, true, "2.0.0-rc.1", true},
		{"a final version that the publisher marked as a prerelease", []Release{
			release("1.9.0", 1, false),
			release("2.0.0", 2, true),
		}, VersionTags, false, "1.9.0", true},
		{"text after a plus sign is no prerelease", []Release{
			release("1.9.0", 1, false),
			release("2.0.0+build.5", 2, false),
		}, VersionTags, false, "2.0.0+build.5", true},

		// A tag of another form is not a release of the feed.
		{"a stray version in a feed of builds", slices.Concat(builds, []Release{
			release("v0.0.1", 20, false),
			release("99999", 21, false),
			release("latest", 22, false),
		}), BuildTags, false, "b1002", true},
		{"a stray build and a stray name in a feed of versions", slices.Concat(versions, []Release{
			release("b99999", 20, false),
			release("nightly", 21, false),
			release("vnext", 22, false),
		}), VersionTags, false, "v1.4.0", true},
		{"only tags of another form", builds, VersionTags, true, "", false},
		{"a kind that is none", versions, TagKind(0), true, "", false},

		{"the same version twice, the later one", []Release{
			release("1.0.0", 1, false),
			release("v1.0.0", 2, false),
			release("1.0", 1, false),
		}, VersionTags, false, "v1.0.0", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The answer must not depend on the order of the list.
			releases := slices.Clone(tt.releases)
			for range 2 {
				got, ok := Newest(releases, tt.kind, tt.prereleases)
				if ok != tt.ok || got.Tag != tt.want {
					t.Errorf("Newest = %q, %v, want %q, %v", got.Tag, ok, tt.want, tt.ok)
				}
				slices.Reverse(releases)
			}
		})
	}
}

func TestPickAsset(t *testing.T) {
	assets := []Asset{
		{Name: "pear-engine-1.4.0-windows-arm64.zip", URL: "https://downloads.example/1", Size: 100},
		{Name: "pear-engine-1.4.0-windows-arm64.zip.minisig", URL: "https://downloads.example/2", Size: 2},
		{Name: "pear-engine-1.4.0-windows-x64.zip", URL: "https://downloads.example/3", Size: 101},
		{Name: "pear-engine-1.4.0-linux-arm64.tar.gz", URL: "https://downloads.example/4", Size: 102},
		{Name: "SHA256SUMS", URL: "https://downloads.example/5", Size: 3},
		{Name: "abab", URL: "https://downloads.example/6", Size: 4},
	}
	good := []struct {
		pattern string
		want    string
	}{
		{"SHA256SUMS", "SHA256SUMS"},
		{"pear-engine-*-windows-arm64.zip", "pear-engine-1.4.0-windows-arm64.zip"},
		{"*-windows-arm64.zip", "pear-engine-1.4.0-windows-arm64.zip"},
		{"*windows-arm64.zip.minisig", "pear-engine-1.4.0-windows-arm64.zip.minisig"},
		{"pear-engine-1.4.0-linux-*", "pear-engine-1.4.0-linux-arm64.tar.gz"},
		{"SHA*", "SHA256SUMS"},
		{"*SUMS", "SHA256SUMS"},
		{"SHA256SUMS*", "SHA256SUMS"},
		{"ab*ab", "abab"},
	}
	for _, tt := range good {
		got, err := PickAsset(assets, tt.pattern)
		if err != nil {
			t.Errorf("PickAsset(%q): %v", tt.pattern, err)
			continue
		}
		if got.Name != tt.want {
			t.Errorf("PickAsset(%q) = %q, want %q", tt.pattern, got.Name, tt.want)
		}
	}
	if got, _ := PickAsset(assets, "SHA256SUMS"); got != assets[4] {
		t.Errorf("PickAsset returned %+v, want the whole asset %+v", got, assets[4])
	}

	bad := []struct {
		pattern string
		want    error // nil for an error that is not one of the two
	}{
		{"pear-engine-*-macos.zip", ErrNoAsset},
		{"sha256sums", ErrNoAsset},
		{"pear-engine-1.4.0-windows-arm64", ErrNoAsset},
		// The two ends of a pattern must not share letters of the name.
		{"aba*bab", ErrNoAsset},
		{"pear-engine-*", ErrAmbiguousAsset},
		{"*.zip", ErrAmbiguousAsset},
		{"*", ErrAmbiguousAsset},
		{"pear-engine-*-windows-arm64.zip*", nil},
		{"", nil},
		{"pear-*-windows-*.zip", nil},
		{"**", nil},
	}
	for _, tt := range bad {
		got, err := PickAsset(assets, tt.pattern)
		if err == nil {
			t.Errorf("PickAsset(%q) = %q, want an error", tt.pattern, got.Name)
			continue
		}
		if got != (Asset{}) {
			t.Errorf("PickAsset(%q) returned an asset with its error", tt.pattern)
		}
		for _, sentinel := range []error{ErrNoAsset, ErrAmbiguousAsset} {
			if errors.Is(err, sentinel) != errors.Is(tt.want, sentinel) {
				t.Errorf("PickAsset(%q) = %v, want %v", tt.pattern, err, tt.want)
			}
		}
	}

	_, err := PickAsset(assets, "*.zip")
	for _, name := range []string{"pear-engine-1.4.0-windows-arm64.zip", "pear-engine-1.4.0-windows-x64.zip"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error %q does not name %s", err, name)
		}
	}
	if _, err := PickAsset(nil, "*"); !errors.Is(err, ErrNoAsset) {
		t.Errorf("PickAsset on no assets returned %v, want ErrNoAsset", err)
	}
}
