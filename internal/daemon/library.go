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
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/fit"
	"github.com/bambash/spork/internal/fleet"
	"github.com/bambash/spork/internal/models/basaltpack"
	"github.com/bambash/spork/internal/models/checkpoint"
	"github.com/bambash/spork/internal/models/gguf"
	"github.com/bambash/spork/internal/winsys"
)

const (
	// packExt is the file name extension of a Basalt pack.
	packExt = ".basalt"
	// ggufExt is the file name extension of a GGUF file.
	ggufExt = ".gguf"
	// maxScanEntries limits the folder entries that one scan looks at, over
	// all model folders and their subfolders.
	maxScanEntries = 10000
	// maxServedName is the longest served name that a file or folder name
	// gives.
	maxServedName = 64
	// maxTitle is the longest title, in characters, that a model gives.
	maxTitle = 120
	// idHashDigits is the number of hex digits of the path hash in a model ID.
	idHashDigits = 8
	// limitProblem is the key of the problem of the entry cap in
	// modelLibrary.problems. No folder has this name.
	limitProblem = "*"
	// setLimitProblem is the key of the problem of the allowance of later-file
	// names of GGUF sets. No folder has this name.
	setLimitProblem = "**"
)

// modelLibrary lists the models of the model folders: Basalt packs, GGUF
// files and safetensors checkpoints. It satisfies fleet.ModelSource.
//
// The folders can change while the daemon runs: see setDirs.
//
// It scans the folders at each List and each Resolve, never through a link.
// A pack or a GGUF file is found in a model folder, in a direct subfolder,
// or in a subfolder of one, as in <publisher>/<repository>/<file>.gguf. A
// checkpoint is a folder, so a direct subfolder, or a subfolder of one, can
// be a checkpoint. A file or folder inside a checkpoint folder is part of
// that checkpoint and no model of its own. A model is read again only when
// its stamp has changed.
type modelLibrary struct {
	// dirs are the model folders, cleaned. turn guards them: setDirs changes
	// them while the daemon runs, and a scan reads them while it holds turn.
	dirs []string
	log  *slog.Logger
	// limit is the cap of folder entries for one scan. Tests lower it.
	limit int
	// The readers of the formats. Tests count the calls.
	readPack       func(ctx context.Context, path string) (*basaltpack.Info, error)
	readGGUF       func(ctx context.Context, path string) (*gguf.Info, error)
	readCheckpoint func(ctx context.Context, dir string) (*checkpoint.Info, error)
	// held asks whether a program has a file open for writing, and now gives
	// the time. Tests replace them.
	held func(path string) (bool, error)
	now  func() time.Time

	// turn is a lock of one slot: a scan holds it from its start to its end, and
	// setDirs takes it too. A caller that waits for it also stops when its own
	// context ends.
	turn chan struct{}
	// life is the context of the scans. It ends at close, not with a request, so
	// a scan goes on when the client that asked for it leaves (D1678-2). end
	// cancels it.
	life context.Context
	end  context.CancelFunc
	// files holds what the last scan read, by path.
	files map[string]record
	// unlisted holds the items of the model folders that the last scan left
	// out (D1575).
	unlisted []skipped
	// problems holds the problem that the last scan logged, by folder, so
	// a problem is logged once and not at every list.
	problems map[string]string
	// times holds where the time of the running scan goes. The scan that holds
	// turn writes it.
	times scanTimes
}

// candidate is a file or a folder that the scan may read as a model.
type candidate struct {
	path   string
	format engine.Format
}

// stamp is what the scan compares to tell that a model changed since the
// last read.
type stamp struct {
	size    int64
	modTime time.Time
	// digest is a hash of the name, size and time of every entry that a
	// folder stamp looks at. Two changes that keep the total size and the
	// latest time still change it. It is 0 for a file.
	digest uint64
}

// same reports whether two stamps are equal.
func (s stamp) same(o stamp) bool {
	return s.size == o.size && s.modTime.Equal(o.modTime) && s.digest == o.digest
}

// text returns the stamp as the text of fleet.ModelEntry.Stamp. Two stamps
// give the same text when they are the same.
func (s stamp) text() string {
	return fmt.Sprintf("%d:%d:%x", s.size, s.modTime.UnixNano(), s.digest)
}

