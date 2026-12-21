package enginemgr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/fetch"
)

// forkRepo is the name of a repository that the tests of this file use as a
// fork of Basalt. Its feed and files are served by the fixture server.
const forkRepo = "basalt-fork"

// forkFeed is the path of the release feed of forkRepo.
const forkFeed = "/api/v1/repos/" + testOwner + "/" + forkRepo + "/releases"

// forkAsset returns the path of a file of a release of forkRepo.
func forkAsset(version, name string) string {
	return "/" + testOwner + "/" + forkRepo + "/releases/download/v" + version + "/" + name
}

// forkName returns the repository setting that names forkRepo on the fixture
// server.
func (fx *fixture) forkName() string {
	return fx.srv.URL + "/" + testOwner + "/" + forkRepo
}

// saveRepo writes the repository setting of Basalt to the config file.
func (fx *fixture) saveRepo(set config.EngineRepo) {
	fx.t.Helper()
	if err := os.MkdirAll(filepath.Dir(fx.layout.ConfigFile()), 0o700); err != nil {
		fx.t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Engines.Repos.Basalt = set
	if err := config.Save(fx.layout.ConfigFile(), cfg); err != nil {
		fx.t.Fatal(err)
	}
}

// publishFork serves the manifest of the test release for forkRepo, and its
// archive. A non-nil signature is served too. It returns the manifest bytes so
// that a test can sign them.
func (fx *fixture) publishFork(signature []byte) []byte {
	fx.t.Helper()
	body, err := json.Marshal(fx.manifest())
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.setFile(forkAsset(testVersion, basalt.ManifestName), body)
	fx.setFile(forkAsset(testVersion, basalt.ArchiveName(testVersion, testPlatform)), fx.archive)
	if signature != nil {
		fx.setFile(forkAsset(testVersion, basalt.SignatureName), signature)
	}
	return body
}

// feedAsset is one asset of a release in a feed body.
func feedAsset(name string, size int64) map[string]any {
	return map[string]any{"name": name, "size": size, "browser_download_url": "https://example.invalid/" + name}
}

// feedBody returns the JSON of a release feed.
func feedBody(t *testing.T, feed []map[string]any) []byte {
	t.Helper()
	if feed == nil {
		feed = []map[string]any{}
	}
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestResolveRepo(t *testing.T) {
	type want struct {
		name     string
		def, acc bool
		feed     fetch.Feed
		dl       string
	}
	basaltDefault := want{
		name: "jesdga95/basalt", def: true,
		feed: fetch.Feed{BaseURL: "https://api.github.com", Owner: "jesdga95", Repo: "basalt"},
		dl:   "https://github.com/jesdga95/basalt/releases/download",
	}
	tests := []struct {
		name  string
		id    engine.ID
		set   config.EngineRepo
		want  *want
		codes string // the code of the refusal, when want is nil
	}{
		{name: "basalt with no setting", id: engine.Basalt, set: config.EngineRepo{}, want: &basaltDefault},
		{name: "basalt named in another case", id: engine.Basalt, set: config.EngineRepo{Repo: "https://github.com/JesDGA95/Basalt"},
			want: &want{name: "JesDGA95/Basalt", def: true,
				feed: fetch.Feed{BaseURL: "https://api.github.com", Owner: "JesDGA95", Repo: "Basalt"},
				dl:   "https://github.com/JesDGA95/Basalt/releases/download"}},
		{name: "a fork that is accepted", id: engine.Basalt,
			set: config.EngineRepo{Repo: "someone/basalt-fork", Accepted: "SOMEONE/basalt-fork"},
			want: &want{name: "someone/basalt-fork", acc: true,
				feed: fetch.Feed{BaseURL: "https://api.github.com", Owner: "someone", Repo: "basalt-fork"},
				dl:   "https://github.com/someone/basalt-fork/releases/download"}},
		{name: "a fork accepted for another repository", id: engine.Basalt,
			set:  config.EngineRepo{Repo: "someone/basalt-fork", Accepted: "jesdga95/basalt"},
			want: &want{name: "someone/basalt-fork", feed: fetch.Feed{BaseURL: "https://api.github.com", Owner: "someone", Repo: "basalt-fork"}, dl: "https://github.com/someone/basalt-fork/releases/download"}},
		{name: "llamacpp accepted at its default", id: engine.LlamaCpp,
			set: config.EngineRepo{Accepted: "ggml-org/llama.cpp"},
			want: &want{name: "ggml-org/llama.cpp", def: true, acc: true,
				feed: fetch.Feed{BaseURL: "https://api.github.com", Owner: "ggml-org", Repo: "llama.cpp"},
				dl:   "https://github.com/ggml-org/llama.cpp/releases/download"}},
		{name: "vllm with no setting", id: engine.VLLM, set: config.EngineRepo{},
			want: &want{name: "devjeonghwan/vllm-for-rtx-spark", def: true,
				feed: fetch.Feed{BaseURL: "https://api.github.com", Owner: "devjeonghwan", Repo: "vllm-for-rtx-spark"},
				dl:   "https://github.com/devjeonghwan/vllm-for-rtx-spark/releases/download"}},
		{name: "a plain-HTTP repository", id: engine.Basalt, set: config.EngineRepo{Repo: "http://x.example/a/b"},
			codes: apitypes.CodeEngineRepoInvalid},
		{name: "an engine without a setting", id: engine.ID("fake"), set: config.EngineRepo{},
			codes: apitypes.CodeEngineChannelNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveRepo(tt.id, tt.set)
			if tt.want == nil {
				var e *Error
				if !errors.As(err, &e) || e.Code != tt.codes {
					t.Fatalf("error = %v, want code %s", err, tt.codes)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != tt.want.name || got.Default != tt.want.def || got.Accepted != tt.want.acc {
				t.Errorf("repo = %+v, want name %q default %t accepted %t", got, tt.want.name, tt.want.def, tt.want.acc)
			}
			if got.Feed != tt.want.feed || got.DownloadBase != tt.want.dl {
				t.Errorf("feed = %+v, download %q; want %+v, %q", got.Feed, got.DownloadBase, tt.want.feed, tt.want.dl)
			}
		})
	}
}

func TestDefaultComparable(t *testing.T) {
	def := Repo{Name: "jesdga95/basalt", Default: true}
	fork := Repo{Name: "someone/basalt-fork"}
	tests := []struct {
		name string
		rec  Record
		repo Repo
		want bool
	}{
		{name: "an adopted copy and the default repository", rec: Record{ID: "c1", Adopted: true}, repo: def, want: true},
		{name: "an adopted copy and a fork", rec: Record{ID: "c1", Adopted: true}, repo: fork, want: false},
		{name: "a managed copy with no repository and the default", rec: Record{ID: "c1", Managed: &Managed{}}, repo: def, want: true},
		{name: "a managed copy with no repository and a fork", rec: Record{ID: "c1", Managed: &Managed{}}, repo: fork, want: false},
		{name: "a managed fork and the fork", rec: Record{ID: "c1", Managed: &Managed{Repo: "someone/basalt-fork"}}, repo: fork, want: true},
		{name: "a managed fork and the default", rec: Record{ID: "c1", Managed: &Managed{Repo: "someone/basalt-fork"}}, repo: def, want: false},
		{name: "a fork in other case", rec: Record{ID: "c1", Managed: &Managed{Repo: "SOMEONE/basalt-fork"}},
			repo: Repo{Name: "someone/basalt-fork"}, want: true},
		{name: "no default copy", rec: Record{}, repo: def, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := defaultComparable(tt.rec, tt.repo); got != tt.want {
				t.Errorf("defaultComparable = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestCompareInRepo(t *testing.T) {
	january := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	march := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if got := compareInRepo(fetch.Release{Tag: "v1.10.0", PublishedAt: january}, fetch.Release{Tag: "v1.9.0", PublishedAt: march}); got <= 0 {
		t.Errorf("v1.10.0 against v1.9.0 = %d, want newer: numbers decide when both tags have three numbers", got)
	}
	if got := compareInRepo(fetch.Release{Tag: "b200", PublishedAt: january}, fetch.Release{Tag: "b100", PublishedAt: march}); got >= 0 {
		t.Errorf("b200 against b100 = %d, want older: the time decides for other tags", got)
	}
	if got := compareInRepo(fetch.Release{Tag: "b100"}, fetch.Release{Tag: "b200", PublishedAt: january}); got != 0 {
		t.Errorf("b100 with no time against b200 = %d, want 0", got)
	}
}

func TestReleasesOfACustomRepositoryAreNotVerified(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName()})
	fx.setFile(forkFeed, feedBody(t, []map[string]any{
		{"tag_name": "v1.2.0", "published_at": "2026-02-02T00:00:00Z",
			"assets": []map[string]any{feedAsset("release.json", 10), feedAsset("release.json.minisig", 10), feedAsset("basalt-v1.2.0-windows-arm64.zip", 1234)}},
		{"tag_name": "v1.1.0", "published_at": "2026-01-02T00:00:00Z",
			"assets": []map[string]any{feedAsset("basalt-v1.1.0-windows-arm64.zip", 1234)}},
		{"tag_name": "v1.0.5", "published_at": "2025-12-02T00:00:00Z",
			"assets": []map[string]any{feedAsset("release.json", 10)}},
	}))
	in := fx.installer()
	out, err := in.Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Repository != fx.forkName() || out.Trust != apitypes.EngineRepoNotAccepted || out.DefaultComparable || out.Latest != "1.2.0" {
		t.Errorf("answer = repository %q, trust %q, comparable %t, latest %q", out.Repository, out.Trust, out.DefaultComparable, out.Latest)
	}
	byVersion := map[string]apitypes.EngineRelease{}
	for _, r := range out.Releases {
		byVersion[r.Version] = r
	}
	if v := byVersion["1.2.0"]; !v.Signed || v.Verified || v.Installable || v.Blocked != apitypes.EngineReleaseBlockedNotAccepted || v.Newer {
		t.Errorf("v1.2.0 = %+v, want signed, not verified, blocked as not accepted, not newer", v)
	}
	if v := byVersion["1.1.0"]; v.Blocked != apitypes.EngineReleaseBlockedNoChecksum {
		t.Errorf("v1.1.0 blocked = %q, want no_checksum", v.Blocked)
	}
	if v := byVersion["1.0.5"]; v.Blocked != apitypes.EngineReleaseBlockedNoArchive {
		t.Errorf("v1.0.5 blocked = %q, want no_archive", v.Blocked)
	}
	if n := fx.hitsOf(feedPath); n != 0 {
		t.Errorf("the default feed was asked %d times, want 0", n)
	}

	fx.saveRepo(config.EngineRepo{Repo: fx.forkName(), Accepted: fx.forkName()})
	out, err = in.Releases(t.Context(), "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	v := byVersion["1.2.0"]
	for _, r := range out.Releases {
		if r.Version == "1.2.0" {
			v = r
		}
	}
	if !v.Installable || v.Blocked != "" || out.Trust != apitypes.EngineRepoAccepted {
		t.Errorf("after the acceptance: v1.2.0 installable %t, blocked %q, trust %q", v.Installable, v.Blocked, out.Trust)
	}
	if n := fx.hitsOf(forkFeed); n != 1 {
		t.Errorf("the fork feed was asked %d times, want 1: the cache answers the second read", n)
	}
}

func TestNewerComparesOnlyCopiesOfTheSameRepository(t *testing.T) {
	fx := newFixture(t)
	fx.host.records[0].Adopted = false
	fx.host.records[0].Managed = &Managed{Repo: fx.forkName(), Tag: "v1.0.0"}
	body := feedBody(t, []map[string]any{
		{"tag_name": "v1.2.0", "published_at": "2026-02-02T00:00:00Z",
			"assets": []map[string]any{feedAsset("release.json", 10), feedAsset("release.json.minisig", 10), feedAsset("basalt-v1.2.0-windows-arm64.zip", 1234)}},
	})
	fx.setFile(feedPath, body)
	fx.setFile(forkFeed, body)
	in := fx.installer()

	out, err := in.Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if out.DefaultComparable || len(out.Releases) != 1 || out.Releases[0].Newer {
		t.Errorf("with no setting: comparable %t, v1.2.0 newer %t; want not comparable and not newer", out.DefaultComparable, out.Releases[0].Newer)
	}

	fx.saveRepo(config.EngineRepo{Repo: fx.forkName()})
	out, err = in.Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if !out.DefaultComparable || len(out.Releases) != 1 || !out.Releases[0].Newer {
		t.Errorf("with the fork: comparable %t, v1.2.0 newer %t; want comparable and newer", out.DefaultComparable, out.Releases[0].Newer)
	}
}

func TestAChangeOfTheRepositoryTakesEffectWithoutARestart(t *testing.T) {
	fx := newFixture(t)
	fx.setFile(feedPath, feedBody(t, nil))
	fx.setFile(forkFeed, feedBody(t, nil))
	in := fx.installer()
	ctx := t.Context()

	if _, err := in.Releases(ctx, "basalt", true); err != nil {
		t.Fatal(err)
	}
	if n := fx.hitsOf(feedPath); n != 1 {
		t.Fatalf("the default feed was asked %d times, want 1", n)
	}
	if _, err := in.SetRepository(ctx, "basalt", apitypes.EngineRepositoryRequest{Repo: fx.forkName()}); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Releases(ctx, "basalt", true); err != nil {
		t.Fatal(err)
	}
	if n := fx.hitsOf(forkFeed); n != 1 {
		t.Errorf("the fork feed was asked %d times, want 1", n)
	}
	if n := fx.hitsOf(feedPath); n != 1 {
		t.Errorf("the default feed was asked %d times in all, want still 1", n)
	}
}

func TestAnUnverifiedInstallFromARepositoryThatIsNotAcceptedIsRefused(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName()})
	fx.publishFork(nil)
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != "release" || end.Code != apitypes.InstallFailureRepoNotAccepted {
		t.Fatalf("state %s, failed step %q, code %q; want failed at release with repository_not_accepted", end.State, end.FailedStep, end.Code)
	}
	if n := fx.hitsOf(forkAsset(testVersion, basalt.ArchiveName(testVersion, testPlatform))); n != 0 {
		t.Errorf("the archive was asked %d times, want 0", n)
	}
	fx.assertNothingLeft()
}

func TestABadSignatureFromACustomRepositoryCountsAsNotVerified(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName()})
	other := newTestSigner(t)
	body, err := json.Marshal(fx.manifest())
	if err != nil {
		t.Fatal(err)
	}
	fx.publishFork(other.sign(body, "basalt v"+testVersion))
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureRepoNotAccepted {
		t.Fatalf("state %s, code %q; want failed with repository_not_accepted", end.State, end.Code)
	}
	if n := fx.hitsOf(forkAsset(testVersion, basalt.ArchiveName(testVersion, testPlatform))); n != 0 {
		t.Errorf("the archive was asked %d times, want 0", n)
	}
}

func TestAnAcceptedRepositoryInstallsAnUnverifiedCopy(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName(), Accepted: fx.forkName()})
	fx.publishFork(nil)
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %q: %s", end.State, end.Code, end.Message)
	}
	for _, s := range end.Steps {
		if s.Name == "release" && !strings.Contains(s.Note, "not verified") {
			t.Errorf("the release note = %q, want it to say not verified", s.Note)
		}
	}
	fx.host.mu.Lock()
	defer fx.host.mu.Unlock()
	if len(fx.host.registered) != 1 || fx.host.registered[0].Managed == nil || fx.host.registered[0].Managed.Repo != fx.forkName() {
		t.Errorf("registered = %+v, want one copy from the fork", fx.host.registered)
	}
}

