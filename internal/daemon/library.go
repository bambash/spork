package daemon

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"spork/internal/engine"
	"spork/internal/fleet"
	"spork/internal/models/basaltpack"
)

const (
	// packExt is the file name extension of a Basalt pack.
	packExt = ".basalt"
	// maxScanEntries limits the folder entries that one scan looks at, over
	// all model folders and their subfolders.
	maxScanEntries = 10000
	// maxServedName is the longest served name that a pack file name gives.
	maxServedName = 64
	// maxTitle is the longest title, in characters, that a pack gives.
	maxTitle = 120
	// idHashDigits is the number of hex digits of the path hash in a model ID.
	idHashDigits = 8
	// limitProblem is the key of the problem of the entry cap in
	// packLibrary.problems. No folder has this name.
	limitProblem = "*"
)

// packLibrary lists the Basalt packs of the model folders. It satisfies
// fleet.ModelSource.
//
// It scans the folders at each List and each Resolve: a folder, and each of
// its direct subfolders, never deeper, and never through a link. A pack file
// is read again only when its size or its modification time has changed.
type packLibrary struct {
	dirs []string
	log  *slog.Logger
	// limit is the cap of folder entries for one scan. Tests lower it.
	limit int
	// read reads a pack. Tests count the calls.
	read func(ctx context.Context, path string) (*basaltpack.Info, error)

	// mu is held during a scan.
	mu sync.Mutex
	// files holds what the last scan read, by path.
	files map[string]packFile
	// problems holds the problem that the last scan logged, by folder, so
	// a problem is logged once and not at every list.
	problems map[string]string
}

// packFile is what a scan read from one pack file.
type packFile struct {
	size    int64
	modTime time.Time
	entry   fleet.ModelEntry
	// usable is false for a file that is no pack that can be served. The
	// scan reads it again only when its size or its time changes.
	usable bool
}

var _ fleet.ModelSource = (*packLibrary)(nil)

// newPackLibrary returns a library over the folders. The folders are read at
// each List and Resolve, not here.
func newPackLibrary(dirs []string, log *slog.Logger) *packLibrary {
	return &packLibrary{
		dirs:     cleanFolders(dirs),
		log:      log,
		limit:    maxScanEntries,
		read:     basaltpack.Read,
		files:    make(map[string]packFile),
		problems: make(map[string]string),
	}
}

// List returns the packs of the model folders, in the order to show them.
func (l *packLibrary) List(ctx context.Context) ([]fleet.ModelEntry, error) {
	s, err := l.scan(ctx)
	if err != nil {
		return nil, err
	}
	return s.List(ctx)
}

// Resolve returns the pack with the given ID. For an ID that no pack has, the
// error wraps fleet.ErrModelNotFound.
func (l *packLibrary) Resolve(ctx context.Context, id string) (fleet.ModelEntry, error) {
	s, err := l.scan(ctx)
	if err != nil {
		return fleet.ModelEntry{}, err
	}
	return s.Resolve(ctx, id)
}

// scan reads the model folders and returns the packs that it found.
func (l *packLibrary) scan(ctx context.Context) (*fleet.StaticModels, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	budget := l.limit
	limitHit := false
	problems := map[string]string{}
	var paths []string
	for _, root := range l.dirs {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("scan the model folders: %w", err)
		}
		files, subdirs, full, err := readFolder(root, &budget)
		limitHit = limitHit || full
		if err != nil {
			problems[root] = err.Error()
			continue
		}
		paths = append(paths, files...)
		for _, sub := range subdirs {
			files, _, full, err := readFolder(sub, &budget)
			limitHit = limitHit || full
			if err != nil {
				problems[sub] = err.Error()
				continue
			}
			paths = append(paths, files...)
		}
	}
	if limitHit {
		problems[limitProblem] = fmt.Sprintf("the model folders hold more than %d entries, and one scan looks at %d", l.limit, l.limit)
	}
	l.report(ctx, problems)

	seen := make(map[string]packFile, len(paths))
	var entries []fleet.ModelEntry
	ids := map[string]string{} // ID to path
	for _, p := range paths {
		if _, dup := seen[p]; dup {
			continue // a folder that is a root and a subfolder of another root
		}
		pf, ok, err := l.readPack(ctx, p)
		if err != nil {
			return nil, fmt.Errorf("scan the model folders: %w", err)
		}
		if !ok {
			continue // the file vanished between the listing and the stat
		}
		seen[p] = pf
		if !pf.usable {
			continue
		}
		if other, taken := ids[pf.entry.Ref.ID]; taken {
			l.log.WarnContext(ctx, "two pack files have the same model ID, so the second is left out",
				"id", pf.entry.Ref.ID, "file", p, "other", other)
			continue
		}
		ids[pf.entry.Ref.ID] = p
		entries = append(entries, pf.entry)
	}
	// This drops what is gone, so the cache never grows past one scan.
	l.files = seen

	slices.SortFunc(entries, func(a, b fleet.ModelEntry) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), strings.Compare(a.Ref.ID, b.Ref.ID))
	})
	s, err := fleet.NewStaticModels(entries)
	if err != nil {
		return nil, fmt.Errorf("scan the model folders: %w", err)
	}
	return s, nil
}

