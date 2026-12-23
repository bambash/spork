package machine

import (
	"path"
	"path/filepath"
	"strings"
)

// maxMountLines is the most lines of the mount table that Spork reads. A
// system has a few dozen mounts; a longer table is read up to this line only.
const maxMountLines = 10000

// drvfsOption is the super option of a 9p mount that WSL2 makes for a Windows
// drive.
const drvfsOption = "aname=drvfs"

// WindowsDriveFolders returns the folders that are on a Windows drive, when
// the system is WSL2. On every other system it returns none, and it reads no
// file. The folders are returned as they were given. The flag known is false
// when the system is WSL2 and the mount table cannot be read: then Spork cannot
// tell, and the folders are none.
func WindowsDriveFolders(folders []string) (slow []string, known bool) {
	return windowsDriveFolders(newSystemFiles(), filepath.EvalSymlinks, folders)
}

// windowsDriveFolders does the work of WindowsDriveFolders over a source of
// files and a resolver of links. A folder that does not resolve is left out.
// A damaged line of the table is skipped. A table that cannot be read, or is
// over its limit, makes the answer unknown.
func windowsDriveFolders(files SystemFiles, resolve func(string) (string, error), folders []string) (slow []string, known bool) {
	if len(folders) == 0 {
		return nil, true
	}
	release, err := files.ReadFile(FileKernelRelease)
	if err != nil || !isWSL2(strings.TrimSpace(string(release))) {
		return nil, true
	}
	table, err := files.ReadFile(FileMountInfo)
	if err != nil {
		return nil, false
	}
	mounts := parseMountInfo(table)
	var out []string
	for _, folder := range folders {
		target, err := resolve(folder)
		if err != nil {
			continue
		}
		m, ok := holdingMount(mounts, path.Clean(filepath.ToSlash(target)))
		if ok && isWindowsDriveMount(m) {
			out = append(out, folder)
		}
	}
	return out, true
}

// mount is one line of the mount table: where it is mounted, the file system
// type, and the super options. No other field is kept.
type mount struct {
	point   string
	fsType  string
	options []string
}

// parseMountInfo reads the lines of a mount table in the format of the kernel.
// It reads at most maxMountLines lines, and it skips a line that it cannot
// read, so a cut or strange table gives the mounts that it holds.
func parseMountInfo(data []byte) []mount {
	var out []mount
	for i, line := range strings.Split(string(data), "\n") {
		if i >= maxMountLines {
			break
		}
		if m, ok := parseMountLine(line); ok {
			out = append(out, m)
		}
	}
	return out
}

// mountEscapes are the octal escapes that the kernel writes in the mount point
// of a line. The source and the options are not read, so they need none.
var mountEscapes = strings.NewReplacer(
	`\040`, " ",
	`\011`, "\t",
	`\012`, "\n",
	`\134`, `\`,
)

// parseMountLine reads one line of the table. The fields before " - " hold the
// mount point in the fifth place. The fields after it hold the file system
// type, the source, and the super options. A line with another shape is no
// mount.
func parseMountLine(line string) (mount, bool) {
	left, right, found := strings.Cut(line, " - ")
	if !found {
		return mount{}, false
	}
	before := strings.Fields(left)
	if len(before) < 5 {
		return mount{}, false
	}
	point := mountEscapes.Replace(before[4])
	if !strings.HasPrefix(point, "/") {
		return mount{}, false
	}
	after := strings.Fields(right)
	if len(after) < 2 {
		return mount{}, false
	}
	m := mount{point: path.Clean(point), fsType: after[0]}
	if len(after) >= 3 {
		m.options = strings.FieldsFunc(after[2], func(r rune) bool { return r == ',' || r == ';' })
	}
	return m, true
}

// holdingMount returns the mount that holds a path: the one whose mount point
// is the path or a folder above it, by path elements. Of those, the longest
// mount point wins, and for two with the same point the later line wins, as a
// mount over a mount does.
func holdingMount(mounts []mount, p string) (mount, bool) {
	var best mount
	found := false
	for _, m := range mounts {
		if !holds(m.point, p) {
			continue
		}
		if !found || len(m.point) >= len(best.point) {
			best, found = m, true
		}
	}
	return best, found
}

// holds reports whether a mount point holds a path. "/mnt/c" holds
// "/mnt/c/models" and "/mnt/c", and not "/mnt/cache".
func holds(point, p string) bool {
	if point == p {
		return true
	}
	return strings.HasPrefix(p, strings.TrimSuffix(point, "/")+"/")
}

// isWindowsDriveMount reports whether a mount is a Windows drive that WSL2 has
// mounted over 9p. Other 9p mounts, and every other type, such as virtiofs,
// are not a Windows drive for this rule (D1575-3).
func isWindowsDriveMount(m mount) bool {
	if m.fsType != "9p" {
		return false
	}
	for _, o := range m.options {
		if o == drvfsOption {
			return true
		}
	}
	return false
}