func TestAMirrorWithTheSignedManifestIsVerified(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName()})
	body := fx.publishFork(nil)
	fx.setFile(forkAsset(testVersion, basalt.SignatureName), fx.signer.sign(body, "basalt v"+testVersion))
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state %s, code %q: %s", end.State, end.Code, end.Message)
	}
	for _, s := range end.Steps {
		if s.Name == "release" && !strings.Contains(s.Note, "signed") {
			t.Errorf("the release note = %q, want it to say signed", s.Note)
		}
	}
}

func TestAReleaseWithoutAManifestIsRefused(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName(), Accepted: fx.forkName()})
	fx.setFile(forkAsset(testVersion, basalt.ArchiveName(testVersion, testPlatform)), fx.archive)
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.FailedStep != "release" || end.Code != apitypes.InstallFailureChecksumMissing {
		t.Fatalf("state %s, failed step %q, code %q; want failed at release with checksum_missing", end.State, end.FailedStep, end.Code)
	}
	if n := fx.hitsOf(forkAsset(testVersion, basalt.ArchiveName(testVersion, testPlatform))); n != 0 {
		t.Errorf("the archive was asked %d times, want 0", n)
	}
}

func TestAcceptanceDoesNotRelaxTheDefaultRepository(t *testing.T) {
	fx := newFixture(t)
	fx.saveRepo(config.EngineRepo{Accepted: "jesdga95/basalt"})
	fx.publish(fx.manifest(), "basalt v"+testVersion, newTestSigner(t))
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallFailed || end.Code != apitypes.InstallFailureSignatureBad {
		t.Fatalf("state %s, code %q; want failed with signature_bad", end.State, end.Code)
	}
}

