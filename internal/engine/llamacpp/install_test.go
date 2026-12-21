package llamacpp

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
)

// installTree writes the files of a test folder, with names that use slashes.
func installTree(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, name := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("invented"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// installCode returns the install code of err, or "" when err has none.
func installCode(err error) string {
	var coded *InstallError
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// assetNamed returns an asset with the name and no digest.
func assetNamed(name string) fetch.Asset {
	return fetch.Asset{Name: name, URL: "https://example.test/" + name, Size: 1 << 20}
}

func TestSourceFor(t *testing.T) {
	for _, tc := range []struct {
		repo, want string
	}{
		{"ggml-org/llama.cpp", ChannelUpstream},
		{"someone/llama.cpp-fork", ChannelUpstream},
		{"https://forge.example/team/llama.cpp", ChannelUpstream},
		{"unslothai/llama.cpp", ChannelUnsloth},
		{"UnSlothAI/llama.cpp", ChannelUnsloth},
		{"https://forge.example/unslothai/llama.cpp", ChannelUnsloth},
		{"not a repository", ChannelUpstream},
	} {
		if got := SourceFor(tc.repo); got != tc.want {
			t.Errorf("SourceFor(%q) = %q, want %q", tc.repo, got, tc.want)
		}
	}
}

func TestReleaseVersion(t *testing.T) {
	for _, tc := range []struct {
		name, source, tag string
		marked            bool
		version           string
		prerelease, ok    bool
	}{
		{"upstream build", ChannelUpstream, "b13559", false, "b13559", false, true},
		{"upstream build is not a pre-release though marked", ChannelUpstream, "b13559", true, "b13559", false, true},
		{"upstream version release does not belong", ChannelUpstream, "v1.2.0", false, "", false, false},
		{"upstream tag with a suffix does not belong", ChannelUpstream, "b13559-mix-ed41b12", false, "", false, false},
		{"unsloth build", ChannelUnsloth, "b13171-mix-ed41b12", false, "b13171-mix-ed41b12", false, true},
		{"unsloth mark counts", ChannelUnsloth, "b13171-mix-ed41b12", true, "b13171-mix-ed41b12", true, true},
		{"unsloth build without commit does not belong", ChannelUnsloth, "b13171", false, "", false, false},
		{"unsloth upper-case commit does not belong", ChannelUnsloth, "b13171-mix-ED41B12", false, "", false, false},
		{"unknown source", "vllm", "b13559", false, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version, prerelease, ok := ReleaseVersion(tc.source, tc.tag, tc.marked)
			if version != tc.version || prerelease != tc.prerelease || ok != tc.ok {
				t.Errorf("ReleaseVersion = (%q, %t, %t), want (%q, %t, %t)",
					version, prerelease, ok, tc.version, tc.prerelease, tc.ok)
			}
		})
	}
}

func TestPickAssetsUpstream(t *testing.T) {
	const tag = "b13559"
	program := "llama-" + tag + "-bin-win-cuda-13.5-arm64.zip"
	runtime := "cudart-llama-bin-win-cuda-13.5-arm64.zip"
	other := []string{
		"llama-" + tag + "-bin-win-cuda-13.5-x64.zip",
		"llama-" + tag + "-bin-win-cpu-arm64.zip",
		"llama-" + tag + "-bin-win-vulkan-arm64.zip",
		"llama-" + tag + "-bin-win-cuda-12.4-arm64.zip",
		"cudart-llama-bin-win-cuda-12.4-arm64.zip",
		"llama-b13558-bin-win-cuda-13.5-arm64.zip",
		"llama-" + tag + "-bin-win-cuda-13.5-arm64.zip.sig",
	}
	names := func(extra ...string) []fetch.Asset {
		var out []fetch.Asset
		for _, n := range append(slices.Clone(other), extra...) {
			out = append(out, assetNamed(n))
		}
		return out
	}
	t.Run("picks the program and the runtime of the same CUDA version", func(t *testing.T) {
		p, r, err := PickAssets(ChannelUpstream, names(program, runtime), tag, Platform)
		if err != nil {
			t.Fatalf("PickAssets: %v", err)
		}
		if p.Name != program || r == nil || r.Name != runtime {
			t.Errorf("picked %q and %v, want %q and %q", p.Name, r, program, runtime)
		}
	})
	for _, tc := range []struct {
		name     string
		assets   []fetch.Asset
		platform string
	}{
		{"two programs", names(program, "llama-"+tag+"-bin-win-cuda-13.6-arm64.zip", runtime), Platform},
		{"no program", names(runtime), Platform},
		{"no runtime", names(program), Platform},
		{"runtime of another CUDA version", names(program, "cudart-llama-bin-win-cuda-13.4-arm64.zip"), Platform},
		{"another platform", names(program, runtime), "linux-arm64"},
		{"upper-case program name", names("LLAMA-"+tag+"-BIN-WIN-CUDA-13.5-ARM64.ZIP", runtime), Platform},
		{"upper-case runtime name", names(program, "CUDART-llama-bin-win-cuda-13.5-arm64.zip"), Platform},
		{"prefixed program name", names("old-"+program, runtime), Platform},
		{"prefixed runtime name", names(program, "x"+runtime), Platform},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := PickAssets(ChannelUpstream, tc.assets, tag, tc.platform)
			if got := installCode(err); got != apitypes.InstallFailureNoAsset {
				t.Errorf("code = %q (err %v), want %q", got, err, apitypes.InstallFailureNoAsset)
			}
		})
	}
	t.Run("a name is matched as a whole", func(t *testing.T) {
		assets := names(program, runtime)
		assets = append(assets, assetNamed("xllama-"+tag+"-bin-win-cuda-13.5-arm64.zip"))
		if _, _, err := PickAssets(ChannelUpstream, assets, tag, Platform); err != nil {
			t.Errorf("PickAssets with a longer name beside the program: %v", err)
		}
	})
}

