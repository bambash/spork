package integrations

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxSettingsFile is the largest settings file that Spork reads. A larger
// file is left to the user.
const maxSettingsFile = 1 << 20

// errLink marks a path with a link in it.
var errLink = errors.New("a link")

// resolve returns the full path of rel under home and whether the file
// exists. Each part of rel must be a plain name. It refuses a part that is
// a symbolic link or another kind of reparse point, a folder on the way
// that is not a folder, and a file that is not a regular file. It follows
// no link. The home folder itself may be a link: the system names it.
func resolve(home string, rel []string) (string, bool, error) {
	if !filepath.IsAbs(home) {
		return "", false, fmt.Errorf("the home folder %q is not a full path", home)
	}
	if len(rel) == 0 {
		return "", false, errors.New("the path of the settings file is empty")
	}
	for _, part := range rel {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", false, fmt.Errorf("the path part %q is not a plain name", part)
		}
	}
	full := filepath.Join(append([]string{filepath.Clean(home)}, rel...)...)
	cur := filepath.Clean(home)
	for i, part := range rel {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return full, false, nil
		}
		if err != nil {
			return "", false, fmt.Errorf("look at %s: %w", cur, err)
		}
		if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return "", false, fmt.Errorf("%s is %w", cur, errLink)
		}
		if i < len(rel)-1 && !info.IsDir() {
			return "", false, fmt.Errorf("%s is not a folder", cur)
		}
		if i == len(rel)-1 && !info.Mode().IsRegular() {
			return "", false, fmt.Errorf("%s is not a regular file", cur)
		}
	}
	return full, true, nil
}

// refusal says in words why resolve refused a path.
func refusal(err error) string {
	if errors.Is(err, errLink) {
		return "the settings file or one of its folders is a link, and Spork does not follow links."
	}
	return "the path of the settings file is not a plain file in plain folders."
}

// ensureDirs makes the folders of rel under home that are missing, and
// returns the ones it made, outermost first.
func ensureDirs(home string, rel []string) ([]string, error) {
	var made []string
	cur := filepath.Clean(home)
	for _, part := range rel[:len(rel)-1] {
		cur = filepath.Join(cur, part)
		err := os.Mkdir(cur, 0o700)
		if err == nil {
			made = append(made, cur)
			continue
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		removeDirs(made)
		return nil, fmt.Errorf("make the folder %s: %w", cur, err)
	}
	return made, nil
}

// removeDirs removes the folders, innermost first. A folder that is not
// empty stays.
func removeDirs(dirs []string) {
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
}

// readLimited reads a settings file of at most maxSettingsFile bytes.
func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSettingsFile+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(b) > maxSettingsFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxSettingsFile)
	}
	return b, nil
}
