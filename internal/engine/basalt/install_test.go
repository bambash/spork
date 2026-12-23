package basalt

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/blake2b"

	"github.com/bambash/spork/internal/fetch"
)

// testSigner signs as the minisign tool does, with a key of the test.
type testSigner struct {
	private ed25519.PrivateKey
	keyID   uint64
}

func newTestSigner(t *testing.T) testSigner {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	return testSigner{private: private, keyID: binary.LittleEndian.Uint64(id[:])}
}

// publicKey returns the public key as a caller pins it.
func (s testSigner) publicKey() string {
	raw := binary.LittleEndian.AppendUint64([]byte("Ed"), s.keyID)
	return base64.StdEncoding.EncodeToString(append(raw, s.private.Public().(ed25519.PublicKey)...))
}

// sign returns the .minisig file of message with the trusted comment.
func (s testSigner) sign(message []byte, trusted string) []byte {
	digest := blake2b.Sum512(message)
	signature := ed25519.Sign(s.private, digest[:])
	global := ed25519.Sign(s.private, append(bytes.Clone(signature), trusted...))
	line := base64.StdEncoding.EncodeToString(append(binary.LittleEndian.AppendUint64([]byte("ED"), s.keyID), signature...))
	return []byte("untrusted comment: signature from a test key\n" + line + "\ntrusted comment: " + trusted + "\n" +
		base64.StdEncoding.EncodeToString(global) + "\n")
}

// testManifest returns release.json of a test release with one archive for
// the platform. The values are invented.
func testManifest(version, platform string) map[string]any {
	return map[string]any{
		"schema": 1, "version": version, "tag": "v" + version,
		"commit": strings.Repeat("ab", 20), "min_driver": 580,
		"assets": []map[string]any{{
			"name": ArchiveName(version, platform), "platform": platform,
			"size": 1234, "sha256": strings.Repeat("cd", 32), "cuda_version": "13.0.0",
		}},
	}
}

// firstAssetOf returns the first asset of a manifest of testManifest.
func firstAssetOf(m map[string]any) map[string]any {
	return m["assets"].([]map[string]any)[0]
}