// record is what a scan read from one file or one checkpoint folder.
type record struct {
	format engine.Format
	stamp  stamp
	entry  fleet.ModelEntry
	// usable is false for a file or folder that is no model that can be
	// served. The scan reads it again only when its stamp changes.
	usable bool
	// problem says why a broken model is left out, and detail holds the
	// error. Both are empty for a model that can be served and for a file
	// that is no model of its own. The scan logs a problem when it differs
	// from the problem of the read before.
	problem, detail string
	// attrs are more log attributes of the problem, such as the number of a
	// file and its sizes. The log-once rule does not compare them, so a file
	// that grows during a download is not logged at each scan.
	attrs []any
	// set holds the other files of a GGUF split set, as the read saw them.
	// The scan reads the first file again when one of them changes.
	set []setFile
	// others holds the later parts of a pack, as the read saw them. The scan
	// reads the first part again when one of them changes.
	others []setFile
	// reason says why the model is left out. It is empty for a model that is
	// listed and for a file that is no model of its own.
	reason apitypes.UnlistedReason
	// changing is true when a program writes a file of the model, or when a
	// file with a problem changed a moment ago. The scan reads such a model
	// again at each list.
	changing bool
	// partial is true when the scan ran out of its allowance of later-file
	// names before it could read or check the model. The model is left out
	// for this scan, and the scan reads it again at the next list.
	partial bool
}

// setFile is a later file of a GGUF split set, with the stamp that the read
// of the first file saw.
type setFile struct {
	path    string
	stamp   stamp
	present bool
}

// checkSet reports whether a later file of a GGUF split set changed since the
// read: it came, went, or has another size or time. It spends one unit of
// setBudget for each file that it stats. complete is false when the allowance
// ran out before every file was checked, and then the set must not be served
// from the cache.
func checkSet(set []setFile, setBudget *int) (changed, complete bool) {
	for _, f := range set {
		if *setBudget <= 0 {
			return false, false
		}
		*setBudget--
		st, ok := setFileStamp(f.path)
		if ok != f.present || (ok && !st.same(f.stamp)) {
			return true, true
		}
	}
	return false, true
}

var _ fleet.FullSource = (*modelLibrary)(nil)

// newModelLibrary returns a library over the folders. The folders are read
// at each List and Resolve, not here.
func newModelLibrary(dirs []string, log *slog.Logger) *modelLibrary {
	life, end := context.WithCancel(context.Background())
	return &modelLibrary{
		dirs:           cleanFolders(dirs),
		log:            log,
		limit:          maxScanEntries,
		readPack:       basaltpack.Read,
		readGGUF:       gguf.Read,
		readCheckpoint: checkpoint.Read,
		held:           winsys.HeldForWriting,
		now:            time.Now,
		turn:           make(chan struct{}, 1),
		life:           life,
		end:            end,
		files:          make(map[string]record),
		problems:       make(map[string]string),
	}
}

// setDirs makes the library scan the given folders from the next List or
// Resolve on. It waits for a scan that runs, so one scan reads one list of
// folders from its start to its end. The models of a folder that is no
// longer scanned leave the cache at the next scan. The logged problems
// start again, so a folder that is no longer scanned is not reported as
// readable again.
func (l *modelLibrary) setDirs(dirs []string) {
	l.turn <- struct{}{}
	defer func() { <-l.turn }()
	l.dirs = cleanFolders(dirs)
	l.problems = make(map[string]string)
}

// List returns the models that an engine can be given, in the order to show
// them. It leaves out the files of the kind fleet.KindOther. Every caller
// that starts, loads, fits or prepares a model uses it.
func (l *modelLibrary) List(ctx context.Context) ([]fleet.ModelEntry, error) {
	all, err := l.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(e fleet.ModelEntry) bool { return e.Kind.IsOther() }), nil
}

// ListAll returns every entry of the model folders, the files of the kind
// fleet.KindOther included, in the order to show them. Only the model list
// of the API, the delete and the disk-space view call it.
func (l *modelLibrary) ListAll(ctx context.Context) ([]fleet.ModelEntry, error) {
	s, err := l.scan(ctx)
	if err != nil {
		return nil, err
	}
	return s.models.List(ctx)
}

