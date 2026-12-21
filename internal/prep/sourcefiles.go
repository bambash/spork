package prep

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"github.com/bambash/spork/internal/api/apitypes"
)

// maxFolderEntries is the number of entries of a checkpoint folder that prep reads.
// A folder with more entries is not judged, so the check reads at most one entry
// more than this bound.
const maxFolderEntries = 10000

// numberedShard matches the name of a numbered shard. The converter's own pattern
// takes any number of digits. Prep takes five, as the shards of the release do, so a
// name with fewer digits is not counted.
var numberedShard = regexp.MustCompile(`^model-[0-9]{5}-of-[0-9]{5}\.safetensors$`)

// errFolderTooLarge is the error of a folder with more entries than maxFolderEntries.
var errFolderTooLarge = errors.New("checkpoint folder has too many entries")

// folderNames is the list of a checkpoint folder: each entry name maps to true when the
// entry is not a directory. Prep reads names only. It opens no entry and follows no link.
type folderNames map[string]bool

// listFolder reads the names of the entries of the checkpoint folder, at most
// maxFolderEntries+1 of them. The error of an operating system names the folder, so
// the caller logs no text of it.
func listFolder(dir string) (folderNames, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open checkpoint folder: %w", err)
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(maxFolderEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("list checkpoint folder: %w", err)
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

// checkFiles returns the code of the first file that the rule needs and the folder lacks,
// with its detail. It returns "" when the folder holds every file of the rule. The detail
// holds only fixed words and the name of a file of the rule, never a name of the folder.
func checkFiles(names folderNames, rule FileRule) (string, map[string]any) {
	if rule.Shards == ShardsNumbered && !hasNumberedShard(names) {
		return apitypes.CodePrepSourceFileMissing, map[string]any{
			"file": apitypes.PrepFileShardPattern,
			"need": apitypes.PrepNeedNumberedShards,
		}
	}
	for _, name := range rule.Required {
		if !names[name] {
			return apitypes.CodePrepSourceFileMissing, map[string]any{
				"file": name,
				"need": apitypes.PrepNeedFile,
			}
		}
	}
	return "", nil
}

// hasNumberedShard reports whether the folder holds a file named as a numbered shard.
func hasNumberedShard(names folderNames) bool {
	for name, isFile := range names {
		if isFile && numberedShard.MatchString(name) {
			return true
		}
	}
	return false
}
