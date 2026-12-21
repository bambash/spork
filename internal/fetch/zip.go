package fetch

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// The limits of a Limits value whose fields are zero.
	defaultMaxTotalBytes = 32 << 30
	defaultMaxFileBytes  = 16 << 30
	defaultMaxEntries    = 100_000
	defaultMaxRatio      = 100

	// ratioFloor is the unpacked size up to which the ratio guard does not
	// apply. A small archive of text files has a high ratio and no weight.
	ratioFloor = 16 << 20

	// maxNameBytes is the longest entry name that is accepted. It bounds
	// the number of folders that one entry can create.
	maxNameBytes = 4096

	// directoryOverhead is more than archive/zip reads to find the
	// directory of an archive. entryHeaderBytes is the space of one entry
	// in the directory that the entry limit allows for: its fixed part
	// and a long name. Together they bound the bytes of the directory that
	// are read, and so the memory that an archive can claim before the
	// first check runs.
	directoryOverhead = 128 << 10
	entryHeaderBytes  = 46 + 512

	// workDirPattern makes the name of the folder that an archive is
	// unpacked into, from the name of its final folder. It is the form of
	// the temporary names of internal/store: <name>.spork-<number>.tmp.
	workDirPattern = ".spork-*.tmp"

	// unpackLockSuffix names the file beside the destination folder whose
	// lock marks a running unpack across processes. The call removes it
	// when it ends.
	unpackLockSuffix = ".unpack.lock"
)

// Limits bounds what archive extraction writes. A field that is zero or less
// means the default of the package, not "no limit".
type Limits struct {
	// MaxTotalBytes is the largest sum of the sizes of all files. The
	// default is 32 GiB.
	MaxTotalBytes int64
	// MaxFileBytes is the largest size of one file. The default is 16 GiB.
	MaxFileBytes int64
	// MaxEntries is the largest number of entries in the archive, and the
	// largest number of files and folders that the archive creates. A
	// folder that only the path of an entry names counts too. The default
	// is 100,000.
	//
	// The limit also bounds the directory of the archive, which is read
	// into memory before an entry can be counted: 128 KiB, and 558 bytes
	// for each entry of the limit. An archive with a larger directory is
	// refused with ReasonDirectoryTooLarge.
	MaxEntries int
	// MaxRatio is the largest ratio between the sum of the sizes of all
	// files and the size of the archive file. The default is 100. An
	// archive that unpacks to 16 MiB or less passes whatever its ratio is.
	MaxRatio int64
}

func (l Limits) withDefaults() Limits {
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = defaultMaxTotalBytes
	}
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = defaultMaxFileBytes
	}
	if l.MaxEntries <= 0 {
		l.MaxEntries = defaultMaxEntries
	}
	if l.MaxRatio <= 0 {
		l.MaxRatio = defaultMaxRatio
	}
	return l
}

// Reason names the rule that an archive broke. The values are stable, so a
// program can show its own text for each.
type Reason string

