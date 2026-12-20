package enginemgr

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// libPath is where the fake source serves the library archive.
const libPath = "/redist/libcublas-test-archive.zip"

// testLicence is the address of the licence of the fake source. No request
// goes to it.
const testLicence = "https://example.invalid/test-licence"

// libraryFiles are the files of the fake library archive. Invented content.
func libraryFiles() map[string]string {
	return map[string]string{
		"libcublas-test-archive/bin/arm64/cublas64_13.dll":   "invented downloaded cublas",
		"libcublas-test-archive/bin/arm64/cublasLt64_13.dll": "invented downloaded cublasLt",
		"libcublas-test-archive/bin/arm64/nvblas64_13.dll":   "invented nvblas",
		"libcublas-test-archive/LICENSE":                     "invented licence text",
		"libcublas-test-archive/include/cublas.h":            "/* invented */",
	}
}

// serveLibraries serves an archive of the files at libPath and pins it for
// the test platform, with the files of libraryFiles. It returns the archive.
func (fx *fixture) serveLibraries(files map[string]string) []byte {
	fx.t.Helper()
	data := zipOf(fx.t, files)
	fx.setFile(libPath, data)
	pinned := func(entry, name string) LibraryFile {
		content := libraryFiles()[entry]
		return LibraryFile{Entry: entry, Name: name, Size: int64(len(content)), SHA256: sumHex([]byte(content))}
	}
	fx.opts.LibraryPins = map[string]LibraryPin{testPlatform: {
		Source: "the test source", Package: "libcublas", Version: "0.0.2",
		URL: fx.srv.URL + libPath, Size: int64(len(data)), SHA256: sumHex(data),
		Licence: testLicence,
		Files: []LibraryFile{
			pinned("libcublas-test-archive/bin/arm64/cublas64_13.dll", "cublas64_13.dll"),
			pinned("libcublas-test-archive/bin/arm64/cublasLt64_13.dll", "cublasLt64_13.dll"),
			pinned("libcublas-test-archive/LICENSE", "LICENSE-cublas.txt"),
		},
	}}
	return data
}

// editPin changes the pin of the test platform.
func (fx *fixture) editPin(edit func(p *LibraryPin)) {
	pin := fx.opts.LibraryPins[testPlatform]
	pin.Files = slices.Clone(pin.Files)
	edit(&pin)
	fx.opts.LibraryPins[testPlatform] = pin
}

// dropCopies forgets the known copies, so no copy can lend its libraries.
func (fx *fixture) dropCopies() {
	fx.host.mu.Lock()
	defer fx.host.mu.Unlock()
	fx.host.records = nil
	fx.host.defaultID = ""
}

func TestFirstInstallDownloadsTheLibraries(t *testing.T) {
	fx := newFixture(t)
	fx.dropCopies()
	archive := fx.serveLibraries(libraryFiles())
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, step %s, code %s: %s", end.State, end.FailedStep, end.Code, end.Message)
	}
	step := findStep(&end, apitypes.EngineInstallStepLibraries)
	if step == nil || step.State != apitypes.EngineStepDone || !strings.Contains(step.Note, "Downloaded libcublas 0.0.2 from the test source") {
		t.Errorf("libraries step = %+v", step)
	}
	bin := filepath.Join(fx.finalDir(), "bin")
	for name, want := range map[string]string{
		"cublas64_13.dll":    "invented downloaded cublas",
		"cublasLt64_13.dll":  "invented downloaded cublasLt",
		"LICENSE-cublas.txt": "invented licence text",
	} {
		if data, err := os.ReadFile(filepath.Join(bin, name)); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", name, data, err, want)
		}
	}
	for _, name := range []string{"nvblas64_13.dll", "cublas.h", "LICENSE"} {
		if _, err := os.Lstat(filepath.Join(bin, name)); err == nil {
			t.Errorf("%s is beside the program, and the pin does not name it", name)
		}
	}
	if n := fx.hitsOf(libPath); n != 1 {
		t.Errorf("downloads of the library archive = %d, want 1", n)
	}
	if _, err := os.Lstat(filepath.Join(fx.layout.EnginesDir(), stagingName)); err == nil {
		t.Error("the staging folder stays")
	}
	fx.host.mu.Lock()
	registered := slices.Clone(fx.host.registered)
	fx.host.mu.Unlock()
	if len(registered) != 1 || registered[0].Managed == nil {
		t.Fatalf("registered = %+v, want one managed copy", registered)
	}
	m := registered[0].Managed
	if m.LibrariesFrom != fx.srv.URL+libPath || m.LibrariesPackage != "libcublas 0.0.2" ||
		m.LibrariesArchiveSHA256 != sumHex(archive) || len(m.Libraries) != 3 ||
		m.Libraries[0].Name != "cublas64_13.dll" || m.Libraries[0].SHA256 != sumHex([]byte("invented downloaded cublas")) {
		t.Errorf("managed facts = %+v", m)
	}
}

