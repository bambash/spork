package machine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/winsys"
)

// Folders names the folders of Spork whose disks the profile shows. The
// paths go into the profile as they stand here.
type Folders struct {
	// Home is the home directory of Spork.
	Home string
	// Models is the models folder that Spork manages and downloads into.
	// It is empty until the user chooses a folder.
	Models string
	// ExtraModels holds the other folders that Spork reads models from.
	ExtraModels []string
}

// FoldersFrom returns the folders of a home directory and of the models
// settings, as the settings hold them.
func FoldersFrom(layout config.Layout, models config.Models) Folders {
	return Folders{
		Home:        layout.Home,
		Models:      models.Dir,
		ExtraModels: slices.Clone(models.ExtraDirs),
	}
}

// list returns the folders with their roles: the home directory, the models
// folder, and the extra folders in their order. It leaves out a folder
// without a path.
func (f Folders) list() []DiskFolder {
	folders := make([]DiskFolder, 0, 2+len(f.ExtraModels))
	add := func(role FolderRole, path string) {
		if path != "" {
			folders = append(folders, DiskFolder{Role: role, Path: path})
		}
	}
	add(FolderHome, f.Home)
	add(FolderModels, f.Models)
	for _, path := range f.ExtraModels {
		add(FolderExtraModels, path)
	}
	return folders
}

// DiskTimeout is the time that one Read waits for the disks of the folders.
// A disk answers in less than a millisecond. A share on a server that is
// gone can take Windows half a minute, and Read does not wait that long.
const DiskTimeout = 2 * time.Second

// diskAnswer is the result of the read of the disk of one folder.
type diskAnswer struct {
	// folder is the place of the folder in the list.
	folder int
	space  winsys.DiskSpace
	err    error
}

// disks reads the disk of each folder, and returns the disks and the
// folders whose disk it could not read. Every folder is in one of the two.
//
// The reads run at the same time, and they share one time limit. Windows
// gives no way to end such a read, so a read that is late goes on after
// Read has returned, and its result is dropped.
func (r *Reader) disks(ctx context.Context, folders []DiskFolder) ([]Disk, []FolderWithoutDisk) {
	// The channel has room for every answer, so a late read never waits
	// for a reader.
	answers := make(chan diskAnswer, len(folders))
	for i, folder := range folders {
		go func() {
			space, err := r.deps.Facts.DiskFreeSpace(folder.Path)
			answers <- diskAnswer{folder: i, space: space, err: err}
		}()
	}
	answered := make([]*diskAnswer, len(folders))
	limit := time.NewTimer(r.diskTimeout)
	defer limit.Stop()
wait:
	for range folders {
		select {
		case answer := <-answers:
			answered[answer.folder] = &answer
		case <-limit.C:
			break wait
		case <-ctx.Done():
			break wait
		}
	}

	disks := []Disk{}
	without := []FolderWithoutDisk{}
	for i, folder := range folders {
		disk, absent := r.diskOf(folder, answered[i])
		if absent != nil {
			without = append(without, FolderWithoutDisk{Role: folder.Role, Path: folder.Path, Absent: *absent})
			continue
		}
		// Two folders are on one disk when their paths name the same
		// drive or share, and Windows gives the same size for both. The
		// size tells a volume that is mounted in a folder of a drive from
		// the drive itself.
		// Every Linux path names the same volume, "/". Two Linux file systems
		// can have one size, so their free space tells them apart.
		known := slices.IndexFunc(disks, func(other Disk) bool {
			return strings.EqualFold(other.Name, disk.Name) && other.TotalBytes == disk.TotalBytes &&
				(disk.Name != linuxRoot || other.FreeBytes == disk.FreeBytes)
		})
		if known < 0 {
			disks = append(disks, disk)
			continue
		}
		disks[known].Folders = append(disks[known].Folders, folder)
	}
	return disks, without
}