func TestRepositoryAndSetRepository(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	ctx := t.Context()

	got, err := in.Repository(ctx, "basalt")
	if err != nil {
		t.Fatal(err)
	}
	if got.Saved != "" || got.Effective != "jesdga95/basalt" || got.URL != "https://github.com/jesdga95/basalt" ||
		got.Trust != apitypes.EngineRepoVerified || !got.HasChannel {
		t.Errorf("no setting = %+v", got)
	}

	got, err = in.SetRepository(ctx, "basalt", apitypes.EngineRepositoryRequest{Repo: " https://Forge.Example/team/basalt-fork/ "})
	if err != nil {
		t.Fatal(err)
	}
	const forkURL = "https://forge.example/team/basalt-fork"
	if got.Effective != forkURL || got.Trust != apitypes.EngineRepoNotAccepted {
		t.Errorf("fork = effective %q, trust %q", got.Effective, got.Trust)
	}
	cfg, err := config.Load(fx.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Engines.Repos.Basalt != (config.EngineRepo{Repo: forkURL}) {
		t.Errorf("saved = %+v, want the fork only", cfg.Engines.Repos.Basalt)
	}

	got, err = in.SetRepository(ctx, "basalt", apitypes.EngineRepositoryRequest{Repo: forkURL, Accept: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Trust != apitypes.EngineRepoAccepted {
		t.Errorf("accepted fork trust = %q", got.Trust)
	}

	got, err = in.SetRepository(ctx, "basalt", apitypes.EngineRepositoryRequest{Repo: "jesdga95/basalt"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Saved != "" || got.Trust != apitypes.EngineRepoVerified {
		t.Errorf("the default again = saved %q, trust %q", got.Saved, got.Trust)
	}

	got, err = in.SetRepository(ctx, "llamacpp", apitypes.EngineRepositoryRequest{Accept: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Effective != "ggml-org/llama.cpp" || got.Trust != apitypes.EngineRepoAccepted || got.HasChannel {
		t.Errorf("llamacpp = %+v", got)
	}

	before, err := os.ReadFile(fx.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	_, err = in.SetRepository(ctx, "basalt", apitypes.EngineRepositoryRequest{Repo: "http://forge.example/team/basalt"})
	var p config.Problem
	if !errors.As(err, &p) || p.Code != config.CodeRepoNotHTTPS {
		t.Errorf("a plain-HTTP repository: error = %v, want repo_not_https", err)
	}
	after, err := os.ReadFile(fx.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Error("a refused repository changed the config file")
	}

	var e *Error
	if _, err := in.SetRepository(ctx, "fake", apitypes.EngineRepositoryRequest{}); !errors.As(err, &e) || e.Code != apitypes.CodeEngineChannelNotFound {
		t.Errorf("an engine without a setting: error = %v", err)
	}

	if err := os.WriteFile(fx.layout.ConfigFile(), []byte("[engines.repos.basalt]\nrepo = \"a/b/c\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = in.Repository(ctx, "basalt")
	if err != nil {
		t.Fatal(err)
	}
	if got.Problem == "" || got.Effective != "" {
		t.Errorf("a bad hand-written repository = %+v, want a problem and no effective repository", got)
	}
	if _, err := in.Releases(ctx, "basalt", false); !errors.As(err, &e) || e.Code != apitypes.CodeEngineRepoInvalid {
		t.Errorf("releases of a bad repository: error = %v, want engine_repo_invalid", err)
	}
}

// TestRepositoryNeverReturnsASavedTextThatItCannotFollow: a hand edit can put
// a user name or a password into the setting, and every session may read the
// answer, so a text that Spork cannot follow stays out of it.
func TestRepositoryNeverReturnsASavedTextThatItCannotFollow(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	if err := os.MkdirAll(filepath.Dir(fx.layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"a/b/c", "https://invented-user:invented-pass-4417@forge.example/team/basalt-fork"} {
		body := "[engines.repos.basalt]\nrepo = \"" + text + "\"\n"
		if err := os.WriteFile(fx.layout.ConfigFile(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := in.Repository(t.Context(), "basalt")
		if err != nil {
			t.Fatal(err)
		}
		if got.Saved != "" || got.Effective != "" || got.Problem == "" {
			t.Errorf("%s: answer = %+v, want no saved text, no effective repository and a problem", text, got)
		}
		answer, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"invented-user", "invented-pass-4417"} {
			if strings.Contains(string(answer), secret) {
				t.Errorf("%s: the answer holds %q: %s", text, secret, answer)
			}
		}
	}
}

// holdConfigLock starts a change of the config file that holds the lock
// until release is called. The change sets the settings with set. It
// returns once the change holds the lock, so a writer that starts after it
// waits for the lock.
func holdConfigLock(t *testing.T, path string, set func(*config.Config)) (release func()) {
	t.Helper()
	entered := make(chan struct{})
	gate := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := config.Update(context.Background(), path, func(c *config.Config) error {
			close(entered)
			<-gate
			set(c)
			return nil
		})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("take the config lock: %v", err)
	}
	return func() {
		close(gate)
		if err := <-done; err != nil {
			t.Errorf("hold the config lock: %v", err)
		}
	}
}

func TestSetRepositoryKeepsTheOtherSettings(t *testing.T) {
	fx := newFixture(t)
	in := fx.installer()
	ctx := t.Context()
	if err := os.MkdirAll(filepath.Dir(fx.layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	release := holdConfigLock(t, fx.layout.ConfigFile(), func(c *config.Config) { c.Updates.Check = false })
	result := make(chan error, 1)
	go func() {
		_, err := in.SetRepository(ctx, "basalt", apitypes.EngineRepositoryRequest{Repo: fx.forkName()})
		result <- err
	}()
	release()
	if err := <-result; err != nil {
		t.Fatalf("SetRepository: %v", err)
	}
	cfg, err := config.Load(fx.layout.ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	if set, _ := cfg.Engines.Repos.Of("basalt"); set.Repo == "" {
		t.Error("the repository of basalt is not saved")
	}
	if cfg.Updates.Check {
		t.Error("updates.check = true, want the false that the other change saved")
	}
}

func TestReleasesNamesTheSourceAndTheChecksum(t *testing.T) {
	fx := newFixture(t)
	archive := feedAsset(basalt.ArchiveName(testVersion, testPlatform), 1234)
	fx.setFile(feedPath, feedBody(t, []map[string]any{
		{"tag_name": "v" + testVersion, "published_at": "2026-02-02T00:00:00Z",
			"assets": []map[string]any{feedAsset(basalt.ManifestName, 10), feedAsset(basalt.SignatureName, 10), archive}},
		{"tag_name": "v1.1.0", "published_at": "2026-01-02T00:00:00Z",
			"assets": []map[string]any{feedAsset(basalt.ManifestName, 10), feedAsset(basalt.ArchiveName("1.1.0", testPlatform), 1234)}},
	}))
	in := fx.installer()
	out, err := in.Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	byVersion := map[string]apitypes.EngineRelease{}
	for _, r := range out.Releases {
		byVersion[r.Version] = r
	}
	if v := byVersion[testVersion]; v.Checksum != apitypes.EngineChecksumSigned || !v.Verified {
		t.Errorf("%s checksum = %q, verified %t; want signed_manifest, verified", testVersion, v.Checksum, v.Verified)
	}
	if v := byVersion["1.1.0"]; v.Checksum != "" || v.Blocked != apitypes.EngineReleaseBlockedNoChecksum {
		t.Errorf("1.1.0 checksum = %q, blocked %q; want no checksum, no_checksum", v.Checksum, v.Blocked)
	}

	// A fork has no pinned key: its checksum is the publisher's, and the
	// answer names no source.
	fx.saveRepo(config.EngineRepo{Repo: fx.forkName(), Accepted: fx.forkName()})
	fx.setFile(forkFeed, feedBody(t, []map[string]any{
		{"tag_name": "v" + testVersion, "published_at": "2026-02-02T00:00:00Z",
			"assets": []map[string]any{feedAsset(basalt.ManifestName, 10), feedAsset(basalt.SignatureName, 10), archive}},
	}))
	out, err = in.Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Channel != "" {
		t.Errorf("channel of a fork = %q, want empty: no source names it", out.Channel)
	}
	if len(out.Releases) != 1 || out.Releases[0].Checksum != apitypes.EngineChecksumPublisher {
		t.Errorf("fork releases = %+v, want one release with publisher_manifest", out.Releases)
	}
}

func TestRepositoryOfBasaltHasNoChoices(t *testing.T) {
	fx := newFixture(t)
	out, err := fx.installer().Repository(t.Context(), "basalt")
	if err != nil {
		t.Fatal(err)
	}
	if out.Channels == nil || len(out.Channels) != 0 {
		t.Errorf("channels = %v, want an empty list: Basalt has one source", out.Channels)
	}
}

func TestRepositoryListsTheSourcesOfLlamaCpp(t *testing.T) {
	fx := newLCFixture(t, "ggml-org", false, lcUpstreamText)
	if err := config.Save(fx.layout.ConfigFile(), config.Default()); err != nil {
		t.Fatal(err)
	}
	in := fx.installer()
	want := []apitypes.EngineChannelChoice{
		{ID: "upstream", Repository: "ggml-org/llama.cpp"},
		{ID: "unsloth", Repository: "unslothai/llama.cpp"},
	}
	out, err := in.Repository(t.Context(), string(engine.LlamaCpp))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Channels, want) {
		t.Errorf("channels = %+v, want %+v: the default source comes first", out.Channels, want)
	}
	if out.Effective != "ggml-org/llama.cpp" {
		t.Errorf("effective = %q, want the default repository", out.Effective)
	}

	out, err = in.SetRepository(t.Context(), string(engine.LlamaCpp), apitypes.EngineRepositoryRequest{Repo: "unslothai/llama.cpp"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Channels, want) {
		t.Errorf("channels after the Unsloth choice = %+v, want the same two sources", out.Channels)
	}
}

func TestSourceNamingGivesOnlyTheFixedIDs(t *testing.T) {
	ch := NewLlamaCppChannel(nil)
	for _, tc := range []struct{ repo, want string }{
		{"ggml-org/llama.cpp", "upstream"},
		{"unslothai/llama.cpp", "unsloth"},
		{"someone/llama.cpp", ""},
		{"someone/unsloth-notes", ""},
	} {
		if got := sourceNaming(ch, Repo{Name: tc.repo}); got != tc.want {
			t.Errorf("sourceNaming(%q) = %q, want %q", tc.repo, got, tc.want)
		}
	}
}

func TestLlamaCppChecksumLabelsFollowTheSource(t *testing.T) {
	ch := NewLlamaCppChannel(nil)
	if got := ch.ChecksumSource(Repo{Name: "ggml-org/llama.cpp"}); got != apitypes.EngineChecksumForge {
		t.Errorf("upstream checksum = %q, want forge_digest", got)
	}
	if got := ch.ChecksumSource(Repo{Name: "unslothai/llama.cpp"}); got != apitypes.EngineChecksumPublisher {
		t.Errorf("Unsloth checksum = %q, want publisher_manifest", got)
	}
}

// TestReleasesOfBasaltNameNoChannel: Basalt has one source and lists no
// choices, so its release list names no channel. The label still follows the
// signature of the default repository.
func TestReleasesOfBasaltNameNoChannel(t *testing.T) {
	fx := newFixture(t)
	archive := feedAsset(basalt.ArchiveName(testVersion, testPlatform), 1234)
	fx.setFile(feedPath, feedBody(t, []map[string]any{
		{"tag_name": "v" + testVersion, "published_at": "2026-02-02T00:00:00Z",
			"assets": []map[string]any{feedAsset(basalt.ManifestName, 10), feedAsset(basalt.SignatureName, 10), archive}},
	}))
	out, err := fx.installer().Releases(t.Context(), "basalt", true)
	if err != nil {
		t.Fatal(err)
	}
	if out.Channel != "" {
		t.Errorf("channel = %q, want empty: Basalt lists no choices", out.Channel)
	}
	if len(out.Releases) != 1 || out.Releases[0].Checksum != apitypes.EngineChecksumSigned {
		t.Errorf("releases = %+v, want one release with signed_manifest", out.Releases)
	}
}

// hostRewrite sends the requests of the GitHub hosts to the test server, so that
// a test of a GitHub repository reads its feed without the network. The URL that
// the code checks is still the GitHub URL.
type hostRewrite struct {
	base http.RoundTripper
	to   *url.URL
}

// RoundTrip rewrites the host of a GitHub request, then sends it.
func (h hostRewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "api.github.com" || r.URL.Host == "github.com" {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = h.to.Scheme, h.to.Host, h.to.Host
	}
	return h.base.RoundTrip(r)
}

// useGitHub makes the fixture's fetch clients read GitHub hosts from its server.
func (fx *lcFixture) useGitHub(set config.EngineRepo) {
	fx.t.Helper()
	to, err := url.Parse(fx.srv.url(""))
	if err != nil {
		fx.t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Engines.Repos.LlamaCpp = set
	if err := config.Save(fx.layout.ConfigFile(), cfg); err != nil {
		fx.t.Fatal(err)
	}
	hc := &http.Client{Transport: hostRewrite{base: fx.srv.srv.Client().Transport, to: to}}
	space := func(string) (uint64, error) { return 1 << 40, nil }
	fopts := fetch.Options{HTTPClient: hc, CacheDir: filepath.Join(fx.layout.CacheDir(), "releases"), FreeSpace: space}
	fx.opts.Fetch = fetch.New(fopts)
	fopts.Offline = true
	fx.opts.Cached = fetch.New(fopts)
}

// ghAsset is a feed asset of a GitHub release. Its digest is invented; a
// digested asset carries one, and an undigested one has none.
func ghAsset(owner, tag, name string, digested bool) map[string]any {
	a := map[string]any{
		"name": name, "size": 1000,
		"browser_download_url": "https://github.com/" + owner + "/llama.cpp/releases/download/" + tag + "/" + name,
	}
	if digested {
		a["digest"] = "sha256:" + strings.Repeat("a", 64)
	}
	return a
}

// ghRelease is a feed entry of a GitHub release of owner/llama.cpp with the
// named assets.
func ghRelease(owner, tag string, prerelease, digested bool, names ...string) map[string]any {
	assets := []map[string]any{}
	for _, n := range names {
		assets = append(assets, ghAsset(owner, tag, n, digested))
	}
	return map[string]any{
		"tag_name": tag, "published_at": "2026-12-01T00:00:00Z", "prerelease": prerelease,
		"assets": assets,
	}
}

// The asset names of the llama.cpp releases that the tests list.
const (
	lcTestUpstreamTag     = "b13504"
	lcTestUnslothTag      = "b13171-mix-ed41b12"
	lcTestUpstreamProgram = "llama-b13504-bin-win-cuda-13.5-arm64.zip"
	lcTestUpstreamRuntime = "cudart-llama-bin-win-cuda-13.5-arm64.zip"
	lcTestUnslothProgram  = "app-b13171-mix-ed41b12-windows-arm64-cuda13-portable.zip"
)

// TestLlamaCppReleasesNameTheSourceAndTheChecksum lists releases through
// Releases, from a repository that the owner set, and checks the channel and the
// checksum label of each.
func TestLlamaCppReleasesNameTheSourceAndTheChecksum(t *testing.T) {
	upstream := ghRelease("ggml-org", lcTestUpstreamTag, true, true, lcTestUpstreamProgram, lcTestUpstreamRuntime)
	unsloth := ghRelease("unslothai", lcTestUnslothTag, false, false, lcTestUnslothProgram, "llama-prebuilt-sha256.json")
	unslothNoFile := ghRelease("unslothai", lcTestUnslothTag, false, false, lcTestUnslothProgram)
	fork := ghRelease("someone", lcTestUpstreamTag, true, true, lcTestUpstreamProgram, lcTestUpstreamRuntime)

	tests := []struct {
		name, tag, wantChannel, wantChecksum string
		set                                  config.EngineRepo
		feed                                 []map[string]any
	}{
		{"upstream default", lcTestUpstreamTag, "upstream", apitypes.EngineChecksumForge, config.EngineRepo{},
			[]map[string]any{upstream}},
		{"default written as a URL with .git and other case", lcTestUpstreamTag, "upstream", apitypes.EngineChecksumForge,
			config.EngineRepo{Repo: "https://GitHub.com/GGML-org/llama.cpp.git"}, []map[string]any{upstream}},
		{"Unsloth with its checksum file", lcTestUnslothTag, "unsloth", apitypes.EngineChecksumPublisher,
			config.EngineRepo{Repo: "unslothai/llama.cpp"}, []map[string]any{unsloth}},
		{"Unsloth without its checksum file", lcTestUnslothTag, "unsloth", "",
			config.EngineRepo{Repo: "unslothai/llama.cpp"}, []map[string]any{unslothNoFile}},
		{"a fork of llama.cpp", lcTestUpstreamTag, "", apitypes.EngineChecksumForge,
			config.EngineRepo{Repo: "someone/llama.cpp"}, []map[string]any{fork}},
		{"another repository of the Unsloth owner", lcTestUnslothTag, "", apitypes.EngineChecksumPublisher,
			config.EngineRepo{Repo: "unslothai/other"}, []map[string]any{unsloth}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
			fx.useGitHub(tc.set)
			fx.srv.mu.Lock()
			fx.srv.feed = tc.feed
			fx.srv.mu.Unlock()
			out, err := fx.installer().Releases(t.Context(), string(engine.LlamaCpp), true)
			if err != nil {
				t.Fatal(err)
			}
			if out.Channel != tc.wantChannel {
				t.Errorf("channel = %q, want %q", out.Channel, tc.wantChannel)
			}
			var got *apitypes.EngineRelease
			for i := range out.Releases {
				if out.Releases[i].Tag == tc.tag {
					got = &out.Releases[i]
				}
			}
			if got == nil {
				t.Fatalf("release %s is not listed: %+v", tc.tag, out.Releases)
			}
			if got.Checksum != tc.wantChecksum {
				t.Errorf("checksum = %q, want %q (blocked %q)", got.Checksum, tc.wantChecksum, got.Blocked)
			}
		})
	}
}

// mustDefaultRepo returns the default repository of id, as the setting of an
// empty config file names it.
func mustDefaultRepo(t *testing.T, id engine.ID) Repo {
	t.Helper()
	repo, err := ResolveRepo(id, config.EngineRepo{})
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

// TestChecksumLabelOfTheListMatchesTheInstall: for each engine, the label that
// ChecksumSource gives the release list is the label that Resolve gives the
// archive of the same release. The list and the record cannot drift apart.
// The vLLM port is served by its fixture, because the default repository of
// the port is not reachable from a test. Its label does not depend on the
// repository, so the check holds for the default too.
func TestChecksumLabelOfTheListMatchesTheInstall(t *testing.T) {
	check := func(t *testing.T, ch Channel, repo Repo, archive string) {
		t.Helper()
		if got := ch.ChecksumSource(repo); got != archive {
			t.Errorf("the list labels the checksum %q, the install records %q", got, archive)
		}
		if archive == "" {
			t.Errorf("the install records no checksum source")
		}
	}

	t.Run("basalt", func(t *testing.T) {
		fx := newFixture(t)
		fx.publish(fx.manifest(), "basalt v"+testVersion, fx.signer)
		ch := fx.opts.Channels[0]
		repo := mustDefaultRepo(t, engine.Basalt)
		a, err := ch.Resolve(t.Context(), fx.opts.Fetch, repo, testVersion, testPlatform)
		if err != nil {
			t.Fatal(err)
		}
		check(t, ch, repo, a.ChecksumSource)
	})

	t.Run("llama.cpp upstream", func(t *testing.T) {
		fx := newLCFixture(t, "ggml-org", true, lcUpstreamText)
		fx.useGitHub(config.EngineRepo{})
		fx.srv.mu.Lock()
		fx.srv.feed = []map[string]any{ghRelease("ggml-org", lcTestUpstreamTag, true, true, lcTestUpstreamProgram, lcTestUpstreamRuntime)}
		fx.srv.mu.Unlock()
		ch := fx.opts.Channels[0]
		repo := mustDefaultRepo(t, engine.LlamaCpp)
		a, err := ch.Resolve(t.Context(), fx.opts.Fetch, repo, lcTestUpstreamTag, llamacpp.Platform)
		if err != nil {
			t.Fatal(err)
		}
		check(t, ch, repo, a.ChecksumSource)
	})

	t.Run("vLLM port", func(t *testing.T) {
		fx := newVLFixture(t, nil)
		ch := fx.opts.Channels[0]
		repo, err := ResolveRepo(engine.VLLM, config.EngineRepo{Repo: fx.srv.url("/" + vlOwner + "/" + vlRepoName)})
		if err != nil {
			t.Fatal(err)
		}
		a, err := ch.Resolve(t.Context(), fx.opts.Fetch, repo, vlVersion, vlPlatform)
		if err != nil {
			t.Fatal(err)
		}
		check(t, ch, repo, a.ChecksumSource)
	})
}
