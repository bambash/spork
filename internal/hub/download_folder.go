package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/store"
)

// recordName is the name of the source record in the folder of a download.
// It says which download made the folder, what the folder holds, and how
// each file is checked.
const recordName = "spork-download.json"

// partLockSuffix ends the name of the lock file that package fetch keeps beside
// a file while a download of it runs. A process that ends without its unlock
// leaves the empty file behind, and the download owns it.
const partLockSuffix = ".part.lock"

// maxLabelBytes is the longest label of a choice in a folder name.
const maxLabelBytes = 64

// maxRecordBytes is the largest source record that ReadFolderRecord reads.
// The record of the largest split set is far below it.
const maxRecordBytes = 4 << 20

// errFolderRefused is in the chain of the error of a download whose folder,
// or a folder or file on the way into it, is not one that Spork made for
// the download inside the models folder.
var errFolderRefused = errors.New("the folder is not one that Spork made for this download inside the models folder")

// sourceRecord is the content of the source record.
type sourceRecord struct {
	// Job is the ID of the download that made the folder. Spork writes into
	// the folder, and removes it, only for that download.
	Job      string                 `json:"job"`
	Repo     string                 `json:"repo"`
	Revision string                 `json:"revision"`
	Commit   string                 `json:"commit"`
	Choice   string                 `json:"choice"`
	Kind     apitypes.HubChoiceKind `json:"kind"`
	// Complete is true once every file is there and passed its check.
	Complete bool         `json:"complete"`
	Files    []recordFile `json:"files"`
}

// recordFile is one file of the source record. Check is "size" for a file
// that the Hub states no SHA-256 for: Spork checks its size only.
type recordFile struct {
	Path      string                    `json:"path"`
	SizeBytes int64                     `json:"size_bytes"`
	SHA256    string                    `json:"sha256,omitempty"`
	Check     apitypes.HubDownloadCheck `json:"check"`
}

// FolderRecord is what the source record of a download folder says, after
// ReadFolderRecord has checked it against the folder.
type FolderRecord struct {
	// Repo is the repo ID of the download: owner/name.
	Repo string
	// Label names the choice for people: its label, or its kind for a
	// checkpoint and for a choice without a label.
	Label string
	// Owned are the paths inside the folder, with "/" between folders, that
	// the download owns: each file of the record, the part file, the state
	// file and the lock file that package fetch keeps beside it, and the
	// record itself. A path of the list need not exist.
	Owned []string
}

// ReadFolderRecord reads the source record of the download folder dir. dir
// must sit directly inside root, the managed models folder, and be a plain
// folder. The record must be a regular file of at most 4 MB that parses,
// with a download ID, a valid repo ID, and file paths that ValidFilePath
// accepts, that are not the record and that stay inside dir. Its choice,
// made again from its file paths as the Hub view groups them, must have the
// kind of the record and give the name of dir. So a record that was copied
// into another folder, or edited to name another repo or choice, does not
// count. The sizes and the hashes of the record are not read.
//
// ReadFolderRecord changes nothing. A record that does not count is an
// error.
func ReadFolderRecord(root, dir string) (FolderRecord, error) {
	if root == "" || !filepath.IsAbs(root) || !filepath.IsAbs(dir) || !sameDir(filepath.Dir(filepath.Clean(dir)), root) {
		return FolderRecord{}, fmt.Errorf("%w: %s is not directly inside the models folder", errFolderRefused, dir)
	}
	dir = filepath.Clean(dir)
	name := filepath.Base(dir)
	r, err := os.OpenRoot(root)
	if err != nil {
		return FolderRecord{}, fmt.Errorf("open the models folder: %w", err)
	}
	defer r.Close()
	info, err := r.Lstat(name)
	if err != nil {
		return FolderRecord{}, fmt.Errorf("look at the download folder: %w", err)
	}
	if !plainDir(info) {
		return FolderRecord{}, fmt.Errorf("%w: %s is a link or not a folder", errFolderRefused, dir)
	}
	rec, err := readRecord(r, filepath.Join(name, recordName))
	if err != nil {
		return FolderRecord{}, err
	}
	if !downloadIDPattern.MatchString(rec.Job) || !ValidRepoID(rec.Repo) || len(rec.Files) == 0 {
		return FolderRecord{}, fmt.Errorf("%w: the source record in %s is not valid", errFolderRefused, dir)
	}
	files := make([]apitypes.HubFile, 0, len(rec.Files))
	owned := make([]string, 0, 4*len(rec.Files)+1)
	for _, f := range rec.Files {
		if !ValidFilePath(f.Path) || strings.EqualFold(f.Path, recordName) ||
			!insideDir(dir, filepath.Join(dir, filepath.FromSlash(f.Path))) {
			return FolderRecord{}, fmt.Errorf("%w: the source record in %s names the file path %q", errFolderRefused, dir, f.Path)
		}
		files = append(files, apitypes.HubFile{Path: f.Path})
		// ".part" and ".part.json" are the names that package fetch gives the
		// bytes and the state of a file that is not complete. partLockSuffix is
		// its lock, which a crash leaves behind.
		owned = append(owned, f.Path, f.Path+".part", f.Path+".part.json", f.Path+partLockSuffix)
	}
	owned = append(owned, recordName)
	choices := groupFiles(files)
	at := slices.IndexFunc(choices, func(c apitypes.HubChoice) bool { return c.ID == rec.Choice && c.Kind == rec.Kind })
	if at < 0 || !sameDir(folderName(rec.Repo, choices[at]), name) {
		return FolderRecord{}, fmt.Errorf("%w: the source record in %s belongs to another folder", errFolderRefused, dir)
	}
	label := choices[at].Label
	if choices[at].Kind == apitypes.HubChoiceCheckpoint || label == "" {
		label = string(choices[at].Kind)
	}
	return FolderRecord{Repo: rec.Repo, Label: label, Owned: owned}, nil
}