// readFolder lists one folder. It returns the pack files and the subfolders,
// sorted by name, and skips every other entry: a link, a device or another
// file. budget counts the entries that may still be read; it is reduced by
// the entries that this call reads. full is true when the budget ran out.
func readFolder(dir string, budget *int) (packs, subdirs []string, full bool, err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, nil, false, fmt.Errorf("open the model folder: %w", err)
	}
	defer f.Close()
	if *budget <= 0 {
		return nil, nil, true, nil
	}
	want := *budget
	entries, err := f.ReadDir(want)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, false, fmt.Errorf("read the model folder: %w", err)
	}
	*budget -= len(entries)
	full = len(entries) == want
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		switch {
		case e.Type() == fs.ModeDir:
			subdirs = append(subdirs, path)
		case e.Type() == 0 && strings.EqualFold(filepath.Ext(e.Name()), packExt):
			packs = append(packs, path)
		}
	}
	return packs, subdirs, full, nil
}

// report logs the problems of a scan that are new, and the folders that have
// become readable again. A problem that stays is logged once.
func (l *packLibrary) report(ctx context.Context, problems map[string]string) {
	for _, key := range sortedKeys(problems) {
		if l.problems[key] == problems[key] {
			continue
		}
		if key == limitProblem {
			l.log.WarnContext(ctx, "the model folders hold more entries than one scan looks at, so some packs may be missing", "limit", l.limit)
			continue
		}
		l.log.WarnContext(ctx, "a model folder cannot be read", "folder", key, "error", problems[key])
	}
	for _, key := range sortedKeys(l.problems) {
		if _, still := problems[key]; still || key == limitProblem {
			continue
		}
		l.log.InfoContext(ctx, "a model folder can be read again", "folder", key)
	}
	l.problems = problems
}

// sortedKeys returns the keys of m in order.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// readPack returns what the scan knows about one file. It reads the file only
// when it is new or its size or time changed. ok is false when the file is
// not a regular file now. The error is only a context error.
func (l *packLibrary) readPack(ctx context.Context, path string) (pf packFile, ok bool, err error) {
	st, statErr := os.Lstat(path)
	if statErr != nil {
		l.log.DebugContext(ctx, "a pack file cannot be stat'ed, so it is skipped", "file", path, "error", statErr)
		return packFile{}, false, nil
	}
	if !st.Mode().IsRegular() {
		return packFile{}, false, nil
	}
	if prev, known := l.files[path]; known && prev.size == st.Size() && prev.modTime.Equal(st.ModTime()) {
		return prev, true, nil
	}
	pf = packFile{size: st.Size(), modTime: st.ModTime()}
	info, readErr := l.read(ctx, path)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return packFile{}, false, ctxErr
	}
	switch {
	case errors.Is(readErr, basaltpack.ErrNotFirstPart):
		l.log.DebugContext(ctx, "a later part of a pack is not a model of its own", "file", path)
	case readErr != nil:
		l.log.WarnContext(ctx, "a pack file cannot be read, so it is left out", "file", path, "error", readErr)
	case !info.Complete():
		l.log.WarnContext(ctx, "a part of a pack is missing or has the wrong size, so the pack is left out", "file", path)
	default:
		pf.entry = packEntry(path, info)
		pf.usable = true
	}
	return pf, true, nil
}

// packEntry returns the model that a pack file gives: its ID, its served name
// and the title that people read.
func packEntry(path string, info *basaltpack.Info) fleet.ModelEntry {
	stem := packStem(filepath.Base(path), len(info.Parts))
	name := servedName(stem)
	title := stem
	if info.Meta != nil {
		if t := cleanTitle(info.Meta.Name); t != "" {
			title = t
		}
	}
	if info.Quant != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(info.Quant)) {
		title += " " + info.Quant
	}
	contextLength := 0
	if info.Meta != nil && info.Meta.ContextLength > 0 && info.Meta.ContextLength <= math.MaxInt32 {
		contextLength = int(info.Meta.ContextLength)
	}
	return fleet.ModelEntry{
		Engine: engine.Basalt,
		Ref: engine.ModelRef{
			ID:            modelID(name, path),
			Name:          name,
			Format:        engine.FormatBasaltPack,
			Path:          path,
			ContextLength: contextLength,
			Vision:        info.HasVision,
		},
		Title:     title,
		SizeBytes: info.DiskBytes,
	}
}

// packStem returns the file name without its extension. For a pack of more
// than one part it also drops the "-01" of the first part, so every part gives
// the same stem.
func packStem(name string, parts int) string {
	stem := name[:len(name)-len(filepath.Ext(name))]
	if parts > 1 {
		stem = strings.TrimSuffix(stem, "-01")
	}
	return stem
}

// servedName returns the name that a client sends for a stem. The name is
// lower case, and holds only letters, digits and dots, with single dashes
// between runs of other characters.
func servedName(stem string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(stem) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-.")
	if len(s) > maxServedName {
		s = strings.TrimRight(s[:maxServedName], "-.")
	}
	if s == "" {
		s = "pack"
	}
	return s
}

// modelID returns the ID of a pack. It is stable across restarts, and it
// differs for two packs of the same name in two folders.
func modelID(name, path string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return "basalt-" + name + "-" + hex.EncodeToString(sum[:])[:idHashDigits]
}

// cleanTitle returns s with control and format characters replaced by
// blanks, runs of blanks made into one, and at most maxTitle characters.
func cleanTitle(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > maxTitle {
		s = string(rs[:maxTitle])
	}
	return s
}
