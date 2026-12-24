package prep

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
// \d matches them). The match is case-sensitive, as the converter's regular expression
// is, even on a file system that ignores case.
var numberedShard = regexp.MustCompile(`^model-\p{Nd}+-of-\p{Nd}+\.safetensors$`)

// errFolderTooLarge is the error of a folder with more entries than maxFolderEntries.
var errFolderTooLarge = errors.New("checkpoint folder has too many entries")

// folderNames is the list of one folder. Prep reads names only. It opens no entry.
type folderNames struct {
	// isFile maps each name to true when an entry of that name is not a directory. The
	// key is the name as the rule compares it: folded when the file system ignores case.
	isFile map[string]bool
	// files lists the names of the entries that are not directories, as the file system
	// gives them. The shard pattern is matched against these.
	files []string
}

// listFolder reads the names of the entries of the folder, at most maxFolderEntries+1
// of them. The fold argument says whether the names compare with their case folded. An
// operating-system error names the folder, so the caller logs no text of it.
func listFolder(dir string, fold bool) (folderNames, error) {
	f, err := os.Open(dir)
	if err != nil {
		return folderNames{}, fmt.Errorf("open folder: %w", err)
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(maxFolderEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return folderNames{}, fmt.Errorf("list folder: %w", err)
	}
	if len(entries) > maxFolderEntries {
		return folderNames{}, errFolderTooLarge
	}
	out := folderNames{isFile: make(map[string]bool, len(entries))}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if countsAsFile(filepath.Join(dir, e.Name()), e) {
			out.isFile[foldName(e.Name(), fold)] = true
		}
		out.files = append(out.files, e.Name())
	}
	return out, nil
}

// countsAsFile reports whether an entry that is not a directory counts as a file of a rule.
// A link counts when its target is a regular file, which a model cache relies on. A broken
// link, or a link to a folder, does not: the converter opens the name and fails late. A link
// whose target cannot be read for another reason still counts, so the folder is not refused
// for a fault that the check cannot judge.
func countsAsFile(path string, e fs.DirEntry) bool {
	if e.Type()&fs.ModeSymlink == 0 {
		return true
	}
	fi, err := os.Stat(path)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	return fi.Mode().IsRegular()
}

// foldName returns the name as a rule compares it. With fold set, the ASCII letters are
// lowercase, as they are where the file system ignores case. Every name that a rule
// names is ASCII, so folding the ASCII letters is the whole fold. Other bytes stay, as
// engine.FoldPath keeps them.
func foldName(name string, fold bool) string {
	if !fold {
		return name
	}
	b := []byte(name)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// sourceFolder is the view of a checkpoint folder that the file check reads. The names
// of the top folder are read first. A folder directly under it is read only when a rule
// asks for its names, and at most once.
type sourceFolder struct {
	dir  string
	fold bool
	top  folderNames
	sub  map[string]folderNames
	// openFile opens a weights file for its header. It is openWeight, and a test replaces
	// it to see which files are read.
	openFile func(path string) (io.ReadCloser, int64, error)
	// headerBudget is the header bytes that the header checks may read for this folder. The
	// checks of one folder share it, and each read lowers it. It starts at maxTensorHeaders,
	// and a test lowers it to see the budget run out.
	headerBudget int64
}

// openSourceFolder lists the top folder of a checkpoint. An error here stops the check,
// so the caller does not judge the folder.
func openSourceFolder(dir string, fold bool) (*sourceFolder, error) {
	top, err := listFolder(dir, fold)
	if err != nil {
		return nil, err
	}
	return &sourceFolder{dir: dir, fold: fold, top: top, sub: map[string]folderNames{}, openFile: openWeight, headerBudget: maxTensorHeaders}, nil
}

// listSub returns the names of the folder directly under the top folder. A folder that
// cannot be read holds no names: a file of that name, or a missing folder, is none. Only
// a folder with too many entries is an error, because the check cannot judge it.
func (f *sourceFolder) listSub(name string) (folderNames, error) {
	if names, ok := f.sub[name]; ok {
		return names, nil
	}
	names, err := listFolder(filepath.Join(f.dir, name), f.fold)
	if errors.Is(err, errFolderTooLarge) {
		return folderNames{}, err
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
		return f.top.isFile[foldName(sub, f.fold)], nil
	}
	names, err := f.listSub(sub)
	if err != nil {
		return false, err
	}
	return names.isFile[foldName(name, f.fold)], nil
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
	for _, name := range names.files {
		if numberedShard.MatchString(name) {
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
		missing, met, err := f.tokenizerGap(rule.Tokenizer)
		if err != nil {
			return "", nil, err
		}
		if !met {
			return apitypes.CodePrepSourceFileMissing, map[string]any{"file": missing, "need": apitypes.PrepNeedFile}, nil
		}
	}
	return "", nil, nil
}

// tokenizerGap tries the layouts in order. It reports true when one layout has every one
// of its files. Otherwise it returns the first missing file of the layout that has the
// most of its files present; a tie goes to the first such layout. A folder under the top
// folder is read only when no earlier layout is met.
func (f *sourceFolder) tokenizerGap(layouts [][]string) (string, bool, error) {
	best, bestPresent := "", -1
	for _, layout := range layouts {
		present, first := 0, ""
		for _, name := range layout {
			ok, err := f.isFile(name)
			if err != nil {
				return "", false, err
			}
			if ok {
				present++
			} else if first == "" {
				first = name
			}
		}
		if first == "" {
			return "", true, nil
		}
		if present > bestPresent {
			best, bestPresent = first, present
		}
	}
	return best, false, nil
}

// checkSource lists the top folder of the checkpoint at dir and checks the rules of the
// recipe against it: the files, then the pinned rule of the Basalt version. The fold
// argument says whether the names compare with their case folded. An error means that
// the folder cannot be judged, and the caller does not refuse it.
func checkSource(ctx context.Context, dir string, r Recipe, cfg checkpointConfig, version string, fold bool) (string, map[string]any, error) {
	f, err := openSourceFolder(dir, fold)
	if err != nil {
		return "", nil, err
	}
	code, detail, err := checkFiles(f, r.Files)
	if err != nil || code != "" || !r.Pinned.appliesTo(version) {
		return code, detail, err
	}
	return checkPinned(ctx, f, r.Pinned, cfg)
}

// checkPinned returns the code of the first part of the pinned rule that the folder
// fails. A part that depends on config.json is checked only when config.json has it. The
// settings of the vision part come first, because they need no weight file, so a refusal
// for them stops the check before any header is read. The vision tensors come last, because
// they are the only part that reads every header.
func checkPinned(ctx context.Context, f *sourceFolder, rule PinnedRule, cfg checkpointConfig) (string, map[string]any, error) {
	if code, detail := checkVisionConfig(rule.Vision, cfg.Vision); code != "" {
		return code, detail, nil
	}
	if cfg.Vision != nil {
		for _, name := range rule.WithVision {
			ok, err := f.isFile(name)
			if err != nil {
				return "", nil, err
			}
			if !ok {
				return apitypes.CodePrepSourceFileMissing, map[string]any{"file": name, "need": apitypes.PrepNeedFile}, nil
			}
		}
	}
	if code, detail := checkPreprocessor(f.dir, rule.Vision); code != "" {
		return code, detail, nil
	}
	code, detail, err := checkDraftHead(ctx, f, rule.DraftHead)
	if err != nil || code != "" {
		return code, detail, err
	}
	return checkVisionTensors(ctx, f, rule.Vision, cfg.Vision)
}
