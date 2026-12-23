package basalt

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
)

const (
	// ExecutableName is the Windows file name of the launcher, in the bin
	// folder of an install root.
	ExecutableName      = "basalt.exe"
	linuxExecutableName = "basalt"
)

// ExecutableNameForPlatform returns the launcher name of a release platform.
func ExecutableNameForPlatform(platform string) string {
	if strings.HasPrefix(platform, "linux-") {
		return linuxExecutableName
	}
	return ExecutableName
}

// executableNameForGOOS returns the native launcher of one system.
func executableNameForGOOS(goos string) string {
	if goos == "windows" {
		return ExecutableName
	}
	return linuxExecutableName
}

// Times of the adapter.
const (
	// askTimeout limits one question to a running engine.
	askTimeout = 5 * time.Second
	// versionTimeout limits the run of "basalt --version".
	versionTimeout = 5 * time.Second
	// helpTimeout limits the run of a help text. The text of the server comes
	// from a Python program, which takes longer to start.
	helpTimeout = 60 * time.Second
	// checkTimeout limits the run of "basalt config check".
	checkTimeout = 60 * time.Second
	// maxOutput limits what is kept of the output of a question.
	maxOutput = 1 << 20
)

// Options are the dependencies of the adapter. A field that is nil or empty
// gets the real thing.
type Options struct {
	// Runner runs a program for a question. Nil means NewRunner().
	Runner Runner
	// Files looks at the disk. Nil means the real disk.
	Files Files
	// HTTP sends the questions to a running engine. Nil means a client that
	// uses no proxy and follows no redirect.
	HTTP engine.Doer
	// Environ returns the environment of the Spork process, as os.Environ
	// does. The questions that a probe asks get a scrubbed copy of it. Nil
	// means os.Environ.
	Environ func() []string
	// Logger gets the messages of the adapter. It never gets a key, a prompt
	// or a reply. Nil means that nothing is logged.
	Logger *slog.Logger
	// CheckTimeout limits a settings check. Zero means a minute.
	CheckTimeout time.Duration
	// GOOS selects the launcher layout. Empty means runtime.GOOS.
	GOOS string
	// CublasDir is the value of engines.cublas_dir: a folder that holds the
	// cuBLAS libraries of Basalt on Linux. Empty means none.
	CublasDir string
	// Access says who can change a folder. Nil means config.CheckFolderAccess.
	Access func(path string) config.FolderAccess
}

// Adapter is the engine adapter of Basalt. It keeps no state, so several
// goroutines can use one adapter.
type Adapter struct {
	runner       Runner
	files        Files
	http         engine.Doer
	environ      func() []string
	log          *slog.Logger
	checkTimeout time.Duration
	goos         string
	cublasDir    string
	access       func(path string) config.FolderAccess
	system       folderSystem
}

// New returns the adapter of Basalt.
func New(opts Options) *Adapter {
	a := &Adapter{
		runner: opts.Runner, files: opts.Files, http: opts.HTTP,
		environ: opts.Environ, log: opts.Logger, checkTimeout: opts.CheckTimeout, goos: opts.GOOS,
		cublasDir: opts.CublasDir, access: opts.Access,
	}
	if a.goos == "" {
		a.goos = runtime.GOOS
	}
	if a.runner == nil {
		a.runner = NewRunner()
	}
	if a.files == nil {
		a.files = osFiles{}
	}
	if a.http == nil {
		a.http = engine.NewClient(askTimeout)
	}
	if a.environ == nil {
		a.environ = os.Environ
	}
	if a.log == nil {
		a.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if a.checkTimeout <= 0 {
		a.checkTimeout = checkTimeout
	}
	if a.access == nil {
		a.access = config.CheckFolderAccess
	}
	a.system = osFolderSystem{}
	return a
}

func (a *Adapter) executableName() string {
	return executableNameForGOOS(a.goos)
}

// ID returns engine.Basalt.
func (a *Adapter) ID() engine.ID { return engine.Basalt }

// Name returns the name that people read.
func (a *Adapter) Name() string { return "Basalt" }

// Formats returns the one format that Basalt serves: the pack.
func (a *Adapter) Formats() []engine.Format { return []engine.Format{engine.FormatBasaltPack} }

// ManagedKeys returns the options that Spork sets itself. They are the
// model, the served name, the listener, the key file and the two switches of
// the tail of every plan. The list holds every spelling that the build
// accepts.
func (a *Adapter) ManagedKeys() []string { return managedList() }

// RefusedKeys returns the options that no recipe may set. The list also holds
// the options that a build does not print, such as the program paths of the
// launcher, so that a build that prints one later does not open it.
func (a *Adapter) RefusedKeys() []string { return refusedNames() }

// refusedEnv returns the variables that a recipe may not set, because the
// engine reads them as options: every BASALT_ variable, and the variable that
// selects the cards.
func refusedEnv() []string { return []string{"BASALT_*", "CUDA_VISIBLE_DEVICES"} }

// engineEnv is the environment that the engine needs beyond the system
// variables. Python reads and writes UTF-8, so a path or a model name with a
// non-ASCII letter reaches the server whole, and the output has no colour
// codes in the log.
func engineEnv() map[string]string {
	return map[string]string{
		"PYTHONUTF8":       "1",
		"PYTHONIOENCODING": "utf-8",
		"NO_COLOR":         "1",
	}
}

// Candidates returns the install roots that Spork may offer to adopt. It
// finds them in the folders of the search path that hold the launcher, where
// the folder is the bin folder of an install root. env returns the value of
// an environment variable, as os.Getenv does. A folder that is not absolute,
// or whose parent is not a root, is left out.
func (a *Adapter) Candidates(env func(string) string) []string {
	path := env("PATH")
	if path == "" {
		path = env("Path")
	}
	var roots []string
	for _, dir := range filepath.SplitList(path) {
		dir = strings.Trim(dir, `"`)
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if !strings.EqualFold(filepath.Base(dir), "bin") {
			continue
		}
		if !a.isFile(filepath.Join(dir, a.executableName())) {
			continue
		}
		root := filepath.Dir(dir)
		if !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

// isFile reports whether path is a file.
func (a *Adapter) isFile(path string) bool {
	info, err := a.files.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// scrubbedEnv returns the environment of a question to the launcher. The
// probe gets no LD_LIBRARY_PATH: "--version" and "--help" open no cuBLAS, and a
// bad setting must not make a healthy copy look broken in the list.
func (a *Adapter) scrubbedEnv() ([]string, error) {
	return engine.BuildEnv(a.environ(), engine.EnvSpec{Refuse: refusedEnv(), Set: engineEnv()})
}