// readRecord reads the source record at rel inside r: a regular file of at
// most maxRecordBytes that parses.
func readRecord(r *os.Root, rel string) (sourceRecord, error) {
	info, err := r.Lstat(rel)
	if err != nil {
		return sourceRecord{}, fmt.Errorf("look at the source record: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxRecordBytes {
		return sourceRecord{}, fmt.Errorf("%w: the source record is not a plain file of at most %d bytes", errFolderRefused, maxRecordBytes)
	}
	f, err := r.Open(rel)
	if err != nil {
		return sourceRecord{}, fmt.Errorf("open the source record: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRecordBytes+1))
	if err != nil {
		return sourceRecord{}, fmt.Errorf("read the source record: %w", err)
	}
	if len(data) > maxRecordBytes {
		return sourceRecord{}, fmt.Errorf("%w: the source record is larger than %d bytes", errFolderRefused, maxRecordBytes)
	}
	var rec sourceRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return sourceRecord{}, fmt.Errorf("%w: the source record does not parse", errFolderRefused)
	}
	return rec, nil
}

// folderName returns the name of the folder of a download: the owner, the
// name and the label of the choice, joined by "--". A repo ID never holds
// "--", so the name tells the parts apart. The label is the kind for a
// checkpoint and for a choice without a label.
func folderName(repo string, choice apitypes.HubChoice) string {
	owner, name, _ := strings.Cut(repo, "/")
	label := choice.Label
	if choice.Kind == apitypes.HubChoiceCheckpoint || label == "" {
		label = string(choice.Kind)
	}
	return owner + "--" + name + "--" + safeLabel(label)
}

// safeLabel returns the label with letters, digits, "-", "_" and "." only,
// every other byte as "-", at most 64 bytes, and without "-" or "." at the
// ends. It returns "model" when nothing is left.
func safeLabel(label string) string {
	var b strings.Builder
	for i := 0; i < len(label) && b.Len() < maxLabelBytes; i++ {
		c := label[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	if out := strings.Trim(b.String(), "-."); out != "" {
		return out
	}
	return "model"
}

// newFolder makes the folder of a new download inside root. It refuses a
// root that is not a folder, and a folder that exists already: Spork
// downloads only into a folder that it makes.
func newFolder(root, folder string) error {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return &Error{Code: apitypes.CodeHubFolderRefused, Message: fmt.Sprintf(msgNoRoot, root)}
	}
	if err := os.Mkdir(folder, 0o755); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return &Error{Code: apitypes.CodeHubFolderRefused, Message: fmt.Sprintf(msgFolderExists, folder)}
		}
		return fmt.Errorf("make the download folder: %w", err)
	}
	return nil
}

// claimFolder checks the folder of a download before the download writes
// into it: it sits directly inside root, the models folder of now; it is a
// plain folder and no link; and its source record names the download. A
// folder that is gone is made again with a new record, as after a cancel
// that removed the files.
func claimFolder(root string, job apitypes.HubDownload) error {
	if root == "" || !sameDir(filepath.Dir(job.Folder), root) {
		return fmt.Errorf("%w: %s is not directly inside the models folder", errFolderRefused, job.Folder)
	}
	info, err := os.Lstat(job.Folder)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(job.Folder, 0o755); err != nil {
			return fmt.Errorf("make the download folder: %w", err)
		}
		return writeRecord(job, false)
	}
	if err != nil {
		return fmt.Errorf("look at the download folder: %w", err)
	}
	if !plainDir(info) {
		return fmt.Errorf("%w: %s is a link or not a folder", errFolderRefused, job.Folder)
	}
	if !ownsFolder(job) {
		return fmt.Errorf("%w: the source record in %s names another download", errFolderRefused, job.Folder)
	}
	return nil
}

