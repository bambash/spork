package doctor

import (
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