func TestPickAssetsUnsloth(t *testing.T) {
	const tag = "b13171-mix-ed41b12"
	program := "app-" + tag + "-windows-arm64-cuda13-portable.zip"
	t.Run("picks the portable archive only", func(t *testing.T) {
		assets := []fetch.Asset{
			assetNamed("app-b13171-mix-ed41b12-windows-x64-cuda13-portable.zip"),
			assetNamed("app-b13170-mix-ed41b12-windows-arm64-cuda13-portable.zip"),
			assetNamed(program),
			assetNamed(UnslothChecksumFile),
		}
		p, r, err := PickAssets(ChannelUnsloth, assets, tag, Platform)
		if err != nil {
			t.Fatalf("PickAssets: %v", err)
		}
		if p.Name != program || r != nil {
			t.Errorf("picked %q and %v, want %q and no runtime", p.Name, r, program)
		}
	})
	t.Run("no portable archive", func(t *testing.T) {
		_, _, err := PickAssets(ChannelUnsloth, []fetch.Asset{assetNamed(UnslothChecksumFile)}, tag, Platform)
		if got := installCode(err); got != apitypes.InstallFailureNoAsset {
			t.Errorf("code = %q, want %q", got, apitypes.InstallFailureNoAsset)
		}
	})
}

func TestParseChecksumManifest(t *testing.T) {
	const tag = "b13171-mix-ed41b12"
	const repo = "unslothai/llama.cpp"
	commit := strings.Repeat("ab", 20)
	sum := strings.Repeat("cd", 32)
	good := `{"schema":1,"release_tag":"` + tag + `","source_repo":"unslothai/llama.cpp","source_commit":"` + commit +
		`","artifacts":{"app.zip":{"sha256":"` + sum + `","kind":"archive"}}}`
	t.Run("reads schema 1", func(t *testing.T) {
		m, err := ParseChecksumManifest([]byte(good), tag, repo)
		if err != nil {
			t.Fatalf("ParseChecksumManifest: %v", err)
		}
		got, ok := m.SHA256("app.zip")
		if !ok || got != sum || m.Commit != commit {
			t.Errorf("SHA256 = %q, %t; commit %q", got, ok, m.Commit)
		}
		if _, ok := m.SHA256("other.zip"); ok {
			t.Errorf("a file that the manifest does not name has a digest")
		}
	})
	for _, tc := range []struct {
		name, body, tag, repo, code string
	}{
		{"another release tag", good, "b13170-mix-ed41b12", repo, apitypes.InstallFailureManifestMismatch},
		{"another source repository", good, tag, "unslothai/other", apitypes.InstallFailureManifestMismatch},
		{"schema 2", strings.Replace(good, `"schema":1`, `"schema":2`, 1), tag, repo, apitypes.InstallFailureManifestSchema},
		{"no schema", strings.Replace(good, `"schema":1,`, ``, 1), tag, repo, apitypes.InstallFailureManifestSchema},
		{"bad hex", strings.Replace(good, sum, strings.Repeat("zz", 32), 1), tag, repo, apitypes.InstallFailureManifestUnreadable},
		{"short digest", strings.Replace(good, sum, "abc", 1), tag, repo, apitypes.InstallFailureManifestUnreadable},
		{"no commit", strings.Replace(good, commit, "main", 1), tag, repo, apitypes.InstallFailureManifestUnreadable},
		{"not JSON", "<html>", tag, repo, apitypes.InstallFailureManifestUnreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseChecksumManifest([]byte(tc.body), tc.tag, tc.repo)
			if got := installCode(err); got != tc.code {
				t.Errorf("code = %q (err %v), want %q", got, err, tc.code)
			}
		})
	}
}