func TestLibraryDownloadFailuresLeaveNothing(t *testing.T) {
	cases := []struct {
		name, code string
		setup      func(fx *fixture)
		// wantHits is the number of requests for the archive, or -1 for any.
		wantHits int
	}{
		{"another SHA-256 of the archive", apitypes.InstallFailureHashMismatch, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.editPin(func(p *LibraryPin) { p.SHA256 = strings.Repeat("cd", 32) })
		}, -1},
		{"another size of the archive", apitypes.InstallFailureSizeMismatch, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.editPin(func(p *LibraryPin) { p.Size++ })
		}, -1},
		{"an archive that lacks a library", apitypes.InstallFailureLayoutWrong, func(fx *fixture) {
			files := libraryFiles()
			delete(files, "libcublas-test-archive/bin/arm64/cublasLt64_13.dll")
			fx.serveLibraries(files)
		}, 1},
		{"a library with another SHA-256", apitypes.InstallFailureHashMismatch, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.editPin(func(p *LibraryPin) { p.Files[1].SHA256 = strings.Repeat("ef", 32) })
		}, 1},
		{"a library whose size differs from the pin", apitypes.InstallFailureSizeMismatch, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.editPin(func(p *LibraryPin) { p.Files[0].Size++ })
		}, 1},
		{"an archive entry that leaves the folder", apitypes.InstallFailureArchiveRefused, func(fx *fixture) {
			files := libraryFiles()
			files["../evil.dll"] = "invented"
			fx.serveLibraries(files)
		}, 1},
		{"no archive at the address", apitypes.InstallFailureLibraryDownload, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.removeFile(libPath)
		}, -1},
		{"an address that is not https", apitypes.InstallFailureLibraryDownload, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.editPin(func(p *LibraryPin) { p.URL = "http://" + strings.TrimPrefix(p.URL, "https://") })
		}, 0},
		{"a pin that lacks a library", apitypes.InstallFailureLibraryDownload, func(fx *fixture) {
			fx.serveLibraries(libraryFiles())
			fx.editPin(func(p *LibraryPin) { p.Files = p.Files[:1] })
		}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.dropCopies()
			tc.setup(fx)
			in := fx.installer()
			if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if end.State != apitypes.EngineInstallFailed || end.FailedStep != apitypes.EngineInstallStepLibraries ||
				end.Code != tc.code || end.Message == "" {
				t.Errorf("end = state %s, step %q, code %q (%s); want failed at libraries with %s",
					end.State, end.FailedStep, end.Code, end.Message, tc.code)
			}
			if n := fx.hitsOf(libPath); tc.wantHits >= 0 && n != tc.wantHits {
				t.Errorf("requests for the archive = %d, want %d", n, tc.wantHits)
			}
			fx.assertNothingWritten("")
		})
	}
}