// The reasons of an ArchiveError.
const (
	// ReasonAbsolutePath: the name of an entry starts with a slash.
	ReasonAbsolutePath Reason = "absolute_path"
	// ReasonParentPath: a part of the name of an entry is "..".
	ReasonParentPath Reason = "parent_path"
	// ReasonBackslash: the name of an entry holds a backslash, which
	// Windows reads as a separator.
	ReasonBackslash Reason = "backslash"
	// ReasonColon: the name of an entry holds a colon, as a drive letter
	// and a named stream do.
	ReasonColon Reason = "colon"
	// ReasonDeviceName: a part of the name of an entry is a device of
	// Windows, such as CON, NUL or COM1.
	ReasonDeviceName Reason = "device_name"
	// ReasonTrailingDotOrSpace: a part of the name of an entry ends with a
	// dot or a space, which Windows drops.
	ReasonTrailingDotOrSpace Reason = "trailing_dot_or_space"
	// ReasonInvalidName: the name of an entry is empty, too long or not
	// UTF-8, has an empty part or a part ".", or holds a character that a
	// Windows file name cannot have.
	ReasonInvalidName Reason = "invalid_name"
	// ReasonNotFileOrFolder: an entry is a link, a device or another kind
	// that is not a file or a folder.
	ReasonNotFileOrFolder Reason = "not_file_or_folder"
	// ReasonCollision: two entries have the same path when letter case is
	// ignored, or one path is a file for one entry and a folder for
	// another.
	ReasonCollision Reason = "collision"
	// ReasonTooManyEntries: the archive holds more entries than the limit,
	// or creates more files and folders than the limit.
	ReasonTooManyEntries Reason = "too_many_entries"
	// ReasonDirectoryTooLarge: the directory of the archive is larger than
	// the entry limit allows for. The archive holds far more entries than
	// the limit, or entries with long names or much extra data.
	ReasonDirectoryTooLarge Reason = "directory_too_large"
	// ReasonFileTooLarge: one file is larger than the limit.
	ReasonFileTooLarge Reason = "file_too_large"
	// ReasonTotalTooLarge: the files are larger together than the limit.
	ReasonTotalTooLarge Reason = "total_too_large"
	// ReasonRatio: the files are larger together than the archive file
	// times the ratio limit.
	ReasonRatio Reason = "compression_ratio"
	// ReasonContentMismatch: an entry holds more or fewer bytes than the
	// archive states, or bytes with another checksum.
	ReasonContentMismatch Reason = "content_mismatch"
)

// reasonText says each reason in words. The text for a reason about one
// entry follows the name of the entry.
var reasonText = map[Reason]string{
	ReasonAbsolutePath:       "has an absolute path",
	ReasonParentPath:         `has a path that holds ".."`,
	ReasonBackslash:          "has a name that holds a backslash",
	ReasonColon:              "has a name that holds a colon",
	ReasonDeviceName:         "has the name of a Windows device",
	ReasonTrailingDotOrSpace: "has a name part that ends with a dot or a space",
	ReasonInvalidName:        "has a name that is not valid",
	ReasonNotFileOrFolder:    "is not a file or a folder",
	ReasonCollision:          "has the path of another entry",
	ReasonFileTooLarge:       "is larger than the limit for one file",
	ReasonContentMismatch:    "does not hold what the archive states",
	ReasonTooManyEntries:     "it holds more entries than the limit",
	ReasonDirectoryTooLarge:  "its directory is larger than the entry limit allows for",
	ReasonTotalTooLarge:      "its files are larger together than the limit",
	ReasonRatio:              "it unpacks to too many times its own size",
}

// ArchiveError says that ExtractZip refused an archive, and why. Nothing of
// the archive is at the destination.
type ArchiveError struct {
	// Entry is the name of the entry that broke the rule, as the archive
	// gives it. It is empty when the rule is about the whole archive: the
	// reasons ReasonTooManyEntries, ReasonDirectoryTooLarge,
	// ReasonTotalTooLarge and ReasonRatio.
	Entry string
	// Reason names the rule.
	Reason Reason
}

func (e *ArchiveError) Error() string {
	text, known := reasonText[e.Reason]
	if !known {
		text = string(e.Reason)
	}
	switch e.Reason {
	case ReasonTooManyEntries, ReasonDirectoryTooLarge, ReasonTotalTooLarge, ReasonRatio:
		return "the archive is refused: " + text
	}
	// %q keeps a control character in the name out of a log line.
	return fmt.Sprintf("the archive is refused: the entry %q %s", e.Entry, text)
}

