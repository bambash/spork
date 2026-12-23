package doctor

import (
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/bambash/spork/internal/machine"
)

// TestSystemEnvReadsTheLoaderCache checks the real reader against the loader
// cache of the machine: the parser finds libc.so.6, and the reader finds the
// oldest glibc version name in it. The test skips when the cache is missing or
// the processor is not x86-64. It asserts no version of the CI image.
func TestSystemEnvReadsTheLoaderCache(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("this test reads the loader cache of an x86-64 system")
	}
	if _, err := os.Stat("/etc/ld.so.cache"); err != nil {
		t.Skipf("the system has no loader cache: %v", err)
	}
	env := SystemEnv()
	cache, err := env.LoaderCache()
	if err != nil {
		t.Fatal(err)
	}
	libs, err := machine.LoaderLibraries(cache, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	path, ok := existingPath(env, libs[glibcLibrary])
	if !ok {
		t.Fatalf("no file of %s exists in the loader cache", glibcLibrary)
	}
	names, err := env.LibraryVersions(path)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(names, "GLIBC_2.2.5") {
		t.Errorf("the versions of %s lack GLIBC_2.2.5: %v", glibcLibrary, names)
	}
}