func marshalManifest(t *testing.T, m map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// wantInstallCode checks that err is an InstallError with the code.
func wantInstallCode(t *testing.T, err error, code string) {
	t.Helper()
	var ie *InstallError
	if !errors.As(err, &ie) {
		t.Fatalf("err = %v, want an InstallError with the code %s", err, code)
	}
	if ie.Code != code {
		t.Errorf("code = %s, want %s (%s)", ie.Code, code, ie.Message)
	}
}

func TestVerifyManifestTakesASignedManifestOfTheRelease(t *testing.T) {
	signer := newTestSigner(t)
	body := marshalManifest(t, testManifest("1.2.0", "windows-arm64"))
	spec := InstallSpec{DownloadBase: "https://downloads.example/", PublicKey: signer.publicKey()}
	got, err := spec.VerifyManifest(body, signer.sign(body, "basalt v1.2.0"), "1.2.0", "windows-arm64")
	if err != nil {
		t.Fatal(err)
	}
	want := ReleaseArchive{
		Version: "1.2.0", Tag: "v1.2.0", Commit: strings.Repeat("ab", 20), MinDriver: 580,
		Name: "basalt-v1.2.0-windows-arm64.zip", Size: 1234, SHA256: strings.Repeat("cd", 32),
		URL:         "https://downloads.example/v1.2.0/basalt-v1.2.0-windows-arm64.zip",
		CUDAVersion: "13.0.0",
		Verified:    true,
	}
	if got != want {
		t.Errorf("archive = %+v, want %+v", got, want)
	}
}

// TestCUDAMajor checks the major version that a manifest names. An empty
// text is CUDA 13, and a text that is not a CUDA release is not read.
func TestCUDAMajor(t *testing.T) {
	for _, tt := range []struct {
		text  string
		major int
		ok    bool
	}{
		{"", 13, true},
		{"13", 13, true},
		{"13.0.2", 13, true},
		{"14.0.0", 14, true},
		{"abc", 0, false},
		{"13.x", 0, false},
		{"-1", 0, false},
		{" 13", 0, false},
	} {
		major, ok := CUDAMajor(tt.text)
		if major != tt.major || ok != tt.ok {
			t.Errorf("CUDAMajor(%q) = %d, %v; want %d, %v", tt.text, major, ok, tt.major, tt.ok)
		}
	}
}

func TestVerifyManifestRefuses(t *testing.T) {
	const p = "windows-arm64"
	// verifyEdited signs m with comment and checks it as the release 1.2.0.
	verifyEdited := func(t *testing.T, s testSigner, m map[string]any, comment string) error {
		body := marshalManifest(t, m)
		spec := InstallSpec{DownloadBase: "https://downloads.example/", PublicKey: s.publicKey()}
		_, err := spec.VerifyManifest(body, s.sign(body, comment), "1.2.0", p)
		return err
	}
	cases := []struct {
		name string
		code string
		run  func(t *testing.T, s testSigner) error
	}{
		{"another key signed it", "signature_bad", func(t *testing.T, s testSigner) error {
			body := marshalManifest(t, testManifest("1.2.0", p))
			other := newTestSigner(t)
			spec := InstallSpec{DownloadBase: "https://downloads.example/", PublicKey: s.publicKey()}
			_, err := spec.VerifyManifest(body, other.sign(body, "basalt v1.2.0"), "1.2.0", p)
			return err
		}},
		{"the body changed after signing", "signature_bad", func(t *testing.T, s testSigner) error {
			body := marshalManifest(t, testManifest("1.2.0", p))
			sig := s.sign(body, "basalt v1.2.0")
			spec := InstallSpec{DownloadBase: "https://downloads.example/", PublicKey: s.publicKey()}
			_, err := spec.VerifyManifest(append(bytes.Clone(body), ' '), sig, "1.2.0", p)
			return err
		}},
		{"a manifest of 1.1.0 asked as 1.2.0", "manifest_mismatch", func(t *testing.T, s testSigner) error {
			return verifyEdited(t, s, testManifest("1.1.0", p), "basalt v1.1.0")
		}},
		{"the comment of 1.2.0 over a manifest of 1.1.0", "manifest_mismatch", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			m["version"] = "1.1.0"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"a tag of 1.1.0 in a manifest of 1.2.0", "manifest_mismatch", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			m["tag"] = "v1.1.0"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"schema 2", "manifest_schema", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			m["schema"] = 2
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"schema as a text", "manifest_unreadable", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			m["schema"] = "1"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"only a linux archive", "no_asset_for_platform", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			firstAssetOf(m)["platform"] = "linux-x64"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"two archives for the platform", "no_asset_for_platform", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			a := firstAssetOf(m)
			m["assets"] = []map[string]any{a, a}
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"an archive name with a folder", "manifest_unreadable", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			firstAssetOf(m)["name"] = "../basalt.zip"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"a SHA-256 of 63 digits", "manifest_unreadable", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			firstAssetOf(m)["sha256"] = strings.Repeat("cd", 31) + "c"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
		{"a commit that is a branch name", "manifest_unreadable", func(t *testing.T, s testSigner) error {
			m := testManifest("1.2.0", p)
			m["commit"] = "main"
			return verifyEdited(t, s, m, "basalt v1.2.0")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSigner(t)
			wantInstallCode(t, tc.run(t, s), tc.code)
		})
	}
}

// writeTree writes the files and makes the folders under root.
func writeTree(t *testing.T, root string, files map[string]string, dirs []string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckLayout(t *testing.T) {
	const top = "basalt-v1.2.0-windows-arm64/"
	good := map[string]string{
		top + "bin/basalt.exe": "invented launcher",
		top + "pyproject.toml": "[project]\n",
		top + "uv.lock":        "version = 1\n",
	}
	cases := []struct {
		name    string
		files   map[string]string
		dirs    []string
		wantErr bool
	}{
		{name: "the right layout", files: good},
		{name: "two top entries", files: map[string]string{"a/x": "x", "b/y": "y"}, wantErr: true},
		{name: "a top folder with another name", files: map[string]string{"other/bin/basalt.exe": "x", "other/pyproject.toml": "x", "other/uv.lock": "x"}, wantErr: true},
		{name: "no uv.lock", files: map[string]string{top + "bin/basalt.exe": "x", top + "pyproject.toml": "x"}, wantErr: true},
		{name: "the launcher is a folder", files: map[string]string{top + "pyproject.toml": "x", top + "uv.lock": "x"},
			dirs: []string{top + "bin/basalt.exe"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, tc.files, tc.dirs)
			root, err := CheckLayout(dir, "1.2.0", "windows-arm64")
			if tc.wantErr {
				wantInstallCode(t, err, "layout_wrong")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(dir, "basalt-v1.2.0-windows-arm64"); root != want {
				t.Errorf("root = %s, want %s", root, want)
			}
		})
	}
}

func TestArchiveNameUsesThePlatformFormat(t *testing.T) {
	if got, want := ArchiveName("1.2.0", "linux-x64"), "basalt-v1.2.0-linux-x64.tar.gz"; got != want {
		t.Errorf("Linux archive = %q, want %q", got, want)
	}
	if got, want := ArchiveName("1.2.0", "windows-arm64"), "basalt-v1.2.0-windows-arm64.zip"; got != want {
		t.Errorf("Windows archive = %q, want %q", got, want)
	}
}

func TestCheckLayoutLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux executable bits are not available on Windows")
	}
	dir := t.TempDir()
	const top = "basalt-v1.2.0-linux-x64"
	writeTree(t, dir, map[string]string{
		top + "/bin/basalt":     "invented launcher",
		top + "/pyproject.toml": "[project]\n",
		top + "/uv.lock":        "version = 1\n",
	}, nil)
	if err := os.Chmod(filepath.Join(dir, top, "bin", "basalt"), 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := CheckLayout(dir, "1.2.0", "linux-x64")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, top); root != want {
		t.Errorf("root = %q, want %q", root, want)
	}
}

func TestCheckLayoutLinuxRequiresExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux executable bits are not available on Windows")
	}
	dir := t.TempDir()
	const top = "basalt-v1.2.0-linux-x64"
	writeTree(t, dir, map[string]string{
		top + "/bin/basalt":     "invented launcher",
		top + "/pyproject.toml": "[project]\n",
		top + "/uv.lock":        "version = 1\n",
	}, nil)
	_, err := CheckLayout(dir, "1.2.0", "linux-x64")
	wantInstallCode(t, err, "layout_wrong")
}

