package enginemgr

import (
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine/basalt"
)

// pinNames returns the names that the pin of a platform must give: the
// libraries that the loader of Linux finds, or the Windows files of Basalt.
func pinNames(platform string) []string {
	if isLinuxPlatform(platform) {
		return basalt.LoaderLibraries()
	}
	return basalt.InstallLibraries()
}

// TestDefaultLibraryPinIsComplete checks the pinned cuBLAS of each platform:
// NVIDIA's address, a size, a SHA-256, and a complete entry for each library
// of Basalt and for the licence. The Linux pins are the wheels of NVIDIA on
// PyPI, which hold the files under the folder nvidia/cu13/lib.
func TestDefaultLibraryPinIsComplete(t *testing.T) {
	pins := DefaultLibraryPins()
	cases := []struct {
		platform, pkg, version, file, host string
		prefixes                           []string
	}{
		{"windows-arm64", "libcublas", "13.10.0.20", "libcublas-windows-arm64-13.10.0.20-archive.zip",
			"https://developer.download.nvidia.com/compute/cuda/redist/libcublas/windows-arm64/",
			[]string{"libcublas-windows-arm64-13.10.0.20-archive/"}},
		{"linux-arm64", "nvidia-cublas", "13.11.0.59", "nvidia_cublas-13.11.0.59-py3-none-manylinux2014_aarch64.manylinux_2_17_aarch64.whl",
			"https://files.pythonhosted.org/packages/7d/ab/",
			[]string{"nvidia/cu13/lib/", "nvidia_cublas-13.11.0.59.dist-info/licenses/"}},
		{"linux-x64", "nvidia-cublas", "13.11.0.59", "nvidia_cublas-13.11.0.59-py3-none-manylinux1_x86_64.manylinux_2_5_x86_64.whl",
			"https://files.pythonhosted.org/packages/04/00/",
			[]string{"nvidia/cu13/lib/", "nvidia_cublas-13.11.0.59.dist-info/licenses/"}},
	}
	if len(pins) != len(cases) {
		t.Errorf("the pins name %d platforms, want %d", len(pins), len(cases))
	}
	for _, c := range cases {
		t.Run(c.platform, func(t *testing.T) {
			pin, ok := pins[c.platform]
			if !ok {
				t.Fatalf("no pinned cuBLAS for %s", c.platform)
			}
			if err := checkLibraryPin(pin, pinNames(c.platform)); err != nil {
				t.Fatal(err)
			}
			if pin.Source != "NVIDIA" || pin.Package != c.pkg || pin.Version != c.version {
				t.Errorf("pin = %s %s %s", pin.Source, pin.Package, pin.Version)
			}
			if !strings.HasPrefix(pin.URL, c.host) || path.Base(pin.URL) != c.file {
				t.Errorf("the address %q is not the pinned file %s under %s", pin.URL, c.file, c.host)
			}
			if pin.Licence != nvidiaLicence {
				t.Errorf("the licence = %q, want the CUDA EULA", pin.Licence)
			}
			for _, f := range pin.Files {
				if !slices.ContainsFunc(c.prefixes, func(p string) bool { return strings.HasPrefix(f.Entry, p) }) {
					t.Errorf("the entry %q is not in a folder of the archive", f.Entry)
				}
			}
			if !slices.ContainsFunc(pin.Files, func(f LibraryFile) bool { return f.Name == "LICENSE-cublas.txt" }) {
				t.Error("the licence of NVIDIA is not pinned")
			}
		})
	}
}

func TestCheckLibraryPinRefusesAnIncompletePin(t *testing.T) {
	good := DefaultLibraryPins()["windows-arm64"]
	cases := map[string]func(p *LibraryPin){
		"an address that is not https": func(p *LibraryPin) { p.URL = "http://example.invalid/a.zip" },
		"no size":                      func(p *LibraryPin) { p.Size = 0 },
		"no licence":                   func(p *LibraryPin) { p.Licence = "" },
		"a short hash":                 func(p *LibraryPin) { p.SHA256 = "abc" },
		"a file name with a folder": func(p *LibraryPin) {
			p.Files = append(p.Files, LibraryFile{Entry: "x", Name: "bin/x.dll", Size: 1, SHA256: strings.Repeat("ab", 32)})
		},
		"a file without a hash": func(p *LibraryPin) { p.Files[0].SHA256 = "" },
		"a library missing":     func(p *LibraryPin) { p.Files = p.Files[1:] },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			pin := good
			pin.Files = slices.Clone(good.Files)
			edit(&pin)
			if err := checkLibraryPin(pin, basalt.InstallLibraries()); err == nil {
				t.Error("the pin was accepted")
			}
		})
	}
}