func TestARedirectOfTheLibraryArchiveToAnotherBodyIsRefused(t *testing.T) {
	cases := []struct {
		name, code string
		// wrong returns the body that the other host serves.
		wrong func(archive []byte) []byte
	}{
		{"the same size with other bytes", apitypes.InstallFailureHashMismatch, func(archive []byte) []byte {
			b := bytes.Clone(archive)
			b[len(b)-1] ^= 0xff
			return b
		}},
		{"another size", apitypes.InstallFailureSizeMismatch, func(archive []byte) []byte {
			return append(bytes.Clone(archive), "invented extra bytes"...)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.dropCopies()
			archive := fx.serveLibraries(libraryFiles())
			wrong := tc.wrong(archive)
			var otherHits atomic.Int32
			// Another server is another host to the client. The fixture's
			// client trusts it, because every test server uses the same certificate.
			other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				otherHits.Add(1)
				http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(wrong))
			}))
			t.Cleanup(other.Close)
			fx.redirect(libPath, other.URL+"/elsewhere/archive.zip")

			in := fx.installer()
			if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if end.State != apitypes.EngineInstallFailed || end.FailedStep != apitypes.EngineInstallStepLibraries ||
				end.Code != tc.code || end.Message == "" {
				t.Errorf("end = state %s, step %q, code %q (%s); want failed at libraries with %s",
					end.State, end.FailedStep, end.Code, end.Message, tc.code)
			}
			if fx.hitsOf(libPath) < 1 || otherHits.Load() < 1 {
				t.Errorf("requests: fixture = %d, other host = %d; want the redirect followed", fx.hitsOf(libPath), otherHits.Load())
			}
			fx.assertNothingWritten("")
		})
	}
}

func TestAKnownCopyLendsTheLibrariesBeforeAnyDownload(t *testing.T) {
	fx := newFixture(t)
	fx.serveLibraries(libraryFiles())
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	if n := fx.hitsOf(libPath); n != 0 {
		t.Errorf("requests for the library archive = %d, want 0: a known copy comes first", n)
	}
	if step := findStep(&end, apitypes.EngineInstallStepLibraries); step == nil || !strings.HasPrefix(step.Note, "Copied from ") {
		t.Errorf("libraries step = %+v, want a copy", step)
	}
	data, err := os.ReadFile(filepath.Join(fx.finalDir(), "bin", "cublas64_13.dll"))
	if err != nil || string(data) != "invented cublas" {
		t.Errorf("cublas64_13.dll = %q, %v; want the file of the known copy", data, err)
	}
}

func TestACopyWithLibrariesOutsideItsBinFolderLeadsToTheDownload(t *testing.T) {
	fx := newFixture(t)
	writeFiles(t, fx.oldRoot, map[string]string{
		"lib/cublas64_13.dll": "invented cublas", "lib/cublasLt64_13.dll": "invented cublasLt", "lib/basalt.exe": "old",
	})
	fx.host.records[0].Executable = filepath.Join(fx.oldRoot, "lib", "basalt.exe")
	fx.serveLibraries(libraryFiles())
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	if end := fx.wait(); end.State != apitypes.EngineInstallDone {
		t.Fatalf("state = %s, code %s: %s", end.State, end.Code, end.Message)
	}
	if n := fx.hitsOf(libPath); n != 1 {
		t.Errorf("requests for the library archive = %d, want 1", n)
	}
}

func TestReleasesNameTheLicenceOnlyWhenAnInstallCanDownloadLibraries(t *testing.T) {
	// No pin for the platform: an install can download nothing.
	fx := newFixture(t)
	out, err := fx.installer().Releases(t.Context(), "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.LibrariesLicence != "" {
		t.Errorf("licence without a pin = %q, want none", out.LibrariesLicence)
	}

	// A pin for the platform: the answer names its licence, and sends no
	// request to the source.
	fx = newFixture(t)
	fx.serveLibraries(libraryFiles())
	out, err = fx.installer().Releases(t.Context(), "basalt", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.LibrariesLicence != testLicence {
		t.Errorf("licence = %q, want %q", out.LibrariesLicence, testLicence)
	}
	if n := fx.hitsOf(libPath); n != 0 {
		t.Errorf("requests for the library archive = %d, want 0", n)
	}
}

func TestCancelDuringTheLibraryDownloadLeavesNothing(t *testing.T) {
	fx := newFixture(t)
	fx.dropCopies()
	fx.serveLibraries(libraryFiles())
	fx.hold(libPath)
	in := fx.installer()
	job, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	fx.waitStarted()
	if _, err := in.Cancel(t.Context(), "basalt", job.ID); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.State != apitypes.EngineInstallCancelled || end.Code != apitypes.InstallFailureCancelled ||
		end.FailedStep != apitypes.EngineInstallStepLibraries {
		t.Errorf("end = state %s, code %s, step %s; want cancelled at libraries", end.State, end.Code, end.FailedStep)
	}
	fx.assertNothingWritten("")
}
