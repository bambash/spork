package enginemgr

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// liveLibraryPinEnv, set to 1, lets TestLiveLibraryPin download each pinned
// library archive from its publisher. Only the maintainer sets it: the
// cuBLAS archive is about 280 MB.
const liveLibraryPinEnv = "SPORK_TEST_LIVE_LIBRARY_PIN"

// TestLiveLibraryPin proves the pinned values against the publisher: the
// archive has the pinned size and SHA-256, and each pinned file has its
// size and SHA-256 after the unpack.
func TestLiveLibraryPin(t *testing.T) {
	if os.Getenv(liveLibraryPinEnv) != "1" {
		t.Skipf("%s is not 1", liveLibraryPinEnv)
	}
	client := fetch.New(fetch.Options{UserAgent: "spork-test"})
	for platform, pin := range DefaultLibraryPins() {
		t.Run(platform, func(t *testing.T) {
			if err := checkLibraryPin(pin, basalt.InstallLibraries()); err != nil {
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
			if err := client.ExtractZipFiles(t.Context(), res.Path, out, files, libraryLimits()); err != nil {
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