// diskOf turns the answer for one folder into a disk that holds only that
// folder, or into the reason why the disk is missing. A nil answer means
// that the read did not end in time.
func (r *Reader) diskOf(folder DiskFolder, answer *diskAnswer) (Disk, *Absent) {
	const what = "the size of the disk of this folder"
	if answer == nil {
		return Disk{}, &Absent{
			Code:    AbsentTimedOut,
			Message: fmt.Sprintf("The disk of this folder did not answer within %s.", seconds(r.diskTimeout)),
		}
	}
	if errors.Is(answer.err, fs.ErrNotExist) {
		return Disk{}, &Absent{Code: AbsentNotFound, Message: "This folder does not exist."}
	}
	if answer.err != nil {
		return Disk{}, r.absentFor(what, answer.err)
	}
	free, freeFits := toBytes(answer.space.FreeBytes)
	total, totalFits := toBytes(answer.space.TotalBytes)
	if !freeFits || !totalFits || total == 0 || free > total {
		return Disk{}, wrongValue(what, fmt.Sprintf("%s gave %d free bytes of %d bytes", r.systemName(), answer.space.FreeBytes, answer.space.TotalBytes))
	}
	name := volumeName(r.deps.GOOS, folder.Path)
	if name == "" {
		if r.deps.GOOS == "linux" {
			return Disk{}, wrongValue(what, "the path of the folder is not a full path")
		}
		return Disk{}, wrongValue(what, "the path of the folder names no drive and no share")
	}
	return Disk{Name: name, FreeBytes: free, TotalBytes: total, Folders: []DiskFolder{folder}}, nil
}

// linuxRoot is the name of the volume of a Linux path. Linux has one tree of
// folders, so every path that starts with one slash is on the root volume.
const linuxRoot = "/"

// volumeName returns the part of a path that names its volume: the drive with
// a capital letter, such as "K:", or the share, such as `\\server\share`. On
// Linux a path that starts with one slash is on the root volume, "/". The
// result is empty for a path that names no volume, such as a relative path.
//
// goos is the name of the system. The rules of Windows apply to every other
// system, so a test of the profile gives the same result everywhere. The
// rules ask no system call, so they do not know of a volume that is mounted
// in a folder: such a folder gets the name of its drive. A path with one
// leading slash is not a full path on Windows, so it has no volume there.
func volumeName(goos, path string) string {
	if goos == "linux" {
		if strings.HasPrefix(path, "/") {
			return linuxRoot
		}
		return ""
	}
	path = strings.ReplaceAll(path, "/", `\`)
	// `\\?\` starts the long form of a path, and `\\.\` a device path. The
	// volume follows the prefix.
	if len(path) >= 4 && path[:2] == `\\` && (path[2] == '?' || path[2] == '.') && path[3] == '\\' {
		rest := path[4:]
		if len(rest) >= 4 && strings.EqualFold(rest[:4], `UNC\`) {
			return shareName(rest[4:])
		}
		if drive := driveName(rest); drive != "" {
			return drive
		}
		first, _, _ := strings.Cut(rest, `\`)
		if first == "" {
			return ""
		}
		return path[:4] + first
	}
	if strings.HasPrefix(path, `\\`) {
		return shareName(path[2:])
	}
	return driveName(path)
}

// driveName returns the drive of a path that starts with one, such as "K:",
// and an empty text for every other path.
func driveName(path string) string {
	if len(path) < 2 || path[1] != ':' {
		return ""
	}
	letter := path[0] &^ 0x20 // the capital letter of an ASCII letter
	if letter < 'A' || letter > 'Z' {
		return ""
	}
	return string([]byte{letter, ':'})
}

// shareName returns the share of a UNC path without its two leading
// backslashes, as `\\server\share`. The result is empty when the path does
// not name both.
func shareName(path string) string {
	server, rest, _ := strings.Cut(path, `\`)
	share, _, _ := strings.Cut(rest, `\`)
	if server == "" || share == "" {
		return ""
	}
	return `\\` + server + `\` + share
}
