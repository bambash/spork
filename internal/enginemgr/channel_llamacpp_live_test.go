//go:build livellamacpp

package enginemgr

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/proc"
)

// The live test runs one real install of llama.cpp through Installer.Install,
// the call that a user's request makes. It runs only with the build tag
// livellamacpp, on Windows on Arm, with both variables set:
//
//	SPORK_TEST_LIVE_LLAMACPP_INSTALL=1
//	SPORK_TEST_LIVE_LLAMACPP_SOURCE=upstream   (or unsloth)
//
// The home is a folder of the test. The steps are the ones of the install: the
// release, the download, the unpack, the layout and the complete-copy check, the
// doctor (llama-server.exe --version) and the probe. No server starts.
const (
	liveLlamaInstallVariable = "SPORK_TEST_LIVE_LLAMACPP_INSTALL"
	liveLlamaSourceVariable  = "SPORK_TEST_LIVE_LLAMACPP_SOURCE"
	liveLlamaTimeout         = 30 * time.Minute
)

// liveLlamaRepos names the repository of each source.
var liveLlamaRepos = map[string]string{
	llamacpp.ChannelUpstream: "ggml-org/llama.cpp",
	llamacpp.ChannelUnsloth:  "unslothai/llama.cpp",
}

// TestLiveLlamaCppInstall installs the newest release of one source through
// the installer and logs the facts that the hardware run records: the tag, the
// asset names and sizes, the digests and their labels, the version line, the
// names of the files in the copy, and the health. It logs no path.
func TestLiveLlamaCppInstall(t *testing.T) {
	if os.Getenv(liveLlamaInstallVariable) != "1" {
		t.Skipf("set %s=1 to download a release", liveLlamaInstallVariable)
	}
	if runtime.GOOS != "windows" || runtime.GOARCH != "arm64" {
		t.Skip("the live install runs on Windows on Arm only")
	}
	source := os.Getenv(liveLlamaSourceVariable)
	repoName, ok := liveLlamaRepos[source]
	if !ok {
		t.Fatalf("%s must be %q or %q", liveLlamaSourceVariable, llamacpp.ChannelUpstream, llamacpp.ChannelUnsloth)
	}

	layout := config.Layout{Home: t.TempDir()}
	if err := os.MkdirAll(filepath.Dir(layout.ConfigFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	// The owner accepts the repository for this test only, in a home of its own.
	cfg := config.Config{}
	cfg.Engines.Repos.LlamaCpp = config.EngineRepo{Repo: repoName, Accepted: repoName}
	if err := config.Save(layout.ConfigFile(), cfg); err != nil {
		t.Fatal(err)
	}
	fopts := fetch.Options{UserAgent: "spork-live-test", CacheDir: filepath.Join(layout.CacheDir(), "releases")}
	online := fetch.New(fopts)
	fopts.Offline = true
	cached := fetch.New(fopts)

	host := &fakeHost{runsOn: map[string]bool{}}
	ended := make(chan apitypes.EngineInstall, 1)
	in, err := NewInstaller(InstallOptions{
		Layout:   layout,
		Channels: []Channel{NewLlamaCppChannel(llamacpp.New(llamacpp.Deps{}))},
		Host:     host,
		Fetch:    online,
		Cached:   cached,
		Procs:    proc.New(slog.Default()),
		Platform: "windows-arm64",
		OnEnd:    func(j apitypes.EngineInstall) { ended <- j },
		Logger:   slog.Default(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(t.Context()) })

	if _, err := in.Install(t.Context(), string(engine.LlamaCpp), apitypes.EngineInstallRequest{}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	var job apitypes.EngineInstall
	select {
	case job = <-ended:
	case <-time.After(liveLlamaTimeout):
		t.Fatal("the install did not end in time")
	}
	if job.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, failed step %q, code %q, message %q", job.State, job.FailedStep, job.Code, job.Message)
	}
	t.Logf("release tag %s", job.Version)
	if len(host.registered) != 1 {
		t.Fatalf("registered %d copies, want 1", len(host.registered))
	}
	rec := host.registered[0]
	m := rec.Managed
	t.Logf("channel %s, checksum label %s, commit %q", m.Channel, m.Checksum, m.Commit)
	t.Logf("archive %s, sha256 %s", m.Archive, m.ArchiveSHA256)
	for _, x := range m.Extras {
		t.Logf("extra archive %s, sha256 %s", x.Name, x.SHA256)
	}
	t.Logf("version line %q, health %s", rec.Version, rec.Health)
	entries, err := os.ReadDir(rec.Dir)
	if err != nil {
		t.Fatalf("read the copy: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	t.Logf("files of the copy: %s", strings.Join(names, ", "))
	if rec.Health == engine.HealthBroken {
		t.Errorf("the copy is broken")
	}
}
