package checkpoint

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The files of a checkpoint folder.
const (
	configName           = "config.json"
	tokenizerConfigName  = "tokenizer_config.json"
	generationConfigName = "generation_config.json"
	preprocessorName     = "preprocessor_config.json"
	quantizeConfigName   = "quantize_config.json"
	indexName            = "model.safetensors.index.json"
	templateName         = "chat_template.jinja"
	templateJSONName     = "chat_template.json"
	weightsExt           = ".safetensors"
	pythonExt            = ".py"

	// The weight file of a checkpoint in one file, and the name before the
	// numbers of a checkpoint in several.
	standardWeightsName = "model.safetensors"
	standardSetPrefix   = "model"

	// The key of the index that maps the name of a tensor to its shard.
	weightMapKey = "weight_map"
)

// Limits on what the reader accepts.
const (
	// maxFolderEntries is the most entries of a folder that the reader
	// lists. A checkpoint folder holds some dozens of files.
	maxFolderEntries = 4096
	// maxShards is the most weight files of one checkpoint.
	maxShards = 4096
	// maxShardNameBytes is the longest name of a weight file in the index.
	maxShardNameBytes = 255
	// maxJSONBytes is the largest JSON file that the reader walks.
	maxJSONBytes = 100 << 20
	// maxHeadersBytes is how many bytes of safetensors headers the reader
	// walks for one checkpoint. One header can be 100 MiB, and many names of
	// a folder can lead to the same file. Without this limit, a folder of
	// links to one large header would keep a read busy for hours.
	maxHeadersBytes = 256 << 20
)

// processorConfigNames names the configs of the processors of a checkpoint.
// Each can name code of the checkpoint in an auto_map.
func processorConfigNames() [3]string {
	return [3]string{preprocessorName, "processor_config.json", "video_preprocessor_config.json"}
}

// listFolder returns the names of the entries of dir in order. It does not
// look into the folders inside dir.
func listFolder(ctx context.Context, dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open the checkpoint folder: %w", err)
	}
	defer f.Close()
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("list the checkpoint folder: %w", err)
		}
		entries, err := f.ReadDir(256)
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if len(names) > maxFolderEntries {
			return nil, fmt.Errorf("%w: the folder has more than %d entries", ErrNotCheckpoint, maxFolderEntries)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("list the checkpoint folder: %w", err)
		}
	}
	slices.Sort(names)
	return names, nil
}

// statRegular reports whether path is a regular file, and its size. It
// follows a link, because a model cache stores a checkpoint as links to its
// files. A path that is not there is not an error.
func statRegular(path string) (size int64, regular bool, err error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil || !st.Mode().IsRegular() {
		return 0, false, err
	}
	return st.Size(), true, nil
}

