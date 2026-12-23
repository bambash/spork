package enginemgr

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/fetch"
)

// liveLibraryPinEnv lets TestLiveLibraryPin download the pinned library
// archives from their publishers. The value 1 runs every pin. The name of a
// platform, such as linux-arm64, runs that pin alone. Only the maintainer sets
// it: the archives are several hundred MB each.
const liveLibraryPinEnv = "SPORK_TEST_LIVE_LIBRARY_PIN"

// TestLiveLibraryPin proves the pinned values against the publisher: the
// archive has the pinned size and SHA-256, and each pinned file has its
// size and SHA-256 after the unpack.
func TestLiveLibraryPin(t *testing.T) {
	want := os.Getenv(liveLibraryPinEnv)
	if want == "" {
		t.Skipf("%s is not set", liveLibraryPinEnv)
	}
	client := fetch.New(fetch.Options{UserAgent: "spork-test"})
	for platform, pin := range DefaultLibraryPins() {
		if want != "1" && want != platform {
			continue
		}
		t.Run(platform, func(t *testing.T) {
			if err := checkLibraryPin(pin, pinNames(platform)); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			res, err := client.Download(t.Context(), fetch.DownloadRequest{
				URL: pin.URL, Dest: filepath.Join(dir, "archive.zip"), Size: pin.Size, SHA256: pin.SHA256,
			})
			if err != nil {
				t.Fatal(err)
			}
			files := make([]fetch.ZipFile, 0, len(pin.Files))
			for _, f := range pin.Files {
				files = append(files, fetch.ZipFile{Entry: f.Entry, Name: f.Name})
			}
			out := filepath.Join(dir, "unpacked")
			if err := client.ExtractZipFiles(t.Context(), res.Path, out, files, pinLimits(pin)); err != nil {
				t.Fatal(err)
			}
			for _, f := range pin.Files {
				path := filepath.Join(out, f.Name)
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				sum, err := fetch.HashFile(t.Context(), path)
				if err != nil {
					t.Fatal(err)
				}
				if info.Size() != f.Size || sum != f.SHA256 {
					t.Errorf("%s: size %d and SHA-256 %s, pinned %d and %s", f.Name, info.Size(), sum, f.Size, f.SHA256)
				}
			}
		})
	}
}