// ownsFolder reports whether the folder of the download holds a source
// record, as a plain file, that names the download.
func ownsFolder(job apitypes.HubDownload) bool {
	path := filepath.Join(job.Folder, recordName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	var rec sourceRecord
	return store.ReadJSON(path, &rec) == nil && rec.Job == job.ID
}

// removeFolder deletes the folder of a download with every file in it. It
// deletes only a plain folder that sits directly inside root, the models
// folder of now, and whose source record names the download. A folder that
// is gone is no error.
func removeFolder(root string, job apitypes.HubDownload) error {
	if root == "" || !sameDir(filepath.Dir(job.Folder), root) {
		return &Error{Code: apitypes.CodeHubFolderRefused, Message: msgNotRemoved}
	}
	info, err := os.Lstat(job.Folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("look at the download folder: %w", err)
	}
	if !plainDir(info) || !ownsFolder(job) {
		return &Error{Code: apitypes.CodeHubFolderRefused, Message: msgNotRemoved}
	}
	if err := os.RemoveAll(job.Folder); err != nil {
		return fmt.Errorf("remove the download folder: %w", err)
	}
	return nil
}

// fileDest returns the path of a file of a download below its folder, and
// makes the folders on the way. It refuses a path that ValidFilePath
// refuses, the name of the source record, a path that leaves the folder,
// and a link or anything else that is not a plain folder or a plain file on
// the way, also at the names of the part, state and lock files of package
// fetch.
func fileDest(folder, rel string) (string, error) {
	if !ValidFilePath(rel) || strings.EqualFold(rel, recordName) {
		return "", fmt.Errorf("%w: the file path %q is not accepted", errFolderRefused, rel)
	}
	dest := filepath.Join(folder, filepath.FromSlash(rel))
	if !insideDir(folder, dest) {
		return "", fmt.Errorf("%w: the file path %q leaves the folder", errFolderRefused, rel)
	}
	parts := strings.Split(rel, "/")
	dir := folder
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.Mkdir(dir, 0o755); err != nil {
				return "", fmt.Errorf("make a folder of the download: %w", err)
			}
		case err != nil:
			return "", fmt.Errorf("look at a folder of the download: %w", err)
		case !plainDir(info):
			return "", fmt.Errorf("%w: %s is a link or not a folder", errFolderRefused, dir)
		}
	}
	// ".part" and ".part.json" are the names that package fetch gives the
	// bytes and the state of a file that is not complete. The lock of package
	// fetch follows a link at partLockSuffix, and its unlock would remove the
	// target of the link.
	for _, path := range []string{dest, dest + ".part", dest + ".part.json", dest + partLockSuffix} {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("look at a file of the download: %w", err)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%w: %s is a link or not a file", errFolderRefused, path)
		}
	}
	return dest, nil
}

// writeRecord writes the source record of the download into its folder.
func writeRecord(job apitypes.HubDownload, complete bool) error {
	rec := sourceRecord{
		Job: job.ID, Repo: job.Repo, Revision: job.Revision, Commit: job.Commit,
		Choice: job.Choice, Kind: job.Kind, Complete: complete,
		Files: make([]recordFile, 0, len(job.Files)),
	}
	for _, f := range job.Files {
		rec.Files = append(rec.Files, recordFile{Path: f.Path, SizeBytes: f.SizeBytes, SHA256: f.SHA256, Check: f.Check})
	}
	if err := store.WriteJSON(filepath.Join(job.Folder, recordName), rec, 0o644); err != nil {
		return fmt.Errorf("write the source record: %w", err)
	}
	return nil
}

// plainDir reports whether info is a folder that is no link and no other
// reparse point. On Windows a junction or a mount point is ModeIrregular.
func plainDir(info fs.FileInfo) bool {
	return info.IsDir() && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0
}

// insideDir reports whether path is below dir, and not dir itself.
func insideDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// sameDir reports whether two paths name the same folder. Windows does not
// tell upper and lower case apart in a path.
func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// hasSize reports whether path is a plain file of the size.
func hasSize(path string, size int64) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() == size
}