// openRegular opens the regular file at path and returns its size. It
// returns no file when there is no file, or the path is not a regular file.
func openRegular(path string) (*os.File, int64, error) {
	// The stat comes first: on some systems, to open a path that is not a
	// regular file has an effect.
	if _, regular, err := statRegular(path); err != nil || !regular {
		return nil, 0, err
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// readJSONFile walks the JSON file name of the folder dir with read. found
// is false when the folder has no such file.
func readJSONFile(ctx context.Context, dir, name string, read func(*lexer) error) (found bool, err error) {
	return walkJSONFile(ctx, dir, name, maxJSONBytes, read)
}

// walkJSONFile is readJSONFile with the limit on the size of the file.
func walkJSONFile(ctx context.Context, dir, name string, limit int64, read func(*lexer) error) (found bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("read %s: %w", name, err)
	}
	f, size, err := openRegular(filepath.Join(dir, name))
	if err != nil {
		return false, fmt.Errorf("open %s: %w", name, err)
	}
	if f == nil {
		return false, nil
	}
	defer f.Close()
	if size > limit {
		return true, fmt.Errorf("%s: %w: the file has %d bytes, the limit is %d", name, ErrCorrupt, size, limit)
	}
	if err := read(newLexer(&region{ctx: ctx, r: f, end: size})); err != nil {
		return true, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

// findShards looks for the weight files of the checkpoint in the folder dir,
// whose entries are names. It returns the names of the first choice in
// order: the files that the index names, or without an index the files that
// chooseShards takes. present lists the safetensors files of the folder in
// the order of their names.
func (i *Info) findShards(ctx context.Context, dir string, names []string) (shards []string, present []WeightFile, err error) {
	var presentNames []string
	for _, name := range names {
		if !strings.HasSuffix(name, weightsExt) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, nil, fmt.Errorf("look for the weight files: %w", err)
		}
		size, regular, err := statRegular(filepath.Join(dir, name))
		if err != nil {
			return nil, nil, fmt.Errorf("stat %s: %w", name, err)
		}
		if regular {
			presentNames = append(presentNames, name)
			present = append(present, WeightFile{Path: filepath.Join(dir, name), DiskBytes: size})
		}
	}

	found, err := readJSONFile(ctx, dir, indexName, func(l *lexer) error {
		var err error
		shards, err = readIndex(l)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	i.HasIndex = found
	if !found {
		if shards = chooseShards(presentNames); len(shards) == 0 {
			return nil, nil, fmt.Errorf("%w: the folder has no %s and no safetensors file", ErrNotCheckpoint, indexName)
		}
	}
	return shards, present, nil
}

// readIndex walks model.safetensors.index.json and returns the names of the
// shards in order. The index maps every tensor to its shard; the walk keeps
// each shard name once and no tensor name.
func readIndex(l *lexer) ([]string, error) {
	if err := l.enter('{'); err != nil {
		return nil, err
	}
	var shards map[string]struct{}
	for {
		key, more, err := l.member()
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
		if string(key) != weightMapKey {
			if err := l.skip(); err != nil {
				return nil, err
			}
			continue
		}
		if shards != nil {
			return nil, fmt.Errorf("%w: %s is there twice", ErrCorrupt, weightMapKey)
		}
		if shards, err = readWeightMap(l); err != nil {
			return nil, err
		}
	}
	if err := l.end(); err != nil {
		return nil, err
	}
	if len(shards) == 0 {
		return nil, fmt.Errorf("%w: the index names no shard", ErrCorrupt)
	}
	names := make([]string, 0, len(shards))
	for name := range shards {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

// readWeightMap reads the weight_map of the index and returns the set of the
// shard names.
func readWeightMap(l *lexer) (map[string]struct{}, error) {
	open, err := l.peek()
	if err != nil {
		return nil, err
	}
	if open != '{' {
		return nil, fmt.Errorf("%w: %s is not an object", ErrCorrupt, weightMapKey)
	}
	if err := l.enter('{'); err != nil {
		return nil, err
	}
	shards := make(map[string]struct{})
	for {
		_, more, err := l.member()
		if err != nil {
			return nil, err
		}
		if !more {
			return shards, nil
		}
		name, ok, err := l.short(maxShardNameBytes)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("%w: a shard name in the index is not a string of at most %d bytes", ErrCorrupt, maxShardNameBytes)
		}
		if _, seen := shards[string(name)]; seen {
			continue
		}
		if !localShardPath(string(name)) {
			return nil, fmt.Errorf("%w: the index names the shard %q, which is not a path inside the checkpoint folder", ErrCorrupt, name)
		}
		if len(shards) == maxShards {
			return nil, fmt.Errorf("%w: the index names more than %d shards", ErrCorrupt, maxShards)
		}
		shards[string(name)] = struct{}{}
	}
}

// localShardPath reports whether name is the path of a file inside the
// checkpoint folder: relative, with forward slashes between its parts, with
// no empty, "." or ".." part, and with no backslash, colon or NUL, so no
// drive, no root and no stream. The index is data from outside: any other
// name could point the reader at any file of the machine. A shard in a
// subfolder, such as tensors/model-00001-of-00004.safetensors, is allowed.
// The test is on the text: the folder joined with such a name stays inside
// the folder. It does not look at the disk. realFolders checks the folders
// of the name on the disk, because a folder that is a link can lead out.
func localShardPath(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:\x00") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return filepath.IsLocal(filepath.FromSlash(name))
}

// realFolders reports whether each folder between the checkpoint folder dir
// and the file name is a real folder on the disk. A link or a junction is
// not a real folder, and the test does not follow it. The index is data from
// outside, and a folder that is a link could point the reader at any folder
// of the machine, so the reader treats a shard below such a folder as
// missing. The shard file itself may be a link, as before: only the folders
// are checked. name must pass localShardPath. A name without a folder part
// has none to check, so the result is true.
func realFolders(dir, name string) bool {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		st, err := os.Lstat(filepath.Join(dir, filepath.Join(parts[:i]...)))
		if err != nil || !st.IsDir() {
			return false
		}
	}
	return true
}

// chooseShards returns the first choice of the weight files of a folder
// without an index, in order. present names the safetensors files of the
// folder, in order. Info.Shards states the rule.
//
// The function sees names only, so it cannot tell whether a file is whole.
// It returns the one numbered set that counts, with the names of its files
// that are missing. Without a numbered set it returns model.safetensors, and
// without that file every file.
func chooseShards(present []string) []string {
	type set struct {
		prefix string
		count  int
		files  int
	}
	sets := make(map[string]*set)
	var order []*set
	for _, name := range present {
		prefix, count, ok := numberedSet(name)
		if !ok {
			continue
		}
		key := setName(prefix, 0, count)
		s := sets[key]
		if s == nil {
			s = &set{prefix: prefix, count: count}
			sets[key], order = s, append(order, s)
		}
		s.files++
	}
	if len(order) == 0 {
		if slices.Contains(present, standardWeightsName) {
			return []string{standardWeightsName}
		}
		return present
	}
	// order is in the order of the names, so the first of two equal sets
	// stays.
	best := order[0]
	for _, s := range order[1:] {
		standard, bestStandard := s.prefix == standardSetPrefix, best.prefix == standardSetPrefix
		if (standard && !bestStandard) || (standard == bestStandard && s.files > best.files) {
			best = s
		}
	}
	shards := make([]string, best.count)
	for n := range shards {
		shards[n] = setName(best.prefix, n+1, best.count)
	}
	return shards
}

// setName returns the name of file no of a numbered set of count files.
func setName(prefix string, no, count int) string {
	return fmt.Sprintf("%s-%05d-of-%05d%s", prefix, no, count, weightsExt)
}

// numberedSet reports whether name is a file of a numbered set, such as
// model-00002-of-00004.safetensors. It returns the name before the numbers
// and the number of files of the set.
func numberedSet(name string) (prefix string, count int, ok bool) {
	const tail = len("-00001-of-00001")
	stem, found := strings.CutSuffix(name, weightsExt)
	if !found || len(stem) < tail {
		return "", 0, false
	}
	numbers := stem[len(stem)-tail:]
	no, okNo := fiveDigits(numbers[1:6])
	count, okCount := fiveDigits(numbers[10:])
	if numbers[0] != '-' || numbers[6:10] != "-of-" || !okNo || !okCount {
		return "", 0, false
	}
	if no < 1 || no > count || count > maxShards {
		return "", 0, false
	}
	return stem[:len(stem)-tail], count, true
}

// fiveDigits returns the number that the five digits of s write.
func fiveDigits(s string) (int, bool) {
	n := 0
	for _, c := range []byte(s) {
		if !isDigit(c) {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
