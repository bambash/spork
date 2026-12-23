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
	for platform, pin := range DefaultLibraryPins() {
		if want != "1" && want != platform {
			continue
		}
		t.Run(platform, func(t *testing.T) {
			if err := checkLibraryPin(pin, pinNames(platform)); err != nil {
				t.Fatal(err)
			}
			// Everything goes into the temporary folder of the test, and the
			// client keeps its cache there too.
			dir := t.TempDir()
			client := fetch.New(fetch.Options{UserAgent: "spork-test", CacheDir: filepath.Join(dir, "cache")})
			// The whole wheel: its size and SHA-256 before anything is unpacked.
			res, err := client.Download(t.Context(), wheelRequest(pin, filepath.Join(dir, "archive.zip")))
			if err != nil {
				t.Fatal(err)
			}
			// The unpack under the limits of the pin, and each file after it.
			out := filepath.Join(dir, "unpacked")
			if err := client.ExtractZipFiles(t.Context(), res.Path, out, zipFilesOf(pin), pinLimits(pin)); err != nil {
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