// ExtractZip unpacks a zip archive into the new folder destDir.
//
// destDir must not exist, and its parent must. The files are written to a
// new folder beside destDir, and that folder gets the name destDir only
// after every entry is written. A failure leaves nothing at destDir and
// removes the unfinished folder. Only a process that dies in the middle
// leaves a folder behind, named <destDir>.spork-<number>.tmp.
//
// One unpack into destDir runs at a time, in this process and across
// processes. A second call returns ErrUnpackRunning at once. The lock is the
// file <destDir>.unpack.lock beside destDir, which the call removes when it
// ends. A lock file that a crashed process left does not block a later call.
//
// The archive is refused, with an *ArchiveError, when an entry
//
//   - has an absolute path, or a path with a ".." part;
//   - has a name with a backslash or a colon, so a drive letter too;
//   - has a part that names a Windows device (CON, NUL, COM1 and the
//     rest), with or without an extension;
//   - has a part that ends with a dot or a space;
//   - is a link, or any kind other than a file or a folder;
//   - has the path of another entry when letter case is ignored;
//   - holds more or fewer bytes than the archive states.
//
// These rules are conservative on every system. They reject names that
// Windows or another system could interpret as a path or a device.
//
// The limits are checked against the sizes that the archive states, before
// anything is written. Then every byte that is written is counted, and an
// entry that holds more than it stated ends the work. So the bytes on the
// disk never pass a limit, whatever the archive claims.
//
// Before it writes, ExtractZip compares the size that the archive states
// for all its files with the free space of the folder that holds destDir.
// When less would remain than the SpaceMargin of the Client, the error is a
// *NoSpaceError.
//
// A file keeps its executable bit on a system that has one. Every other
// mode bit, the times and the owner of an entry are ignored.
func (c *Client) ExtractZip(ctx context.Context, zipPath, destDir string, limits Limits) (err error) {
	limits = limits.withDefaults()

	archive, err := os.Open(zipPath)
	if err != nil {
		return fmt.Errorf("open the archive: %w", err)
	}
	defer archive.Close()
	info, err := archive.Stat()
	if err != nil {
		return fmt.Errorf("open the archive: %w", err)
	}
	reader, err := openArchive(archive, info.Size(), limits)
	if err != nil {
		var refused *ArchiveError
		if errors.As(err, &refused) {
			return err
		}
		return fmt.Errorf("read the archive %s: %w", zipPath, err)
	}
	plans, total, err := planEntries(reader.File, info.Size(), limits)
	if err != nil {
		return err
	}
	return c.writeArchive(ctx, destDir, plans, total)
}

// writeArchive writes the planned entries into the new folder destDir. They
// go into a work folder beside destDir, which gets the name destDir only
// after the last entry. total is the sum of the sizes of the planned files.
// A failure leaves nothing at destDir and removes the work folder.
func (c *Client) writeArchive(ctx context.Context, destDir string, plans []entryPlan, total uint64) error {
	return c.writeArchiveStream(destDir, total, func(root *os.Root) error {
		return writeEntries(ctx, root, plans)
	})
}

// writeArchiveStream writes entries into a new folder and gives that folder
// its final name only after every entry succeeds. The callback writes through
// root, which keeps every path inside the new folder.
func (c *Client) writeArchiveStream(destDir string, total uint64, write func(*os.Root) error) (err error) {
	destDir = filepath.Clean(destDir)
	unlock, err := c.lockAcross(destDir+unpackLockSuffix, ErrUnpackRunning)
	if err != nil {
		return fmt.Errorf("unpack the archive into %s: %w", destDir, err)
	}
	defer unlock()
	if _, statErr := os.Lstat(destDir); statErr == nil {
		return fmt.Errorf("unpack the archive into %s: %w", destDir, fs.ErrExist)
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Errorf("unpack the archive: %w", statErr)
	}
	if _, err := c.checkSpace(filepath.Dir(destDir), total); err != nil {
		return fmt.Errorf("unpack the archive into %s: %w", destDir, err)
	}
	work, err := os.MkdirTemp(filepath.Dir(destDir), filepath.Base(destDir)+workDirPattern)
	if err != nil {
		return fmt.Errorf("make a folder for the archive: %w", err)
	}
	defer func() {
		if err == nil {
			return
		}
		if removeErr := removeTree(work); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove the unfinished folder: %w", removeErr))
		}
	}()

	root, err := os.OpenRoot(work)
	if err != nil {
		return fmt.Errorf("open the folder for the archive: %w", err)
	}
	writeErr := write(root)
	closeErr := root.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return fmt.Errorf("close the folder for the archive: %w", closeErr)
	}
	if runtime.GOOS != "windows" {
		// os.MkdirTemp makes a folder that only its owner can enter.
		if err = os.Chmod(work, 0o755); err != nil {
			return fmt.Errorf("set the mode of the unpacked folder: %w", err)
		}
	}
	if err = renameOver(work, destDir); err != nil {
		return fmt.Errorf("give the unpacked folder its final name: %w", err)
	}
	return nil
}

