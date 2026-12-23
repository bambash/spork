package basalt

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// CublasFolder is the folder in an install root that holds the cuBLAS
// libraries that Spork put there on Linux. It holds nothing else, because the
// loader of the engine searches it first.
const CublasFolder = "spork-cublas"

// CodeCublasDir is the code of an engines.cublas_dir that Spork does not use.
const CodeCublasDir engine.Code = "cublas_dir_refused"

// cublasDirKey is the setting that names the folder of the libraries.
const cublasDirKey = "engines.cublas_dir"

// loaderPath is the variable that the loader of Linux reads its folders from.
const loaderPath = "LD_LIBRARY_PATH"

// LoaderLibraries returns the cuBLAS files that Basalt opens on Linux.
func LoaderLibraries() []string { return []string{"libcublas.so.13", "libcublasLt.so.13"} }

// ownEnv returns the variables that the adapter sets for an engine of the
// copy at root: the scrubbed set, and on Linux LD_LIBRARY_PATH with exactly
// one folder that Spork checked. The variable is set in the environment of
// the engine's processes only, never in the environment of Spork.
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

// cublasFolder returns the folder that the loader of an engine of the copy at
// root searches first, or "" when the loader searches the system. A folder
// that Spork cannot use is an error, so no engine starts without it.
func (a *Adapter) cublasFolder(root string) (string, error) {
	if a.goos != "linux" {
		return "", nil
	}
	if a.cublasDir != "" {
		if err := a.CheckCublasDir(); err != nil {
			return "", err
		}
		return filepath.Clean(a.cublasDir), nil
	}
	own := filepath.Join(root, CublasFolder)
	for _, name := range LoaderLibraries() {
		if !a.isFile(filepath.Join(own, name)) {
			return "", nil
		}
	}
	if !plainLoaderFolder(own) {
		return "", engine.NewError(CodeCublasDir, "installation",
			"the folder of Spork holds a colon, a semicolon or a dollar sign in its path, and the loader of Linux cannot take such a folder. Set SPORK_HOME to another folder.")
	}
	return own, nil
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

// CheckCublasDir returns nil when the setting engines.cublas_dir is not set
// or Spork can use its folder. Otherwise it returns why not. The folder must
// be a full path, and hold both libraries as files that sit in the folder. No
// other account may be able to change the folder or the libraries. A message
// never holds the path.
func (a *Adapter) CheckCublasDir() error {
	if !a.HasCublasDir() {
		return nil
	}
	dir := a.cublasDir
	if !filepath.IsAbs(dir) || !plainLoaderFolder(dir) || slices.Contains(strings.Split(filepath.ToSlash(dir), "/"), "..") {
		return engine.NewError(CodeCublasDir, cublasDirKey,
			"%s is not a folder that the loader of Linux can take. Give a full path without \"..\", a colon, a semicolon or a dollar sign.", cublasDirKey)
	}
	folder := filepath.Clean(dir)
	realFolder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		realFolder = folder
	}
	for _, name := range LoaderLibraries() {
		real, err := filepath.EvalSymlinks(filepath.Join(folder, name))
		if err != nil || !a.isFile(real) {
			return engine.NewError(CodeCublasDir, cublasDirKey,
				"the folder of %s has no file %s. Put %s into the folder, and set the setting to that folder.",
				cublasDirKey, name, strings.Join(LoaderLibraries(), " and "))
		}
		if filepath.Dir(real) != realFolder {
			return engine.NewError(CodeCublasDir, cublasDirKey,
				"the file %s in the folder of %s is a link that leads out of the folder. Put a copy of the file into the folder.", name, cublasDirKey)
		}
		info, err := a.files.Stat(real)
		if err != nil || info.Mode().Perm()&0o022 != 0 {
			return engine.NewError(CodeCublasDir, cublasDirKey,
				"another account can change the file %s in the folder of %s, so Spork does not load libraries from it: run \"chmod go-w\" on the file.", name, cublasDirKey)
		}
	}
	access := a.access(folder)
	if access.Err != nil {
		return engine.NewError(CodeCublasDir, cublasDirKey,
			"Spork cannot read who can change the folder of %s, so it does not load libraries from it.", cublasDirKey)
	}
	if access.Open.Change {
		return engine.NewError(CodeCublasDir, cublasDirKey,
			"another account can change the folder of %s, so Spork does not load libraries from it: run \"chmod go-w\" on the folder, or make it a folder of your account.", cublasDirKey)
	}
	return nil
}
