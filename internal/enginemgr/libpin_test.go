package enginemgr

import (
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine/basalt"
)

// TestDefaultLibraryPinIsComplete checks the pinned cuBLAS of Windows on
// Arm: NVIDIA's address, a size, a SHA-256, and a complete entry for each
// library of Basalt and for the licence.
func TestDefaultLibraryPinIsComplete(t *testing.T) {
	pin, ok := DefaultLibraryPins()["windows-arm64"]
	if !ok {
		t.Fatal("no pinned cuBLAS for windows-arm64")
	}
	if err := checkLibraryPin(pin, basalt.InstallLibraries()); err != nil {
		t.Fatal(err)
	}
	if pin.Source != "NVIDIA" || pin.Package != "libcublas" || pin.Version != "13.10.0.20" {
		t.Errorf("pin = %s %s %s", pin.Source, pin.Package, pin.Version)
	}
	if !strings.HasPrefix(pin.URL, "https://developer.download.nvidia.com/compute/cuda/redist/libcublas/windows-arm64/") {
		t.Errorf("the address %q is not NVIDIA's redist folder for windows-arm64", pin.URL)
	}
	if pin.Licence != "https://docs.nvidia.com/cuda/eula/index.html" {
		t.Errorf("the licence = %q, want the CUDA EULA", pin.Licence)
	}
	for _, f := range pin.Files {
		if !strings.HasPrefix(f.Entry, "libcublas-windows-arm64-"+pin.Version+"-archive/") {
			t.Errorf("the entry %q is not in the top folder of the archive", f.Entry)
		}
	}
	if !slices.ContainsFunc(pin.Files, func(f LibraryFile) bool { return f.Name == "LICENSE-cublas.txt" }) {
		t.Error("the licence of NVIDIA is not pinned")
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
