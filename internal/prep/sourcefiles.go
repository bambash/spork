package prep

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

// maxFolderEntries is the number of entries of a folder that prep reads. A folder
// with more entries is not judged, so a read takes at most one entry more than this.
const maxFolderEntries = 10000

// numberedShard matches the name of a numbered shard as the converter's Checkpoint
// does: the whole name, and any number of digits (Unicode decimal digits, as Python's
// \d matches them).
var numberedShard = regexp.MustCompile(`^model-\p{Nd}+-of-\p{Nd}+\.safetensors$`)

// errFolderTooLarge is the error of a folder with more entries than maxFolderEntries.
var errFolderTooLarge = errors.New("checkpoint folder has too many entries")

// folderNames is the list of a folder: each entry name maps to true when the entry is
// not a directory. Prep reads names only. It opens no entry.
type folderNames map[string]bool

// listFolder reads the names of the entries of the folder, at most maxFolderEntries+1
// of them. An operating-system error names the folder, so the caller logs no text of it.
func listFolder(dir string) (folderNames, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open folder: %w", err)
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(maxFolderEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("list folder: %w", err)
	}
	if len(entries) > maxFolderEntries {
		return nil, errFolderTooLarge
	}
	names := make(folderNames, len(entries))
	for _, e := range entries {
		names[e.Name()] = !e.IsDir()
	}
	return names, nil
}

// sourceFolder is the view of a checkpoint folder that the file check reads. The
// names of the top folder are read first. A folder directly under it is read only when
// a rule asks for its names, and at most once.
type sourceFolder struct {
	dir string
	top folderNames
	sub map[string]folderNames
}

// openSourceFolder lists the top folder of a checkpoint. An error here stops the
// check, so the caller does not judge the folder.
func openSourceFolder(dir string) (*sourceFolder, error) {
	top, err := listFolder(dir)
	if err != nil {
		return nil, err
	}
	return &sourceFolder{dir: dir, top: top, sub: map[string]folderNames{}}, nil
}

// listSub returns the names of the folder directly under the top folder. A folder that
// cannot be read holds no names: a file of that name, or a missing folder, is none. Only
// a folder with too many entries is an error, because the check cannot judge it.
func (f *sourceFolder) listSub(name string) (folderNames, error) {
	if names, ok := f.sub[name]; ok {
		return names, nil
	}
	names, err := listFolder(filepath.Join(f.dir, name))
	if errors.Is(err, errFolderTooLarge) {
		return nil, err
	}
	if err != nil {
		names = folderNames{}
	}
	f.sub[name] = names
	return names, nil
}

// isFile reports whether the slash-separated name is a file of the folder: a name at the
// top, or a name one folder down. A name with more levels is not a file of the folder.
func (f *sourceFolder) isFile(rel string) (bool, error) {
	sub, name, nested := strings.Cut(rel, "/")
	if !nested {
		return f.top[sub], nil
	}
	names, err := f.listSub(sub)
	if err != nil {
		return false, err
	}
	return names[name], nil
}

// hasShard reports whether the folder named dir ("" for the top folder) holds a file
// named as a numbered shard.
func (f *sourceFolder) hasShard(dir string) (bool, error) {
	names := f.top
	if dir != "" {
		var err error
		if names, err = f.listSub(dir); err != nil {
			return false, err
		}
	}
	for name, isFile := range names {
		if isFile && numberedShard.MatchString(name) {
			return true, nil
		}
	}
	return false, nil
}

// checkFiles returns the code of the first file that the rule needs and the folder lacks,
// with its detail. It returns "" when the folder meets every part of the rule. The detail
// holds only fixed words and a name of the rule, never a name of the folder.
//
// The parts are checked in this order: the shards, the required files, the tokenizer
// layouts. A folder directly under the top folder is read only when the parts before it
// do not already decide the check.
func checkFiles(f *sourceFolder, rule FileRule) (string, map[string]any, error) {
	if rule.Shards == ShardsNumbered {
		found, err := f.hasShard("")
		if err != nil {
			return "", nil, err
		}
		if !found {
			if found, err = f.hasShard("tensors"); err != nil {
				return "", nil, err
			}
		}
		if !found {
			return apitypes.CodePrepSourceFileMissing, map[string]any{
				"file": apitypes.PrepFileShardPattern,
				"need": apitypes.PrepNeedNumberedShards,
			}, nil
		}
	}
	for _, name := range rule.Required {
		ok, err := f.isFile(name)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return apitypes.CodePrepSourceFileMissing, map[string]any{"file": name, "need": apitypes.PrepNeedFile}, nil
		}
	}
	if len(rule.Tokenizer) > 0 {
		met, err := f.anyLayoutMet(rule.Tokenizer)
		if err != nil {
			return "", nil, err
		}
		if !met {
			return apitypes.CodePrepSourceFileMissing, map[string]any{
				"file": rule.Tokenizer[0][0],
				"need": apitypes.PrepNeedFile,
			}, nil
		}
	}
	return "", nil, nil
}

// checkSourceFiles lists the top folder of the checkpoint at dir and checks the rule
// against it. An error means that the folder cannot be judged, and the caller does not
// refuse it.
func checkSourceFiles(dir string, rule FileRule) (string, map[string]any, error) {
	f, err := openSourceFolder(dir)
	if err != nil {
		return "", nil, err
	}
	return checkFiles(f, rule)
}

// anyLayoutMet reports whether one layout has every one of its files. The layouts are
// tried in order, so a folder under the top folder is read only when no earlier layout
// is met.
func (f *sourceFolder) anyLayoutMet(layouts [][]string) (bool, error) {
	for _, layout := range layouts {
		met := true
		for _, name := range layout {
			ok, err := f.isFile(name)
			if err != nil {
				return false, err
			}
			if !ok {
				met = false
				break
			}
		}
		if met {
			return true, nil
		}
	}
	return false, nil
}