// ZipFile names one file of an archive that ExtractZipFiles writes.
type ZipFile struct {
	// Entry is the exact name of the entry in the archive, with slashes,
	// such as "pkg/bin/tool.dll". It matches in letter case too, and it
	// never becomes a path on the disk.
	Entry string
	// Name is the plain file name that the file gets in the destination
	// folder.
	Name string
	// Size, when more than zero, is the size that the entry must state.
	// ExtractZipFiles compares the two before it writes anything, so a file
	// of another size is never written. Zero skips the comparison.
	Size int64
}

// MissingEntryError says that an archive has no file entry with a name that
// ExtractZipFiles was asked for. Nothing of the archive is at the
// destination.
type MissingEntryError struct {
	Entry string
}

func (e *MissingEntryError) Error() string {
	// %q keeps a control character in the name out of a log line.
	return fmt.Sprintf("the archive has no file %q", e.Entry)
}

// EntrySizeError says that an archive states another size for an entry than
// the size that ExtractZipFiles was given for it. Nothing of the archive is
// at the destination.
type EntrySizeError struct {
	// Entry is the name of the entry, as the archive gives it.
	Entry string
	// Want is the size that the caller gave, and Got the size that the
	// archive states, in bytes.
	Want, Got int64
}

func (e *EntrySizeError) Error() string {
	// %q keeps a control character in the name out of a log line.
	return fmt.Sprintf("the archive states %d bytes for the file %q, want %d", e.Got, e.Entry, e.Want)
}

// ExtractZipFiles writes the named files of a zip archive side by side into
// the new folder destDir, each under its plain Name. No path of the archive
// becomes a path on the disk.
//
// Every entry of the archive is checked as ExtractZip checks it, and the
// limits apply to the whole archive, so an archive that ExtractZip refuses
// is refused here too. Only the named files are written, and the free space
// is measured for them alone. An archive without one of the entries gives a
// *MissingEntryError. A file with a Size that differs from the size that the
// archive states gives an *EntrySizeError, before anything is written. As
// with ExtractZip, a failure leaves nothing at destDir. It takes the lock of
// ExtractZip for destDir.
func (c *Client) ExtractZipFiles(ctx context.Context, zipPath, destDir string, files []ZipFile, limits Limits) error {
	if len(files) == 0 {
		return errors.New("unpack files of an archive: no file is named")
	}
	names := make(map[string]bool, len(files))
	for _, f := range files {
		if f.Name == "" || strings.ContainsAny(f.Name, `/\:`) || checkPart(f.Name) != "" {
			return fmt.Errorf("unpack files of an archive: %q is not a plain file name", f.Name)
		}
		if f.Size < 0 {
			return fmt.Errorf("unpack files of an archive: the size of %q is below zero", f.Name)
		}
		key := foldCase(f.Name)
		if names[key] {
			return fmt.Errorf("unpack files of an archive: two files get the name %q", f.Name)
		}
		names[key] = true
	}
	limits = limits.withDefaults()

	archive, err := os.Open(zipPath)
	if err != nil {
		return fmt.Errorf("open the archive: %w", err)
	}
	defer archive.Close()
	info, err := archive.Stat()
	if err != nil {
		return fmt.Errorf("open the archive: %w", err)
	}
	reader, err := openArchive(archive, info.Size(), limits)
	if err != nil {
		var refused *ArchiveError
		if errors.As(err, &refused) {
			return err
		}
		return fmt.Errorf("read the archive %s: %w", zipPath, err)
	}
	plans, _, err := planEntries(reader.File, info.Size(), limits)
	if err != nil {
		return err
	}
	chosen := make([]entryPlan, 0, len(files))
	var total uint64
	for _, f := range files {
		i := slices.IndexFunc(plans, func(p entryPlan) bool { return !p.dir && p.name == f.Entry })
		if i < 0 {
			return &MissingEntryError{Entry: f.Entry}
		}
		plan := plans[i]
		// planEntries held the stated size to MaxFileBytes, so it fits an int64.
		if f.Size > 0 && plan.size != uint64(f.Size) {
			return &EntrySizeError{Entry: f.Entry, Want: f.Size, Got: int64(plan.size)}
		}
		plan.path = f.Name
		chosen = append(chosen, plan)
		total += plan.size
	}
	return c.writeArchive(ctx, destDir, chosen, total)
}

