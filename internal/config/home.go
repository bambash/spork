package config

import (
	"fmt"
	"strings"
)

// EnvHome is the environment variable that sets the home directory.
const EnvHome = "SPORK_HOME"

// ResolveHome returns the home directory: the one folder that holds Spork's
// own files. EnvHome wins and must be a full path. Without it the home is
// %LOCALAPPDATA%\Spork on Windows, and $XDG_DATA_HOME/spork or
// $HOME/.local/share/spork on every other system. When the environment names
// no usable folder, the error is a Problem with the code CodeHomeNotResolved.
//
// getenv and goos stand in for the environment and the system, so a test
// can run the rules of every system on any system. Paths are tested and
// joined by the rules of goos, not of the host. ResolveHome does not touch
// the disk.
func ResolveHome(getenv func(string) string, goos string) (string, error) {
	if home := getenv(EnvHome); home != "" {
		if !isAbs(goos, home) {
			return "", homeProblem("%s is %s, which is not a full path. Give the folder with its drive or its root.", EnvHome, quote(home))
		}
		return home, nil
	}

	if goos == "windows" {
		base := getenv("LOCALAPPDATA")
		if base == "" {
			return "", homeProblem("LOCALAPPDATA is not set, so Spork cannot find its home folder. Set %s to the folder to use.", EnvHome)
		}
		if !isAbs(goos, base) {
			return "", homeProblem("LOCALAPPDATA is %s, which is not a full path, so Spork cannot find its home folder. Set %s to the folder to use.", quote(base), EnvHome)
		}
		return joinPath(goos, base, "Spork"), nil
	}

	// The XDG rule: a relative path in XDG_DATA_HOME is not valid and is
	// passed over as if the variable were not set.
	if base := getenv("XDG_DATA_HOME"); base != "" && isAbs(goos, base) {
		return joinPath(goos, base, "spork"), nil
	}
	base := getenv("HOME")
	if base == "" {
		return "", homeProblem("HOME is not set, so Spork cannot find its home folder. Set %s to the folder to use.", EnvHome)
	}
	if !isAbs(goos, base) {
		return "", homeProblem("HOME is %s, which is not a full path, so Spork cannot find its home folder. Set %s to the folder to use.", quote(base), EnvHome)
	}
	return joinPath(goos, base, ".local", "share", "spork"), nil
}

func homeProblem(format string, args ...any) Problem {
	return Problem{Code: CodeHomeNotResolved, Message: fmt.Sprintf(format, args...)}
}

// isSeparator reports whether c separates path elements on goos.
func isSeparator(goos string, c byte) bool {
	return c == '/' || (goos == "windows" && c == '\\')
}

// isAbs reports whether path is absolute by the rules of goos. For the paths
// that people write it agrees with filepath.IsAbs on that system: on Windows
// a path is absolute when it starts with a drive and a separator, or with
// two separators (a network share or a device path).
func isAbs(goos, path string) bool {
	if goos != "windows" {
		return strings.HasPrefix(path, "/")
	}
	if len(path) >= 2 && isSeparator(goos, path[0]) && isSeparator(goos, path[1]) {
		return true
	}
	return len(path) >= 3 && path[1] == ':' && isSeparator(goos, path[2])
}

// joinPath adds elements to an absolute path with the separator of goos. It
// does not clean the result as filepath.Join does. The base comes from the
// environment and is used as it is, apart from separators at its end.
func joinPath(goos, base string, elems ...string) string {
	sep := "/"
	if goos == "windows" {
		sep = `\`
		base = strings.ReplaceAll(base, "/", sep)
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(base, sep))
	for _, e := range elems {
		b.WriteString(sep)
		b.WriteString(e)
	}
	return b.String()
}
