package cli

import (
	"bytes"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestInstallWordsAreTheWordsOfTheWorkbench compares each word of the install
// notices, and the labels of the steps, with the English string of the same key
// in the string table of the workbench. The table must exist: a missing file is
// a failure, not a skip.
func TestInstallWordsAreTheWordsOfTheWorkbench(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/strings/table.ts")
	if err != nil {
		t.Fatalf("read the string table of the workbench: %v", err)
	}
	text := string(raw)
	marks := strings.NewReplacer("{engine}", "%[1]s", "{version}", "%[2]s", "{repo}", "%[3]s", "{size}", "%[4]s", "{minutes}", "%[5]s")

	entry := func(key string) (string, bool) {
		re := regexp.MustCompile(`(?s)"` + regexp.QuoteMeta(key) + `":\s*"((?:[^"\\]|\\.)*)"`)
		m := re.FindStringSubmatch(text)
		if m == nil {
			return "", false
		}
		return m[1], true
	}

	keys := make([]string, 0, len(installWords))
	for key := range installWords {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		want, ok := entry(key)
		if !ok {
			t.Errorf("the string table has no entry %q", key)
			continue
		}
		if got := marks.Replace(want); got != installWords[key] {
			t.Errorf("%s:\n table: %q\n    Go: %q", key, got, installWords[key])
		}
	}

	steps := map[string]string{
		apitypes.EngineInstallStepRelease:     "engines.install.step.release",
		apitypes.EngineInstallStepPreflight:   "engines.install.step.preflight",
		apitypes.EngineInstallStepDownload:    "engines.install.step.download",
		apitypes.EngineInstallStepUnpack:      "engines.install.step.unpack",
		apitypes.EngineInstallStepLibraries:   "engines.install.step.libraries",
		apitypes.EngineInstallStepUV:          "engines.install.step.uv",
		apitypes.EngineInstallStepPlace:       "engines.install.step.place",
		apitypes.EngineInstallStepEnvironment: "engines.install.step.environment",
		apitypes.EngineInstallStepDoctor:      "engines.install.step.doctor",
		apitypes.EngineInstallStepRegister:    "engines.install.step.register",
		apitypes.EngineInstallStepMakeDefault: "engines.install.step.makeDefault",
	}
	for name, key := range steps {
		want, ok := entry(key)
		if !ok {
			t.Errorf("the string table has no entry %q", key)
			continue
		}
		if got := installStepLabel(name); got != want {
			t.Errorf("step %s: table %q, Go %q", name, want, got)
		}
	}
}

// TestInstallNoticeAsksAsTheWorkbenchDoes checks the rule of the question: a
// release that Spork cannot verify, or an engine whose facts need a
// confirmation, asks. A verified release that needs none asks nothing, and only
// the notice of the libraries is printed for it.
func TestInstallNoticeAsksAsTheWorkbenchDoes(t *testing.T) {
	verified := verifiedRelease("0.11.0")
	unverified := verifiedRelease("0.11.0")
	unverified.Verified = false
	unverified.Checksum = apitypes.EngineChecksumForge
	cases := []struct {
		name  string
		rel   apitypes.EngineRelease
		needs bool
		asks  bool
	}{
		{"verified and no facts", verified, false, false},
		{"verified and facts", verified, true, true},
		{"unverified", unverified, false, true},
		{"unverified and facts", unverified, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			all := listingOf(c.rel)
			all.Install.NeedsConfirm = c.needs
			var out bytes.Buffer
			if asks := writeInstallNotice(&out, inventedEngines()[0], c.rel, all); asks != c.asks {
				t.Errorf("asks = %t, want %t\nnotice:\n%s", asks, c.asks, out.String())
			}
		})
	}
}

// TestInstallNoticeNamesTheFactsOfAConfirmation checks that an install that
// needs a confirmation states its download, its disk space, its time, its hosts,
// its third-party code, its pinned packages and its check.
func TestInstallNoticeNamesTheFactsOfAConfirmation(t *testing.T) {
	all := listingOf(verifiedRelease("0.11.0"))
	all.Install = apitypes.EngineInstallFacts{
		NeedsConfirm: true, DownloadBytes: 120 << 20, DiskBytes: 300 << 20, Minutes: 7,
		Hosts: []string{"downloads.example.invalid", "packages.example.invalid"}, UnpinnedPackages: true,
	}
	var out bytes.Buffer
	writeInstallNotice(&out, inventedEngines()[0], all.Releases[0], all)
	got := out.String()
	for _, want := range []string{
		"Basalt 0.11.0 comes from example/basalt.",
		"Download: about ", "Disk space: about ", "Time: about 7 minutes.",
		"Spork downloads from:\n  downloads.example.invalid\n  packages.example.invalid",
		"This installs third-party code.",
		"The Python packages are pinned by version",
		"The check at the end uses the GPU.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("notice has no %q:\n%s", want, got)
		}
	}
}

// TestInstallWarnsBeforeTheQuestion checks the words of a release that Spork
// cannot verify. They come on standard error before the question, and the
// checksum sentence and the signed-manifest sentence follow the rule of the
// workbench.
func TestInstallWarnsBeforeTheQuestion(t *testing.T) {
	const question = "Install llama.cpp 0.11.0? [y/N]"
	unverified := func(checksum string, signed bool) apitypes.EngineRelease {
		rel := verifiedRelease("0.11.0")
		rel.Verified, rel.Checksum, rel.Signed = false, checksum, signed
		return rel
	}
	cases := []struct {
		name    string
		rel     apitypes.EngineRelease
		want    []string
		notWant []string
	}{
		{
			name: "checksum from the forge",
			rel:  unverified(apitypes.EngineChecksumForge, false),
			want: []string{
				"llama.cpp 0.11.0 comes from ggml-org/llama.cpp. Spork cannot check who published this release.",
				"Installing it runs its code on this machine.",
				"The checksum comes from GitHub, not from the publisher.",
			},
			notWant: []string{"The release carries a signed manifest."},
		},
		{
			name: "signed manifest",
			rel:  unverified(apitypes.EngineChecksumSigned, true),
			want: []string{
				"llama.cpp 0.11.0 comes from ggml-org/llama.cpp. Spork cannot verify this release.",
				"Installing it runs its code on this machine.",
				"The release carries a signed manifest. Spork checks the signature during the install.",
			},
			notWant: []string{"The checksum comes from GitHub"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newInstallFake(listingOf(verifiedRelease("0.1.0")))
			f.releases["llamacpp"] = listingOf(c.rel)
			all := f.releases["llamacpp"]
			all.Engine, all.Repository = "llamacpp", "ggml-org/llama.cpp"
			f.releases["llamacpp"] = all
			in := strings.NewReader("n\n")
			var out, errOut bytes.Buffer
			code := runWith(t, installDeps(f, in), in, &out, &errOut, "install", "llamacpp", "0.11.0")
			wantExit(t, code, ExitOK, &out, &errOut)
			log := errOut.String()
			q := strings.Index(log, question)
			if q < 0 {
				t.Fatalf("the question is not on standard error:\n%s", log)
			}
			for _, w := range c.want {
				i := strings.Index(log, w)
				if i < 0 || i > q {
					t.Errorf("warning %q is missing or comes after the question:\n%s", w, log)
				}
			}
			for _, w := range c.notWant {
				if strings.Contains(log, w) {
					t.Errorf("warning %q is shown, and it does not belong here:\n%s", w, log)
				}
			}
		})
	}
}