// Resolve returns the model with the given ID that an engine can be given.
// For an ID that no model has, and for a file of the kind fleet.KindOther,
// the error wraps fleet.ErrModelNotFound.
func (l *modelLibrary) Resolve(ctx context.Context, id string) (fleet.ModelEntry, error) {
	e, err := l.ResolveAny(ctx, id)
	if err != nil {
		return fleet.ModelEntry{}, err
	}
	if e.Kind.IsOther() {
		return fleet.ModelEntry{}, fmt.Errorf("resolve the model %q: %w", id, fleet.ErrModelNotFound)
	}
	return e, nil
}

// ResolveAny returns the entry with the given ID, the files of the kind
// fleet.KindOther included. For an ID that no entry has, the error wraps
// fleet.ErrModelNotFound. Only the delete calls it.
func (l *modelLibrary) ResolveAny(ctx context.Context, id string) (fleet.ModelEntry, error) {
	s, err := l.scan(ctx)
	if err != nil {
		return fleet.ModelEntry{}, err
	}
	return s.models.Resolve(ctx, id)
}

// scanTurn reads the model folders and returns what it found. The caller holds
// turn. began is the time the caller asked for the scan, and wait the time it
// waited for turn. ctx is the context of the library (see scan), so a client
// that leaves does not stop it.
func (l *modelLibrary) scanTurn(ctx context.Context, began time.Time, wait time.Duration) (scanned, error) {
	l.times = scanTimes{wait: wait}
	models, complete := 0, false
	// The deferred log runs before turn is given back, so it reads times that
	// no other scan writes.
	defer func() { l.logTimes(ctx, l.times, l.now().Sub(began), models, complete) }()

	budget := l.limit
	limitHit := false
	problems := map[string]string{}
	var found []candidate
	var links []skipped
	walkStart := l.now()
	for _, root := range l.dirs {
		if err := ctx.Err(); err != nil {
			l.times.walk = l.now().Sub(walkStart)
			return scanned{}, fmt.Errorf("scan the model folders: %w", err)
		}
		files, subdirs, lk, full, err := readFolder(root, 1, &budget)
		limitHit = limitHit || full
		if err != nil {
			problems[root] = err.Error()
			continue
		}
		found = append(found, files...)
		links = append(links, lk...)
		for _, sub := range subdirs {
			if isCheckpointCandidate(sub) {
				found = append(found, candidate{path: sub, format: engine.FormatSafetensors})
			}
			files, inner, lk, full, err := readFolder(sub, 2, &budget)
			limitHit = limitHit || full
			if err != nil {
				problems[sub] = err.Error()
				continue
			}
			found = append(found, files...)
			links = append(links, lk...)
			// A subfolder of a subfolder can be a checkpoint, and its model
			// files count, as in <publisher>/<repository>/<file>.gguf. Its
			// own subfolders are not read.
			for _, dir := range inner {
				if isCheckpointCandidate(dir) {
					found = append(found, candidate{path: dir, format: engine.FormatSafetensors})
				}
				files, _, lk, full, err := readFolder(dir, 3, &budget)
				limitHit = limitHit || full
				if err != nil {
					problems[dir] = err.Error()
					continue
				}
				found = append(found, files...)
				links = append(links, lk...)
			}
		}
	}
	l.times.walk = l.now().Sub(walkStart)
	// setBudget is the number of later-file names of GGUF split sets that this
	// scan may stat. It is separate from the walk's budget, so a folder with
	// more entries than the limit still serves the models that the walk
	// looked at. A scan stats at most the limit of these names, plus up to
	// 1,023 more: the names of the last read that goes past zero. The reads
	// wait while it is negative.
	setBudget := l.limit
	setLimitHit := false
	seen := make(map[string]record, len(found))
	var usable []candidate
	writerWait := maxWriterWait
	for _, c := range found {
		if _, dup := seen[c.path]; dup {
			continue // a folder that is a root and a subfolder of another root
		}
		rec, ok, err := l.readOne(ctx, c, &setBudget, &writerWait)
		if err != nil {
			return scanned{}, fmt.Errorf("scan the model folders: %w", err)
		}
		if !ok {
			continue // the file or folder vanished between the listing and the stat
		}
		setLimitHit = setLimitHit || rec.partial
		seen[c.path] = rec
		if rec.usable {
			usable = append(usable, c)
		}
	}
	if limitHit {
		problems[limitProblem] = fmt.Sprintf("the model folders hold more than %d entries, and one scan looks at %d", l.limit, l.limit)
	}
	if setLimitHit {
		problems[setLimitProblem] = fmt.Sprintf("the GGUF split sets in the model folders name more than %d other files, and one scan checks %d", l.limit, l.limit)
	}
	l.report(ctx, problems)
	checkpoints := checkpointFolders(usable)
	l.unlisted = unlistedOf(links, seen, checkpoints, l.dirs)
	for _, it := range l.unlisted {
		if it.reason == apitypes.UnlistedLink || it.reason == apitypes.UnlistedRedirect {
			l.log.DebugContext(ctx, "a link or a junction in a model folder is left out, and Spork does not follow it",
				"path", it.path, "reason", string(it.reason))
		}
	}
	var entries []fleet.ModelEntry
	ids := map[string]string{} // ID to path
	for _, c := range usable {
		if insideAny(c.path, checkpoints) {
			l.log.DebugContext(ctx, "a model file or folder inside a checkpoint folder is part of that checkpoint, so it is left out", "path", c.path)
			continue
		}
		rec := seen[c.path]
		if other, taken := ids[rec.entry.Ref.ID]; taken {
			l.log.WarnContext(ctx, "two models have the same model ID, so the second is left out",
				"id", rec.entry.Ref.ID, "path", c.path, "other", other)
			continue
		}
		ids[rec.entry.Ref.ID] = c.path
		entry := rec.entry
		entry.Stamp = rec.stamp.text()
		entries = append(entries, entry)
	}
	models = len(entries)
	// This drops what is gone, so the cache never grows past one scan.
	l.files = seen

	slices.SortFunc(entries, func(a, b fleet.ModelEntry) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), strings.Compare(a.Ref.ID, b.Ref.ID))
	})
	s, err := fleet.NewStaticModels(entries)
	if err != nil {
		return scanned{}, fmt.Errorf("scan the model folders: %w", err)
	}
	complete = true
	return scanned{models: s, unlisted: slices.Clone(l.unlisted), dirs: slices.Clone(l.dirs)}, nil
}