func TestInstallLibrariesForPlatform(t *testing.T) {
	if got := InstallLibrariesForPlatform("linux-x64"); len(got) != 0 {
		t.Errorf("Linux libraries = %q, want none", got)
	}
	if got, want := InstallLibrariesForPlatform("windows-arm64"), InstallLibraries(); !slices.Equal(got, want) {
		t.Errorf("Windows libraries = %q, want %q", got, want)
	}
}

func TestReadManifestOverTheNetwork(t *testing.T) {
	signer := newTestSigner(t)
	body := marshalManifest(t, testManifest("1.2.0", "windows-arm64"))
	sig := signer.sign(body, "basalt v1.2.0")
	var requests atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/dl/v1.2.0/release.json":
			_, _ = w.Write(body)
		case "/dl/v1.2.0/release.json.minisig":
			_, _ = w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := fetch.New(fetch.Options{HTTPClient: srv.Client()})
	spec := InstallSpec{DownloadBase: srv.URL + "/dl", PublicKey: signer.publicKey()}

	got, err := spec.ReadManifest(t.Context(), client, "1.2.0", "windows-arm64")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "basalt-v1.2.0-windows-arm64.zip" || got.Tag != "v1.2.0" || got.URL != srv.URL+"/dl/v1.2.0/basalt-v1.2.0-windows-arm64.zip" {
		t.Errorf("archive = %+v", got)
	}
	if !got.Verified {
		t.Error("a manifest with a valid signature is not verified")
	}
	if n := requests.Load(); n != 2 {
		t.Errorf("requests after the first read = %d, want 2", n)
	}

	_, err = spec.ReadManifest(t.Context(), client, "1.3.0", "windows-arm64")
	wantInstallCode(t, err, "release_not_found")
	if n := requests.Load(); n != 3 {
		t.Errorf("requests after the missing release = %d, want 3", n)
	}

	_, err = spec.ReadManifest(t.Context(), client, "1.2", "windows-arm64")
	wantInstallCode(t, err, "manifest_mismatch")
	if n := requests.Load(); n != 3 {
		t.Errorf("requests after a bad version = %d, want 3: no request for a bad version", n)
	}
}

func TestDoctorArgs(t *testing.T) {
	if got, want := DoctorArgs(45678), []string{"doctor", "--json", "--port", "45678"}; !slices.Equal(got, want) {
		t.Errorf("DoctorArgs = %q, want %q", got, want)
	}
}

func TestReadReleaseWithoutStrict(t *testing.T) {
	signer := newTestSigner(t)
	other := newTestSigner(t)
	body := marshalManifest(t, testManifest("1.2.0", "windows-arm64"))
	files := map[string][]byte{
		"/dl/v1.2.0/release.json": body,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	client := fetch.New(fetch.Options{HTTPClient: srv.Client()})
	spec := InstallSpec{DownloadBase: srv.URL + "/dl", PublicKey: signer.publicKey()}
	const sigPath = "/dl/v1.2.0/release.json.minisig"

	tests := []struct {
		name      string
		signature []byte // nil: no signature file
		strict    bool
		verified  bool
		code      string
	}{
		{name: "a signature of the pinned key", signature: signer.sign(body, "basalt v1.2.0"), verified: true},
		{name: "no signature file", verified: false},
		{name: "a signature of another key", signature: other.sign(body, "basalt v1.2.0"), verified: false},
		{name: "a valid signature with another comment", signature: signer.sign(body, "basalt v1.1.0"), code: "manifest_mismatch"},
		{name: "strict without a signature", strict: true, code: "release_not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			delete(files, sigPath)
			if tt.signature != nil {
				files[sigPath] = tt.signature
			}
			got, err := spec.ReadRelease(t.Context(), client, "1.2.0", "windows-arm64", tt.strict)
			if tt.code != "" {
				wantInstallCode(t, err, tt.code)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Verified != tt.verified {
				t.Errorf("Verified = %t, want %t", got.Verified, tt.verified)
			}
			if got.Name != "basalt-v1.2.0-windows-arm64.zip" || got.Tag != "v1.2.0" {
				t.Errorf("archive = %+v", got)
			}
		})
	}

	t.Run("no manifest", func(t *testing.T) {
		delete(files, "/dl/v1.2.0/release.json")
		_, err := spec.ReadRelease(t.Context(), client, "1.2.0", "windows-arm64", false)
		wantInstallCode(t, err, "checksum_missing")
	})
}
