package enginemgr

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// seamChannel is the Basalt channel with the behaviour that the seam adds, so
// that a test reaches the shared install flow with each part of the seam.
type seamChannel struct {
	basaltChannel
	// extras are the extra archives that Resolve adds to the archive.
	extras []ArchiveFile
	// noSource makes the channel state no checksum source.
	noSource bool
	// complete is what CheckComplete returns.
	complete error
	// noEnv makes the copy need no Python environment.
	noEnv bool
	// buildTags makes the channel take build tags such as "b13559" as
	// versions, and ignore the pre-release mark of the publisher.
	buildTags bool
}

func (c seamChannel) ChecksumSource(repo Repo) string {
	if c.noSource {
		return ""
	}
	return c.basaltChannel.ChecksumSource(repo)
}

func (c seamChannel) NeedsEnvironment() bool { return !c.noEnv }

func (c seamChannel) CheckComplete(string) error { return c.complete }

func (c seamChannel) ReleaseVersion(repo Repo, r fetch.Release) (string, bool, bool) {
	if !c.buildTags {
		return c.basaltChannel.ReleaseVersion(repo, r)
	}
	if !buildPattern.MatchString(r.Tag) {
		return "", false, false
	}
	return r.Tag, strings.Contains(r.Tag, "-"), true
}

func (c seamChannel) Resolve(ctx context.Context, client *fetch.Client, repo Repo, version, platform string) (Archive, error) {
	a, err := c.basaltChannel.Resolve(ctx, client, repo, version, platform)
	if err != nil {
		return Archive{}, err
	}
	a.Extras = c.extras
	return a, nil
}

// basaltOf returns the Basalt channel of the fixture.
func (fx *fixture) basaltOf() basaltChannel {
	return fx.opts.Channels[0].(basaltChannel)
}

// extraOf serves the extra archive data under name and returns it as an
// ArchiveFile whose SHA-256 is sum.
func (fx *fixture) extraOf(name string, data []byte, sum string) ArchiveFile {
	fx.setFile(assetPath(testVersion, name), data)
	return ArchiveFile{Name: name, URL: fx.srv.URL + assetPath(testVersion, name), Size: int64(len(data)), SHA256: sum}
}

func TestValidVersionTakesBuildTags(t *testing.T) {
	long := "b" + strings.Repeat("1", 64)
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"1.2.3", true},
		{"1.2.3-rc.1", true},
		{"b13559", true},
		{"b13171-mix-ed41b12", true},
		{"b", false},
		{"B1", false},
		{"b1/..", false},
		{"..", false},
		{"b1-", false},
		{"b1-a-b-c-d-e", false},
		{long, false},
		{"v1.2.3", false},
	} {
		if got := ValidVersion(tc.v); got != tc.want {
			t.Errorf("ValidVersion(%q) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

func TestReleasesUsesTheVersionRuleOfTheChannel(t *testing.T) {
	fx := newFixture(t)
	fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), buildTags: true}}
	feed := []map[string]any{
		{"tag_name": "b13559", "published_at": "2026-03-01T00:00:00Z", "prerelease": true, "assets": []map[string]any{}},
		{"tag_name": "b13171-mix-ed41b12", "published_at": "2026-02-01T00:00:00Z", "assets": []map[string]any{}},
		{"tag_name": "v1.2.0", "published_at": "2026-01-01T00:00:00Z", "assets": []map[string]any{}},
		{"tag_name": "bx", "published_at": "2026-01-01T00:00:00Z", "assets": []map[string]any{}},
	}
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	fx.setFile(feedPath, body)
	in := fx.installer()
	out, err := in.Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range out.Releases {
		got = append(got, r.Version)
		if r.Version == "b13559" && r.Prerelease {
			t.Errorf("b13559 is a pre-release, but the channel ignores the publisher's mark")
		}
	}
	if want := []string{"b13559", "b13171-mix-ed41b12"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("releases = %v, want %v: a foreign tag is left out", got, want)
	}
}

func TestInstallWithoutAVersionTakesTheNewestOfTheRepository(t *testing.T) {
	fx := newFixture(t)
	fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), buildTags: true}}
	feed := []map[string]any{
		{"tag_name": "b13171", "published_at": "2026-02-01T00:00:00Z", "assets": []map[string]any{}},
		{"tag_name": "b13559", "published_at": "2026-03-01T00:00:00Z", "assets": []map[string]any{}},
		{"tag_name": "v1.9.0", "published_at": "2026-04-01T00:00:00Z", "assets": []map[string]any{}},
	}
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	fx.setFile(feedPath, body)
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// The job then fails at the release step: this test names no archive.
	if job.Version != "b13559" {
		t.Errorf("version = %q, want b13559: the newest build of the repository by publication", job.Version)
	}
	fx.wait()
}