// errDirectoryTooLarge ends the reading of an archive directory that is
// larger than the entry limit allows.
var errDirectoryTooLarge = errors.New("the directory of the archive is too large")

// directoryGuard passes reads to an archive file. While guarded is set, it
// counts the bytes and fails when they pass the budget.
type directoryGuard struct {
	file    io.ReaderAt
	guarded bool
	budget  int64
}

// ReadAt reads from the archive file. It returns errDirectoryTooLarge when
// the guarded reads pass the budget.
func (g *directoryGuard) ReadAt(p []byte, off int64) (int, error) {
	n, err := g.file.ReadAt(p, off)
	if g.guarded {
		g.budget -= int64(n)
		if g.budget < 0 {
			return 0, errDirectoryTooLarge
		}
	}
	return n, err
}

// openArchive reads the directory of an archive. archive/zip keeps every
// entry of the directory in memory before it returns, and the entry limit
// can only count them after that. So the bytes that archive/zip reads are
// bounded here: a directory with millions of entries ends the reading
// early, and not the memory of the machine.
func openArchive(file io.ReaderAt, size int64, limits Limits) (*zip.Reader, error) {
	guard := &directoryGuard{file: file, guarded: true, budget: math.MaxInt64}
	if entries := int64(limits.MaxEntries); entries < (math.MaxInt64-directoryOverhead)/entryHeaderBytes {
		guard.budget = directoryOverhead + entries*entryHeaderBytes
	}
	reader, err := zip.NewReader(guard, size)
	// The content of the entries is read through the same guard, and its
	// size has its own limits.
	guard.guarded = false
	switch {
	case errors.Is(err, errDirectoryTooLarge):
		return nil, &ArchiveError{Reason: ReasonDirectoryTooLarge}
	case err != nil && (reader == nil || !errors.Is(err, zip.ErrInsecurePath)):
		return nil, err
	}
	// With GODEBUG=zipinsecurepath=0 the reader reports a name that is not
	// local and still returns the entries. The checks of the package then
	// give the exact reason.
	return reader, nil
}

// entryPlan is one entry that passed every check and can be written.
type entryPlan struct {
	name string
	mode fs.FileMode
	size uint64
	open func() (io.ReadCloser, error)
	// path is the checked name with the separators of this system.
	path string
	dir  bool
}