// skipped is an item of a model folder that the scan leaves out and names
// (D1575): a link, a junction, or a file or folder that a reader rejects.
type skipped struct {
	path   string
	reason apitypes.UnlistedReason
}

// readFolder lists one folder. level is the depth of the entries that it
// reads below the model folder: 1 for the entries of a model folder, 2 for
// those of its subfolders, and 3 for those of a subfolder of one. It returns
// the model files and the subfolders, sorted by name, and the links and the
// junctions that the list names (see namesLink). It skips every other entry:
// a device, a pipe, a socket or a file of another kind. budget counts the
// entries that may still be read; it is reduced by the entries that this call
// reads. full is true when the budget ran out.
func readFolder(dir string, level int, budget *int) (files []candidate, subdirs []string, links []skipped, full bool, err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("open the model folder: %w", err)
	}
	defer f.Close()
	if *budget <= 0 {
		return nil, nil, nil, true, nil
	}
	want := *budget
	entries, err := f.ReadDir(want)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, nil, false, fmt.Errorf("read the model folder: %w", err)
	}
	*budget -= len(entries)
	full = len(entries) == want
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		typ := e.Type()
		switch {
		case typ&fs.ModeSymlink != 0:
			// The type comes from ReadDir alone. The scan never stats a link,
			// so a link to a share that is gone holds nothing up.
			if namesLink(e.Name(), level) {
				links = append(links, skipped{path: path, reason: apitypes.UnlistedLink})
			}
		case typ&fs.ModeIrregular != 0:
			// A junction on Windows, and a file or folder of a cloud drive.
			if namesLink(e.Name(), level) {
				links = append(links, skipped{path: path, reason: apitypes.UnlistedRedirect})
			}
		case typ == fs.ModeDir:
			subdirs = append(subdirs, path)
		case typ == 0:
			if format := fileFormat(e.Name()); format != "" {
				files = append(files, candidate{path: path, format: format})
			}
		}
	}
	return files, subdirs, links, full, nil
}

// companionExts are the endings of the files that sit beside a model and that
// the scan never lists by itself. A link with one of these names is not named.
var companionExts = []string{".json", ".jinja", ".md", ".txt", ".safetensors", ".part"}