func TestInstallRefusesAVersionTheChannelDoesNotHave(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	_, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: "b13559"})
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != apitypes.CodeEngineVersionInvalid {
		t.Errorf("err = %v, want %s: Basalt has no build tags", err, apitypes.CodeEngineVersionInvalid)
	}
}

func TestInstallChecksEachExtraArchive(t *testing.T) {
	fx := newFixture(t)
	extra := fx.extraOf("cudart-extra.zip", zipOf(t, map[string]string{"cudart64_13.dll": "invented runtime"}), sumHex([]byte("other bytes")))
	fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), extras: []ArchiveFile{extra}}}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureHashMismatch || end.FailedStep != apitypes.EngineInstallStepDownload {
		t.Errorf("state %s, step %s, code %s; want failed at download with hash_mismatch", end.State, end.FailedStep, end.Code)
	}
	fx.assertNothingLeft()
}

func TestInstallRefusesAFileWithoutAChecksumSource(t *testing.T) {
	fx := newFixture(t)
	fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), noSource: true}}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureChecksumMissing || end.FailedStep != apitypes.EngineInstallStepRelease {
		t.Errorf("state %s, step %s, code %s; want failed at release with checksum_missing", end.State, end.FailedStep, end.Code)
	}
	if n := fx.hitsOf(assetPath(testVersion, basalt.ArchiveName(testVersion, testPlatform))); n != 0 {
		t.Errorf("the archive was requested %d times, want none", n)
	}
	fx.assertNothingLeft()
}

func TestUnpackPutsTheFilesOfAnExtraBesideTheProgram(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		// placed is the file that must sit in the bin folder, or "" when the
		// install must fail with layout_wrong.
		placed string
	}{
		{"files at the top", map[string]string{"cudart64_13.dll": "invented"}, "cudart64_13.dll"},
		{"files in one folder", map[string]string{"runtime/cudart64_13.dll": "invented"}, "cudart64_13.dll"},
		{"a name clash with the program", map[string]string{"basalt.exe": "invented"}, ""},
		{"two folders", map[string]string{"a/x.dll": "invented", "b/y.dll": "invented"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			data := zipOf(t, tc.files)
			extra := fx.extraOf("cudart-extra.zip", data, sumHex(data))
			fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), extras: []ArchiveFile{extra}}}
			in := fx.installer()
			if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if tc.placed == "" {
				if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureLayoutWrong || end.FailedStep != apitypes.EngineInstallStepUnpack {
					t.Fatalf("state %s, step %s, code %s; want failed at unpack with layout_wrong", end.State, end.FailedStep, end.Code)
				}
				fx.assertNothingLeft()
				return
			}
			if end.State != apitypes.EngineInstallDone {
				t.Fatalf("state %s, code %s, message %q", end.State, end.Code, end.Message)
			}
			if _, err := os.Stat(filepath.Join(fx.finalDir(), "bin", tc.placed)); err != nil {
				t.Errorf("the file %s is not beside the program: %v", tc.placed, err)
			}
		})
	}
}

func TestCheckCompleteStopsTheInstall(t *testing.T) {
	fx := newFixture(t)
	missing := fail(apitypes.InstallFailureRuntimeMissing, "invented: no runtime library beside the program")
	fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), complete: missing}}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureRuntimeMissing || end.FailedStep != apitypes.EngineInstallStepUnpack {
		t.Errorf("state %s, step %s, code %s; want failed at unpack with runtime_library_missing", end.State, end.FailedStep, end.Code)
	}
	fx.assertNothingLeft()
}

