package doctor

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/bambash/spork/internal/hub"
	"github.com/bambash/spork/internal/winsys"
)

// wslConfigMaxBytes is the largest WSL settings file that Spork reads. The
// file holds a few settings; a larger one is not a settings file.
const wslConfigMaxBytes = 64 << 10

// EnvFacts reads the facts of the environment checks. SystemEnv gives the
// real reads; tests pass a fake. Every method only reads: none starts a
// program, opens a socket or sends a request.
type EnvFacts interface {
	// WSLConfig returns the content of the WSL settings file .wslconfig in
	// the user's folder. A file that does not exist gives an error that is
	// fs.ErrNotExist.
	WSLConfig() ([]byte, error)
	// Processes returns the process table, as winsys.Processes.
	Processes() ([]winsys.ProcessEntry, error)
	// Listeners returns the listening TCP sockets with the process that
	// owns each, as winsys.TCPListeners.
	Listeners() ([]winsys.TCPListener, error)
	// Getenv returns an environment variable, as os.Getenv.
	Getenv(name string) string
	// UserHomeDir returns the user's folder, as os.UserHomeDir.
	UserHomeDir() (string, error)
	// HubToken reports whether a Hugging Face token is present in one of
	// the places of the Hub tools. It never returns the token.
	HubToken() bool
	// LoaderCache returns /etc/ld.so.cache, the list of libraries that
	// ldconfig makes for the loader of Linux. A system without the file
	// gives an error.
	LoaderCache() ([]byte, error)
	// FileExists reports whether path is a regular file. It follows links.
	FileExists(path string) bool
	// LibraryVersions returns the version names that a shared library
	// defines, such as "GLIBC_2.38". It reads the file and runs nothing.
	LibraryVersions(path string) ([]string, error)
	// LinkTarget returns the base name of the file that path leads to after
	// its links are followed, such as "libcublas.so.13.11.0.59" for a link
	// named "libcublas.so.13". It only reads the links.
	LinkTarget(path string) (string, error)
}

// SystemEnv returns the EnvFacts of this machine. On a system other than
// Windows, Processes and Listeners return winsys.ErrUnsupported.
func SystemEnv() EnvFacts { return systemEnv{} }

// systemEnv is the EnvFacts of the running system.
type systemEnv struct{}

// WSLConfig reads .wslconfig in the user's folder. The folder comes from the
// system, never from a setting.
func (systemEnv) WSLConfig() ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the user's folder: %w", err)
	}
	return readLimitedFile(filepath.Join(home, ".wslconfig"), wslConfigMaxBytes)
}

// Processes returns the process table.
func (systemEnv) Processes() ([]winsys.ProcessEntry, error) { return winsys.Processes() }

// Listeners returns the listening TCP sockets.
func (systemEnv) Listeners() ([]winsys.TCPListener, error) { return winsys.TCPListeners() }

// Getenv returns an environment variable.
func (systemEnv) Getenv(name string) string { return os.Getenv(name) }

// UserHomeDir returns the user's folder.
func (systemEnv) UserHomeDir() (string, error) { return os.UserHomeDir() }

// HubToken reports whether a Hugging Face token is present. The token stays
// in this function.
func (systemEnv) HubToken() bool { return hub.SystemToken() != "" }

// ldCacheMaxBytes is the largest loader cache that Spork reads. The file is
// read whole, so the limit keeps a damaged path from using much memory.
const ldCacheMaxBytes = 16 << 20

// LoaderCache reads /etc/ld.so.cache. It reads the file; no program runs.
func (systemEnv) LoaderCache() ([]byte, error) {
	return readLimitedFile("/etc/ld.so.cache", ldCacheMaxBytes)
}

// FileExists reports whether path is a regular file, following links.
func (systemEnv) FileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// LibraryVersions returns the version names that a shared library defines.
// It reads the ELF file with the standard library only.
func (systemEnv) LibraryVersions(path string) ([]string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open the library: %w", err)
	}
	defer f.Close()
	defs, err := f.DynamicVersions()
	if err != nil {
		return nil, fmt.Errorf("read the versions that the library defines: %w", err)
	}
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	return names, nil
}

// LinkTarget returns the base name of the file that path leads to after its
// links are followed. It reads the links; no program runs.
func (systemEnv) LinkTarget(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("follow the links of the library: %w", err)
	}
	return filepath.Base(resolved), nil
}

// readLimitedFile returns the content of a regular file of at most limit
// bytes. It refuses anything else, so a pipe in the place of the file
// cannot hold the check up.
func readLimitedFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > limit {
		return nil, errors.New("larger than a settings file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}