// namesLink reports whether the list names a link, or a junction, that has
// this name at this level (see readFolder). A model file is always named. At
// levels 1 and 2 a folder would be read, so any other name can be a linked
// folder and is named too, except a hidden name and a companion file. At level
// 3 a folder is not read, so only a model file is named.
func namesLink(name string, level int) bool {
	if fileFormat(name) != "" {
		return true
	}
	if level > 2 || strings.HasPrefix(name, ".") {
		return false
	}
	lower := strings.ToLower(name)
	for _, ext := range companionExts {
		if strings.HasSuffix(lower, ext) {
			return false
		}
	}
	return true
}

// pathKey returns the form of a path that compares equal paths: lower case on
// Windows, where the file system ignores case.
func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// unlistedOf returns the items that the list leaves out and names, once for
// each path, the models that come first, then by path. A link that is a later
// part or a later file of a usable model is left out: the reader follows it,
// and the model is listed. So is a link inside a usable checkpoint. A record
// with a reason is named, except one inside a usable checkpoint, and except
// a later part or a later file that another record holds: that part is named
// once, by the record that holds it. Nothing below a folder whose name starts
// with "." is named.
func unlistedOf(links []skipped, seen map[string]record, checkpoints, dirs []string) []skipped {
	laterOfUsable := map[string]bool{}
	heldLater := map[string]bool{}
	for _, rec := range seen {
		for _, f := range slices.Concat(rec.others, rec.set) {
			heldLater[pathKey(f.path)] = true
			if rec.usable {
				laterOfUsable[pathKey(f.path)] = true
			}
		}
	}
	var out []skipped
	have := map[string]bool{}
	add := func(it skipped) {
		key := pathKey(it.path)
		if have[key] || insideAny(it.path, checkpoints) || inHiddenFolder(it.path, dirs) {
			return
		}
		have[key] = true
		out = append(out, it)
	}
	for _, it := range links {
		if !laterOfUsable[pathKey(it.path)] {
			add(it)
		}
	}
	for path, rec := range seen {
		if rec.reason == "" || heldLater[pathKey(path)] {
			continue
		}
		add(skipped{path: path, reason: rec.reason})
	}
	slices.SortFunc(out, func(a, b skipped) int {
		ma, mb := fileFormat(filepath.Base(a.path)) != "", fileFormat(filepath.Base(b.path)) != ""
		if ma != mb {
			if ma {
				return -1
			}
			return 1
		}
		return strings.Compare(a.path, b.path)
	})
	return out
}

// inHiddenFolder reports whether an entry lies below a folder whose name starts
// with "." inside one of the model folders.
func inHiddenFolder(path string, dirs []string) bool {
	i := folderIndex(path, dirs)
	if i < 0 {
		return false
	}
	rel, err := filepath.Rel(dirs[i], path)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, p := range parts[:len(parts)-1] {
		if strings.HasPrefix(p, ".") {
			return true
		}
	}
	return false
}

// Unlisted scans the model folders, as a list does, and returns the items that
// the list leaves out, and the model folders that the scan read. A file is read
// again only when its size or its time changed, so a call costs a walk of the
// folders and a stat for each model. The returned slices are copies.
func (l *modelLibrary) Unlisted(ctx context.Context) (items []skipped, dirs []string, err error) {
	s, err := l.scan(ctx)
	if err != nil {
		return nil, nil, err
	}
	return s.unlisted, s.dirs, nil
}

// fileFormat returns the format that the extension of a file name names, or
// an empty format for a file that is no model.
func fileFormat(name string) engine.Format {
	ext := filepath.Ext(name)
	switch {
	case strings.EqualFold(ext, packExt):
		return engine.FormatBasaltPack
	case strings.EqualFold(ext, ggufExt):
		return engine.FormatGGUF
	}
	return ""
}

