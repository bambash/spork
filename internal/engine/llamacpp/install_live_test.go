//go:build livellamacpp

package llamacpp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fetch"
)

// The live test downloads one real llama.cpp release from its publisher and
// installs it into a folder of its own. It runs only with the build tag
// livellamacpp, on Windows on Arm, with both variables set:
//
//	SPORK_TEST_LIVE_LLAMACPP_INSTALL=1
//	SPORK_TEST_LIVE_LLAMACPP_SOURCE=upstream   (or unsloth)
//
// The program runs with --version only, as the probe does. No server starts.
const (
	liveInstallVariable = "SPORK_TEST_LIVE_LLAMACPP_INSTALL"
	liveSourceVariable  = "SPORK_TEST_LIVE_LLAMACPP_SOURCE"
	liveTimeout         = 30 * time.Minute
)

// liveRepoOf names the repository of each source.
var liveRepoOf = map[string]string{
	ChannelUpstream: "ggml-org/llama.cpp",
	ChannelUnsloth:  "unslothai/llama.cpp",
}

// TestLiveLlamaCppInstall installs the newest build of one source and checks
// the files that an install checks. It logs the facts that the hardware run
// records: the tag, the asset names, the sizes, the digests, the version line,
// the names of the files at the top of each archive, and the health. It logs
// no path.
func TestLiveLlamaCppInstall(t *testing.T) {
	if os.Getenv(liveInstallVariable) != "1" {
		t.Skipf("set %s=1 to download a release", liveInstallVariable)
	}
	if runtime.GOOS != "windows" || runtime.GOARCH != "arm64" {
		t.Skip("the live install runs on Windows on Arm only")
	}
	source := os.Getenv(liveSourceVariable)
	repoName, ok := liveRepoOf[source]
	if !ok {
		t.Fatalf("%s must be %q or %q", liveSourceVariable, ChannelUpstream, ChannelUnsloth)
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	client := fetch.New(fetch.Options{
		UserAgent: "spork-live-test",
		CacheDir:  filepath.Join(t.TempDir(), "releases"),
	})
	repo, err := parseLiveRepo(repoName)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Releases(ctx, repo)
	if err != nil {
		t.Fatalf("read the releases: %v", err)
	}
	rel, found := newestLiveRelease(source, res.Releases)
	if !found {
		t.Fatalf("the repository %s has no build that Spork can name", repoName)
	}
	files, err := ReadFiles(ctx, client, source, repoName, rel, Platform)
	if err != nil {
		t.Fatalf("check the release: %v", err)
	}
	t.Logf("tag %s, source %s, checksum %s, commit %q", files.Tag, source, files.Checksum, files.Commit)
	t.Logf("program %s, %d bytes, sha256 %s", files.Program.Name, files.Program.Size, files.ProgramSHA256)
	if files.Runtime != nil {
		t.Logf("runtime %s, %d bytes, sha256 %s", files.Runtime.Name, files.Runtime.Size, files.RuntimeSHA256)
	}

	root := t.TempDir()
	download := func(a fetch.Asset, sum string, dest string) {
		t.Helper()
		if _, err := client.Download(ctx, fetch.DownloadRequest{URL: a.URL, Dest: dest, Size: a.Size, SHA256: sum}); err != nil {
			t.Fatalf("download %s: %v", a.Name, err)
		}
	}
	programZip := filepath.Join(root, "program.zip")
	download(files.Program, files.ProgramSHA256, programZip)
	unpacked := filepath.Join(root, "unpacked")
	limits := fetch.Limits{MaxTotalBytes: 16 << 30, MaxFileBytes: 8 << 30, MaxEntries: 50_000}
	if err := client.ExtractZip(ctx, programZip, unpacked, limits); err != nil {
		t.Fatalf("unpack the program archive: %v", err)
	}
	copyRoot, err := CheckLayout(unpacked)
	if err != nil {
		t.Fatalf("check the layout: %v", err)
	}
	if files.Runtime != nil {
		runtimeZip := filepath.Join(root, "runtime.zip")
		download(*files.Runtime, files.RuntimeSHA256, runtimeZip)
		if err := client.ExtractZip(ctx, runtimeZip, filepath.Join(root, "runtime"), limits); err != nil {
			t.Fatalf("unpack the runtime archive: %v", err)
		}
		entries, err := os.ReadDir(filepath.Join(root, "runtime"))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			t.Logf("runtime archive holds %s", e.Name())
		}
		// The install moves each file of the runtime beside the program.
		for _, e := range entries {
			if err := os.Rename(filepath.Join(root, "runtime", e.Name()), filepath.Join(copyRoot, e.Name())); err != nil {
				t.Fatalf("place %s: %v", e.Name(), err)
			}
		}
	}
	if err := CheckComplete(copyRoot); err != nil {
		t.Fatalf("the copy is incomplete: %v", err)
	}
	inst, err := New(Deps{}).Probe(ctx, copyRoot)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	t.Logf("version %q, health %s", inst.Version, inst.Health)
	for _, p := range inst.Problems {
		t.Logf("problem %s", p.Code)
	}
	if inst.Health == engine.HealthBroken {
		t.Errorf("the copy is broken")
	}
}

// parseLiveRepo returns the feed of a GitHub repository.
func parseLiveRepo(name string) (fetch.Feed, error) {
	owner, repo, ok := strings.Cut(name, "/")
	if !ok {
		return fetch.Feed{}, os.ErrInvalid
	}
	return fetch.Feed{Owner: owner, Repo: repo}, nil
}

// newestLiveRelease returns the first release of the list that the source
// names, which is the newest publication.
func newestLiveRelease(source string, releases []fetch.Release) (fetch.Release, bool) {
	for _, r := range releases {
		if _, _, ok := ReleaseVersion(source, r.Tag, r.Prerelease); ok {
			return r, true
		}
	}
	return fetch.Release{}, false
}
