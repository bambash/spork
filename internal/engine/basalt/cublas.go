package basalt

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// CublasFolder is the folder in an install root that holds the cuBLAS
// libraries that Spork put there on Linux. It holds nothing else, because the
// loader of the engine searches it first.
const CublasFolder = "spork-cublas"

// CodeCublasDir is the code of a folder for the loader that Spork does not use.
const CodeCublasDir engine.Code = "cublas_dir_refused"

// cublasDirKey is the setting that names the folder of the libraries.
const cublasDirKey = "engines.cublas_dir"

// loaderPath is the variable that the loader of Linux reads its folders from.
const loaderPath = "LD_LIBRARY_PATH"

// CublasMajor is the major version of CUDA whose cuBLAS libraries Spork knows
// how to download and check.
const CublasMajor = 13

// LoaderLibraries returns the cuBLAS files that Basalt opens on Linux. A folder
// that the loader searches must hold both.
func LoaderLibraries() []string { return []string{"libcublas.so.13", "libcublasLt.so.13"} }

// CheckCublasFolder checks a folder that an install made for the loader, with
// the rules of the folder check that a start applies to the folder of the copy:
// the owner, the modes, the entries and the links. It leaves out the access-list
// check of a start. That check reads the access lists of the folder itself and
// of the folder that a link leads to. The install sets the modes that the rules
// above check, and it calls this function on the folder that it has just
// written, so a folder that these rules refuse is never registered.
func CheckCublasFolder(folder string) error {
	_, err := checkLoaderFolder(osFolderSystem{}, folder, "the folder "+CublasFolder, "installation", os.Geteuid())
	return err
}

// ownEnv returns the variables that the adapter sets for an engine of the
// copy at root: the scrubbed set, and on Linux LD_LIBRARY_PATH with exactly
// one folder that Spork checked, given as its resolved path. The variable is
// set in the environment of the engine's processes only, never in the
// environment of Spork.
func (a *Adapter) ownEnv(root string) (map[string]string, error) {
	set := engineEnv()
	folder, err := a.cublasFolder(root)
	if err != nil {
		return nil, err
	}
	if folder != "" {
		set[loaderPath] = folder
	}
	return set, nil
}

// cublasFolder returns the resolved folder that the loader of an engine of the
// copy at root searches first, or "" when the loader searches the system. The
// setting wins over the folder of the copy. A folder that Spork cannot use is
// an error, so no engine starts without it.
//
// The folder of the copy is used only when it holds both libraries. With the
// setting empty, a folder that lacks one of them gives no variable.
func (a *Adapter) cublasFolder(root string) (string, error) {
	if a.goos != "linux" {
		return "", nil
	}
	if a.cublasDir != "" {
		return a.checkFolder(a.cublasDir, "the folder of "+cublasDirKey, cublasDirKey)
	}
	own := filepath.Join(root, CublasFolder)
	for _, name := range LoaderLibraries() {
		if !a.isFile(filepath.Join(own, name)) {
			return "", nil
		}
	}
	return a.checkFolder(own, "the folder "+CublasFolder+" of this copy", "installation")
}

// checkFolder checks a folder that the loader would search, with the rules of
// checkLoaderFolder, and the rule of the access list. It returns the resolved
// path. Both folders go through it.
func (a *Adapter) checkFolder(folder, label, key string) (string, error) {
	resolved, err := checkLoaderFolder(a.system, folder, label, key, os.Geteuid())
	if err != nil {
		return "", err
	}
	access := a.access(resolved)
	if access.Err != nil {
		return "", engine.NewError(CodeCublasDir, key,
			"Spork cannot read who can change %s, so it does not load libraries from it.", label)
	}
	if access.Open.Change {
		return "", engine.NewError(CodeCublasDir, key,
			"another account can change %s, so Spork does not load libraries from it: run \"chmod go-w\" on the folder, or make it a folder of your account.", label)
	}
	return resolved, nil
}

// plainLoaderFolder reports whether the loader of Linux can take path as one
// folder of its search list. The loader reads a colon and a semicolon as
// separators, and a dollar sign as the start of a variable.
func plainLoaderFolder(path string) bool {
	return !strings.ContainsAny(path, ":;$")
}

// HasCublasDir reports whether the setting engines.cublas_dir applies: it
// applies on Linux only, and only when it is set.
func (a *Adapter) HasCublasDir() bool {
	return a.goos == "linux" && a.cublasDir != ""
}

// CheckCublasDir returns nil when the setting engines.cublas_dir is not set or
// Spork can use its folder. Otherwise it returns why not. A message never holds
// the path.
func (a *Adapter) CheckCublasDir() error {
	if !a.HasCublasDir() {
		return nil
	}
	_, err := a.checkFolder(a.cublasDir, "the folder of "+cublasDirKey, cublasDirKey)
	return err
}