// report logs the problems of a scan that are new, and the folders that have
// become readable again. A problem that stays is logged once.
func (l *modelLibrary) report(ctx context.Context, problems map[string]string) {
	for _, key := range sortedKeys(problems) {
		if l.problems[key] == problems[key] {
			continue
		}
		if key == limitProblem {
			l.log.WarnContext(ctx, "the model folders hold more entries than one scan looks at, so some models may be missing", "limit", l.limit)
			continue
		}
		if key == setLimitProblem {
			l.log.WarnContext(ctx, problems[key])
			continue
		}
		l.log.WarnContext(ctx, "a model folder cannot be read", "folder", key, "error", problems[key])
	}
	for _, key := range sortedKeys(l.problems) {
		if _, still := problems[key]; still || key == limitProblem || key == setLimitProblem {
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

// readOne returns what the scan knows about one candidate. It reads the
// candidate only when it is new, when its stamp or its format changed, or
// when a file of its GGUF split set changed, and it logs a problem that
// differs from the problem of the read before. setBudget is the scan's
// allowance of later-file names of GGUF sets. ok is false when the path is no
// longer what the scan found. The error is only a context error.
func (l *modelLibrary) readOne(ctx context.Context, c candidate, setBudget *int, writerWait *time.Duration) (record, bool, error) {
	stampStart := l.now()
	st, ok := stampOf(c)
	l.times.stamp += l.now().Sub(stampStart)
	if !ok {
		l.log.DebugContext(ctx, "a model file or folder is gone or has changed its kind, so it is skipped", "path", c.path)
		return record{}, false, nil
	}
	prev, known := l.files[c.path]
	if known && prev.format == c.format && prev.stamp.same(st) && !prev.partial && !prev.changing {
		laterStart := l.now()
		changed, complete := checkSet(slices.Concat(prev.others, prev.set), setBudget)
		l.times.later += l.now().Sub(laterStart)
		switch {
		case !changed && complete:
			l.times.reused++
			return prev, true, nil
		case !changed:
			// The allowance ran out before every later file was checked.
			return record{format: c.format, stamp: st, partial: true}, true, nil
		}
	}
	var rec record
	if c.format != engine.FormatSafetensors && l.stillWritten(ctx, c.path, writerWait) {
		// A program writes the file, so the reader does not run on a part
		// of it: the scan asks again at the next list.
		rec = record{reason: apitypes.UnlistedChanging, changing: true}
	} else {
		readStart := l.now()
		switch c.format {
		case engine.FormatBasaltPack:
			rec = l.packRecord(ctx, c.path)
		case engine.FormatGGUF:
			rec = l.ggufRecord(ctx, c.path, setBudget)
		case engine.FormatSafetensors:
			rec = l.checkpointRecord(ctx, c.path)
		default:
			return record{}, false, nil
		}
		l.noteRead(c, rec, l.now().Sub(readStart))
	}
	if err := ctx.Err(); err != nil {
		return record{}, false, err
	}
	rec.format, rec.stamp = c.format, st
	rec = l.settle(ctx, rec, st, writerWait)
	if rec.changing {
		l.log.DebugContext(ctx, "a model file is still being written, so it is left out for now", "path", c.path)
		return rec, true, nil
	}
	if rec.problem != "" && (rec.problem != prev.problem || rec.detail != prev.detail) {
		args := []any{"path", c.path}
		args = append(args, rec.attrs...)
		if rec.detail != "" {
			args = append(args, "error", rec.detail)
		}
		l.log.WarnContext(ctx, rec.problem, args...)
	}
	return rec, true, nil
}

// stampOf returns the stamp of a candidate. ok is false when the path is no
// longer what the scan found.
func stampOf(c candidate) (stamp, bool) {
	if c.format == engine.FormatSafetensors {
		return folderStamp(c.path)
	}
	return fileStamp(c.path)
}

// fileStamp returns the size and the time of a regular file. ok is false
// when the path is no regular file now. A link is no regular file.
func fileStamp(path string) (stamp, bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return stamp{}, false
	}
	return stamp{size: st.Size(), modTime: st.ModTime()}, true
}

// setFileStamp returns the size and the time of a file of a split set. It
// follows a link, as the GGUF reader does when it looks for the files of a
// set. ok is false when the path is no regular file.
func setFileStamp(path string) (stamp, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return stamp{}, false
	}
	return stamp{size: st.Size(), modTime: st.ModTime()}, true
}

// packRecord reads a pack file. A later part of a pack is no model of its
// own and is left out without a warning.
func (l *modelLibrary) packRecord(ctx context.Context, path string) record {
	info, err := l.readPack(ctx, path)
	switch {
	case ctx.Err() != nil:
		return record{}
	case errors.Is(err, basaltpack.ErrNotFirstPart):
		l.log.DebugContext(ctx, "a later part of a pack is not a model of its own", "file", path)
		return record{}
	case err != nil:
		return record{problem: "a pack file cannot be read, so it is left out", detail: err.Error(), reason: apitypes.UnlistedUnreadable}
	case !info.Complete():
		return record{problem: "a part of a pack is missing or has the wrong size, so the pack is left out",
			reason: apitypes.UnlistedIncomplete, others: packOthers(info)}
	}
	return record{entry: packEntry(path, info), usable: true, others: packOthers(info)}
}

// packOthers returns the later parts of a pack with the stamp that the read
// saw. A part that is not on disk has no stamp and is not present.
func packOthers(info *basaltpack.Info) []setFile {
	if len(info.Parts) < 2 {
		return nil
	}
	others := make([]setFile, 0, len(info.Parts)-1)
	for _, p := range info.Parts[1:] {
		if p.Path == "" {
			continue
		}
		st, ok := setFileStamp(p.Path)
		others = append(others, setFile{path: p.Path, stamp: st, present: ok})
	}
	return others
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
	if info.Meta != nil {
		contextLength = contextTokens(info.Meta.ContextLength)
	}
	return fleet.ModelEntry{
		Engine: engine.Basalt,
		Ref: engine.ModelRef{
			ID:            modelID(engine.FormatBasaltPack, name, path),
			Name:          name,
			Format:        engine.FormatBasaltPack,
			Path:          path,
			ContextLength: contextLength,
			Vision:        info.HasVision,
		},
		Title:        title,
		SizeBytes:    info.DiskBytes,
		Fit:          packFit(info),
		Architecture: packArchitecture(info),
	}
}

// packArchitecture returns the architecture that the pack states, or empty
// when the pack states none or one that the engine package refuses.
func packArchitecture(info *basaltpack.Info) string {
	if info.Meta == nil {
		return ""
	}
	return validArchitectureOf(info.Meta.Architecture)
}

// validArchitectureOf returns the name when engine.ValidArchitecture accepts
// it, and empty otherwise. A name that is refused never reaches a message.
func validArchitectureOf(name string) string {
	if engine.ValidArchitecture(name) {
		return name
	}
	return ""
}

// packFit returns the fit facts of a pack from the metadata that the pack
// reader kept. Without the meta section the geometry and the context stay
// zero, which is unknown.
func packFit(info *basaltpack.Info) fit.Model {
	m := fit.Model{
		Format:    string(engine.FormatBasaltPack),
		SizeBytes: info.DiskBytes,
		OnDisk:    true,
		Quant:     info.Quant,
	}
	if info.Meta != nil {
		m.ContextTokens = int64(contextTokens(info.Meta.ContextLength))
		m.Geometry = fit.GeometryFromGGUF(info.Meta.Architecture, info.Meta.KV)
	}
	return m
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

// contextTokens returns a context length in tokens that a reader gave, or 0
// when it is not known or does not fit in an int32.
func contextTokens(n int64) int {
	if n <= 0 || n > math.MaxInt32 {
		return 0
	}
	return int(n)
}

// servedName returns the served name of a pack for a stem. See servedNameOr.
func servedName(stem string) string { return servedNameOr(stem, "pack") }

// servedNameOr returns the name that a client sends for a stem, or fallback
// when the stem holds no letter or digit that the name can keep. The name is
// lower case, and holds only letters, digits and dots, with single dashes
// between runs of other characters.
func servedNameOr(stem, fallback string) string {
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
		s = fallback
	}
	return s
}

// modelID returns the ID of a model: the prefix of its format, its served
// name and a hash of its path. It is stable across restarts. It differs for
// two models of the same name in two places, and in two formats.
func modelID(format engine.Format, name, path string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return formatIDPrefix(format) + "-" + name + "-" + hex.EncodeToString(sum[:])[:idHashDigits]
}

// formatIDPrefix returns the first word of the IDs of a format.
func formatIDPrefix(format engine.Format) string {
	switch format {
	case engine.FormatBasaltPack:
		return "basalt"
	case engine.FormatGGUF:
		return "gguf"
	case engine.FormatSafetensors:
		return "safetensors"
	}
	return string(format)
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