// planEntries checks every entry of an archive: its name, its kind, its
// path against the paths of the other entries, and its stated size against
// the limits. It reads only the directory of the archive, so a refusal
// costs no disk space. total is the sum of the sizes that the archive
// states for its files.
func planEntries(files []*zip.File, archiveSize int64, limits Limits) (plans []entryPlan, total uint64, err error) {
	if len(files) > limits.MaxEntries {
		return nil, 0, &ArchiveError{Reason: ReasonTooManyEntries}
	}
	type known struct {
		name string
		dir  bool
	}
	// seen holds every file and folder that the archive creates, under a
	// key that ignores letter case.
	seen := make(map[string]known, len(files))
	claim := func(parts []string, dir bool) bool {
		name := strings.Join(parts, "/")
		key := foldCase(name)
		old, taken := seen[key]
		if !taken {
			seen[key] = known{name: name, dir: dir}
			return true
		}
		// A folder can be named again, by its own entry or as the parent
		// of another entry, but only in the same spelling.
		return dir && old.dir && old.name == name
	}

	plans = make([]entryPlan, 0, len(files))
	for _, file := range files {
		refuse := func(reason Reason) ([]entryPlan, uint64, error) {
			return nil, 0, &ArchiveError{Entry: file.Name, Reason: reason}
		}
		parts, dir, reason := entryPath(file.Name)
		if reason != "" {
			return refuse(reason)
		}
		switch mode := file.Mode(); {
		case mode.IsDir():
			dir = true
		case !mode.IsRegular():
			return refuse(ReasonNotFileOrFolder)
		}
		if dir && file.UncompressedSize64 != 0 {
			return refuse(ReasonNotFileOrFolder)
		}

		for i := 1; i < len(parts); i++ {
			if !claim(parts[:i], true) {
				return refuse(ReasonCollision)
			}
		}
		if !claim(parts, dir) {
			return refuse(ReasonCollision)
		}
		if len(seen) > limits.MaxEntries {
			return nil, 0, &ArchiveError{Reason: ReasonTooManyEntries}
		}

		if !dir {
			if file.UncompressedSize64 > uint64(limits.MaxFileBytes) {
				return refuse(ReasonFileTooLarge)
			}
			// Each size is at most MaxFileBytes and the sum is checked
			// after each step, so the sum cannot wrap around.
			total += file.UncompressedSize64
			if total > uint64(limits.MaxTotalBytes) {
				return nil, 0, &ArchiveError{Reason: ReasonTotalTooLarge}
			}
		}
		plans = append(plans, entryPlan{
			name: file.Name, mode: file.Mode(), size: file.UncompressedSize64, open: file.Open,
			path: filepath.Join(parts...), dir: dir,
		})
	}
	// The size of the archive file is a fact. The packed sizes in its
	// directory are claims, and entries can share their data.
	if total > ratioFloor && total/uint64(limits.MaxRatio) > uint64(archiveSize) {
		return nil, 0, &ArchiveError{Reason: ReasonRatio}
	}
	return plans, total, nil
}

// writeEntries writes the entries into the folder dir.
func writeEntries(ctx context.Context, root *os.Root, plans []entryPlan) error {
	buf := make([]byte, copyBuffer)
	for _, plan := range plans {
		if err := ctx.Err(); err != nil {
			return err
		}
		folder := plan.path
		if !plan.dir {
			folder = filepath.Dir(plan.path)
		}
		if folder != "." {
			if err := root.MkdirAll(folder, 0o755); err != nil {
				return fmt.Errorf("unpack the archive entry %q: %w", plan.name, err)
			}
		}
		if plan.dir {
			continue
		}
		if err := writeEntry(ctx, root, plan, buf); err != nil {
			var refused *ArchiveError
			if errors.As(err, &refused) {
				refused.Entry = plan.name
				return refused
			}
			return fmt.Errorf("unpack the archive entry %q: %w", plan.name, err)
		}
	}
	return nil
}

// writeEntry writes one file.
func writeEntry(ctx context.Context, root *os.Root, plan entryPlan, buf []byte) error {
	src, err := plan.open()
	if err != nil {
		return err
	}
	defer src.Close()
	return writeEntryFromReader(ctx, root, plan, src, buf)
}