func TestPreflightCountsTheExtrasAndNoEnvironment(t *testing.T) {
	const archive, extra = 100, 50
	// Two times the archive and the extras, with no environment.
	const noEnvNeed = 2 * (archive + extra)
	for _, tc := range []struct {
		name    string
		noEnv   bool
		free    uint64
		wantErr bool
	}{
		{"no environment, just short", true, noEnvNeed - 1, true},
		{"no environment, exactly enough", true, noEnvNeed, false},
		{"with an environment, the bound is added", false, noEnvNeed, true},
		{"with an environment, enough", false, noEnvNeed + envBound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			in := fx.installer()
			in.freeSpace = func(string) (uint64, error) { return tc.free, nil }
			w := &work{
				in: in, ch: seamChannel{basaltChannel: fx.basaltOf(), noEnv: tc.noEnv}, version: testVersion,
				final:   in.finalDir(engine.Basalt, testVersion),
				archive: Archive{Name: "a.zip", Size: archive, Extras: []ArchiveFile{{Name: "b.zip", Size: extra}}},
			}
			_, err := w.preflight(t.Context())
			if tc.wantErr {
				wantInstallCode(t, err, apitypes.InstallFailureNoSpace)
				return
			}
			if err != nil {
				t.Errorf("preflight = %v, want none", err)
			}
		})
	}
}

func TestRegisterRecordsTheSourceTheChecksumAndTheExtras(t *testing.T) {
	fx := newFixture(t)
	data := zipOf(t, map[string]string{"cudart64_13.dll": "invented"})
	extra := fx.extraOf("cudart-extra.zip", data, sumHex(data))
	fx.opts.Channels = []Channel{seamChannel{basaltChannel: fx.basaltOf(), extras: []ArchiveFile{extra}}}
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %s", end.State, end.Code)
	}
	fx.host.mu.Lock()
	defer fx.host.mu.Unlock()
	if len(fx.host.registered) != 1 || fx.host.registered[0].Managed == nil {
		t.Fatalf("registered = %+v, want one managed copy", fx.host.registered)
	}
	m := fx.host.registered[0].Managed
	if m.Channel != "upstream" || m.Checksum != apitypes.EngineChecksumSigned {
		t.Errorf("channel %q, checksum %q; want upstream and signed_manifest", m.Channel, m.Checksum)
	}
	if len(m.Extras) != 1 || m.Extras[0].Name != "cudart-extra.zip" || m.Extras[0].SHA256 != extra.SHA256 {
		t.Errorf("extras = %+v, want the extra archive with its SHA-256", m.Extras)
	}
}

func TestReleasesMarksInstalledByTheTagOfAManagedCopy(t *testing.T) {
	fx := newFixture(t)
	fx.host.records = []Record{
		// A managed copy reports a version that is not its release tag.
		{ID: "c-managed", Engine: engine.Basalt, Dir: "invented-managed", Version: "b13504-53e4a1aa6",
			Managed: &Managed{Tag: "v" + testVersion}, Health: engine.HealthOK},
		// An adopted copy is named by the version that it reports.
		{ID: "c-adopted", Engine: engine.Basalt, Dir: "invented-adopted", Version: "1.0.0", Adopted: true, Health: engine.HealthOK},
	}
	fx.host.defaultID = "c-managed"
	feed := []map[string]any{
		{"tag_name": "v" + testVersion, "published_at": "2026-02-02T00:00:00Z", "assets": []map[string]any{}},
		{"tag_name": "v1.0.0", "published_at": "2026-01-01T00:00:00Z", "assets": []map[string]any{}},
	}
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	fx.setFile(feedPath, body)
	out, err := fx.installer().Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Releases {
		if !r.Installed {
			t.Errorf("release %s is not marked installed", r.Version)
		}
	}
	if len(out.Releases) != 2 {
		t.Errorf("releases = %d, want 2", len(out.Releases))
	}
}

func TestNewerThanDefaultComparesBuildNumbersOfAnAdoptedCopy(t *testing.T) {
	def := Record{ID: "c-adopted", Version: "b13171-mix-ed41b12", Adopted: true}
	for _, tc := range []struct {
		tag  string
		want bool
	}{
		{"b13559", true},
		// A text comparison would call b9999 newer. The build number is 9999.
		{"b9999", false},
		{"b13171", false},
	} {
		if got := newerThanDefault(fetch.Release{Tag: tc.tag}, def, fetch.Release{}); got != tc.want {
			t.Errorf("newerThanDefault(%s, b13171-mix-ed41b12) = %v, want %v", tc.tag, got, tc.want)
		}
	}
	semver := Record{ID: "c-adopted", Version: "1.0.0", Adopted: true}
	if !newerThanDefault(fetch.Release{Tag: "v1.2.0"}, semver, fetch.Release{}) {
		t.Errorf("v1.2.0 is not newer than the adopted copy 1.0.0")
	}
}