func TestCheckLayout(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		want  string
		code  string
	}{
		{"flat", []string{ExecutableName, serverLibrary, "ggml-cuda.dll"}, "", ""},
		{"one top folder", []string{"llama-b1/" + ExecutableName, "llama-b1/" + serverLibrary}, "llama-b1", ""},
		{"build bin release", []string{"build/bin/Release/" + ExecutableName, "build/bin/Release/" + serverLibrary}, "build/bin/Release", ""},
		{"no program", []string{"README.txt", serverLibrary}, "", apitypes.InstallFailureLayoutWrong},
		{"no server library", []string{ExecutableName}, "", apitypes.InstallFailureLayoutWrong},
		{"two top folders", []string{"a/" + ExecutableName, "a/" + serverLibrary, "b/readme.txt"}, "", apitypes.InstallFailureLayoutWrong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			installTree(t, dir, tc.files...)
			root, err := CheckLayout(dir)
			if got := installCode(err); got != tc.code {
				t.Fatalf("code = %q (err %v), want %q", got, err, tc.code)
			}
			if tc.code != "" {
				return
			}
			if want := filepath.Join(dir, filepath.FromSlash(tc.want)); root != want {
				t.Errorf("root = %q, want %q", root, want)
			}
		})
	}
}

func TestCheckComplete(t *testing.T) {
	full := []string{ExecutableName, serverLibrary, "ggml-cuda.dll", "cudart64_13.dll", "cublas64_13.dll", "cublasLt64_13.dll"}
	t.Run("a complete copy passes", func(t *testing.T) {
		dir := t.TempDir()
		installTree(t, dir, full...)
		if err := CheckComplete(dir); err != nil {
			t.Errorf("CheckComplete: %v", err)
		}
	})
	for _, missing := range []struct{ file, pattern string }{
		{"cublasLt64_13.dll", "cublasLt64_*.dll"},
		{"cudart64_13.dll", "cudart64_*.dll"},
		{"cublas64_13.dll", "cublas64_*.dll"},
		{"ggml-cuda.dll", "ggml-cuda.dll"},
	} {
		t.Run("names "+missing.pattern, func(t *testing.T) {
			dir := t.TempDir()
			var files []string
			for _, f := range full {
				if f != missing.file {
					files = append(files, f)
				}
			}
			installTree(t, dir, files...)
			err := CheckComplete(dir)
			if got := installCode(err); got != apitypes.InstallFailureRuntimeMissing {
				t.Fatalf("code = %q (err %v), want %q", got, err, apitypes.InstallFailureRuntimeMissing)
			}
			if !strings.Contains(err.Error(), missing.pattern) {
				t.Errorf("message %q does not name %s", err.Error(), missing.pattern)
			}
		})
	}
	t.Run("a library on PATH does not count", func(t *testing.T) {
		dir := t.TempDir()
		installTree(t, dir, ExecutableName, serverLibrary, "ggml-cuda.dll", "cudart64_13.dll", "cublas64_13.dll")
		pathDir := t.TempDir()
		installTree(t, pathDir, "cublasLt64_13.dll")
		t.Setenv("PATH", pathDir)
		if got := installCode(CheckComplete(dir)); got != apitypes.InstallFailureRuntimeMissing {
			t.Errorf("code = %q, want %q", got, apitypes.InstallFailureRuntimeMissing)
		}
	})
}

func TestVersionCommand(t *testing.T) {
	if got := VersionArgs(); !slices.Equal(got, []string{"--version"}) {
		t.Errorf("VersionArgs = %q, want only --version", got)
	}
	env, err := VersionEnv([]string{"PATH=search-folders", "LLAMA_ARG_CTX_SIZE=4096", "LLAMA_API_KEY=invented-key", "GGML_CUDA_NO_PINNED=1", "HF_TOKEN=invented"})
	if err != nil {
		t.Fatalf("VersionEnv: %v", err)
	}
	joined := strings.Join(env, "\n")
	for _, refused := range []string{"LLAMA_", "GGML_", "HF_", "invented"} {
		if strings.Contains(joined, refused) {
			t.Errorf("the environment of --version holds %q: %q", refused, env)
		}
	}
	if !slices.ContainsFunc(env, func(s string) bool { return strings.HasPrefix(strings.ToUpper(s), "PATH=") }) {
		t.Errorf("the environment of --version lost PATH: %q", env)
	}
}