// writeEntryFromReader writes one regular file from src. The caller owns src.
func writeEntryFromReader(ctx context.Context, root *os.Root, plan entryPlan, src io.Reader, buf []byte) error {
	perm := fs.FileMode(0o644)
	if plan.mode&0o111 != 0 {
		perm = 0o755
	}
	// O_EXCL: two entries never write one file. The name check finds the
	// collisions that show in the names. This finds the ones that only the
	// file system knows, such as the short names of Windows.
	dst, err := root.OpenFile(plan.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	err = copyEntry(ctx, dst, src, int64(plan.size), buf)
	if err == nil {
		// The folder gets its final name right after the last entry. A
		// power cut must not leave a file there with a size and no bytes.
		err = dst.Sync()
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	return err
}

// copyEntry writes the content of one entry and counts the bytes. It stops
// when the entry holds more bytes than it stated, and it fails when the
// entry holds fewer. The limits were checked against the stated sizes, so
// the count must never pass them.
func copyEntry(ctx context.Context, dst io.Writer, src io.Reader, stated int64, buf []byte) error {
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if written+int64(n) > stated {
				return &ArchiveError{Reason: ReasonContentMismatch}
			}
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			written += int64(n)
		}
		switch {
		case readErr == io.EOF && written != stated:
			return &ArchiveError{Reason: ReasonContentMismatch}
		case readErr == io.EOF:
			return nil
		case errors.Is(readErr, zip.ErrFormat), errors.Is(readErr, zip.ErrChecksum), errors.Is(readErr, io.ErrUnexpectedEOF):
			// The reader of archive/zip found the same thing first: more
			// bytes than stated, fewer, or another checksum.
			return &ArchiveError{Reason: ReasonContentMismatch}
		case readErr != nil:
			return readErr
		}
	}
}

// entryPath checks the name of an archive entry and returns its parts. dir
// is true for a name that ends with a slash, which is how an archive marks
// a folder. reason is empty when the name is accepted.
func entryPath(name string) (parts []string, dir bool, reason Reason) {
	switch {
	case name == "" || len(name) > maxNameBytes || !utf8.ValidString(name):
		return nil, false, ReasonInvalidName
	case strings.Contains(name, `\`):
		return nil, false, ReasonBackslash
	case strings.Contains(name, ":"):
		return nil, false, ReasonColon
	case name[0] == '/':
		return nil, false, ReasonAbsolutePath
	}
	name, dir = strings.CutSuffix(name, "/")
	parts = strings.Split(name, "/")
	for _, part := range parts {
		if reason := checkPart(part); reason != "" {
			return nil, false, reason
		}
	}
	return parts, dir, ""
}

// checkPart checks one part of an entry name, between two slashes.
func checkPart(part string) Reason {
	switch {
	case part == "" || part == ".":
		return ReasonInvalidName
	case part == "..":
		return ReasonParentPath
	case strings.HasSuffix(part, ".") || strings.HasSuffix(part, " "):
		return ReasonTrailingDotOrSpace
	case isDeviceName(part):
		return ReasonDeviceName
	}
	for _, r := range part {
		if unicode.IsControl(r) || strings.ContainsRune(`<>"|?*`, r) {
			return ReasonInvalidName
		}
	}
	return ""
}

// isDeviceName reports whether Windows can read a file name as the name of
// a device. It does so in any letter case, and before Windows 11 also with
// an extension: "NUL.txt" is the device NUL there.
func isDeviceName(part string) bool {
	base, _, _ := strings.Cut(part, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	for _, port := range []string{"COM", "LPT"} {
		number, found := strings.CutPrefix(base, port)
		if !found {
			continue
		}
		switch number {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
			// Windows takes the superscript digits as port numbers too.
			return true
		}
	}
	return false
}

// foldCase returns a form of path in which two paths are equal when a file
// system that ignores letter case can take them for one. NTFS compares the
// upper-case forms of the letters. Other file systems fold the case by the
// rule of Unicode. The form follows both, so it joins a few more letters
// than either rule.
func foldCase(path string) string {
	return strings.Map(func(r rune) rune {
		r = unicode.ToUpper(r)
		least := r
		for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
			least = min(least, folded)
		}
		return least
	}, path)
}
