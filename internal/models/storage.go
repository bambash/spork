// Package models measures and deletes the models of the model folders, and
// keeps the record of the last use of each model. The format readers of the
// model files are its subpackages basaltpack, checkpoint and gguf.
//
// A measure (SizeMeter) reads folder entries and sizes only. It opens no
// file and never follows a link or another reparse point.
//
// A delete has two steps. PlanDelete lists every path of a model and checks
// each one. Delete removes the paths of a plan. Both work through an os.Root
// of the managed folder, so no path leads out of it, and both refuse a link
// and every other reparse point instead of following it. The caller takes
// the managed folder from the config at each call, never from a request.
//
// A model that lies in the folder of a download that Spork made goes with
// the whole download: the files that the download owns, and the folder when
// it holds nothing else. The caller reads the names that the download owns
// from the record of the download and passes them as Unit.Download.
package models

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

const (
	// MaxDeleteEntries is the most files and folders that one delete lists.
	MaxDeleteEntries = 10000
	// MaxStayEntries is the most paths that a plan lists as staying in the
	// folder of a download.
	MaxStayEntries = 50
	// removeAttempts is the number of tries to remove one path. A program
	// that has just stopped can hold its files for a moment.
	removeAttempts = 4
	// firstRemoveWait is the wait after the first failed try. Each later
	// wait is twice the one before, so one path waits 0.7 seconds at most.
	firstRemoveWait = 100 * time.Millisecond
	// deleteBudget is the most time that the waits of one Delete add up to.
	// Delete runs under the service's lock, so a file that stays held is
	// left to the user after this, rather than holding the daemon longer.
	deleteBudget = 15 * time.Second
)

// errNotPlain says that a path is a link, a junction or another kind of
// reparse point: anything but a regular file or a plain folder.
var errNotPlain = errors.New("the path is not a plain file or folder")

// errNotWhole says that a model does not fit the plan of a whole download.
// PlanDelete then plans the model's own files.
var errNotWhole = errors.New("the model is not a whole download")

// Unit is what the library knows of the files of one model.
type Unit struct {
	// Dir is the folder of a model that is a folder, such as a safetensors
	// checkpoint. The delete removes the folder and everything in it. It is
	// empty for a model that is a set of files.
	Dir string
	// Files are the files of a model that is a set of files: the model file
	// first, then the other files that the library ties to it. A file that
	// the library does not tie to the model stays, and so does the folder
	// that holds it. Files is not read when Dir is set.
	Files []string
	// Download is the folder of the download that holds the model, or nil.
	// For a set of files the delete then removes the whole download; see
	// PlanDelete.
	Download *Download
}

// Download is the folder of a download that holds a model, as the caller
// read it from the record of the download. PlanDelete trusts it for names
// inside Dir only, and checks each path itself.
type Download struct {
	// Dir is the folder of the download. A whole-download plan needs it
	// directly inside the managed folder.
	Dir string
	// Owned are the paths inside Dir, with "/" between folders, that the
	// download owns. A path that does not exist is left out of the plan.
	Owned []string
}

// Entry is one path that a delete removes.
type Entry struct {
	// Path is the full path, for people. Delete does not read it.
	Path string
	// Folder says that the path is a folder.
	Folder bool
	// Size is the size of a file in bytes, and 0 for a folder.
	Size int64
	// ModTime is the time of the last change of the path.
	ModTime time.Time
	// rel is the path inside the managed folder. Delete removes this path.
	rel string
}

// Plan is the list of paths that one delete removes. Only PlanDelete makes
// a plan.
type Plan struct {
	// Root is the managed models folder, cleaned.
	Root string
	// Entries are the files and folders of the model, sorted by path.
	Entries []Entry
	// TotalBytes is the sum of the sizes of the files.
	TotalBytes int64
	// Download is the folder of the download that the plan removes, or ""
	// for a plan of the model's own files. The folder itself is a path of
	// the plan only when StayCount is 0.
	Download string
	// Owned says that the download's record names every file of the plan.
	// Only then may the delete take another model of the library with it.
	Owned bool
	// Stays are the paths in the folder of the download that the download
	// does not own, sorted, at most MaxStayEntries. The delete leaves them,
	// and the folders that hold them. Delete does not read them.
	Stays []string
	// StayCount is the number of paths that stay, also beyond the ones that
	// Stays lists.
	StayCount int
	// parents are the folders above the paths of the model, inside the
	// managed folder, deepest first. Delete removes each one that it leaves
	// empty.
	parents []string
}

// Error is a refusal or a partial failure of a delete. Code is a code of the
// API, such as apitypes.CodeModelPathLink.
type Error struct {
	// Code is stable and for programs.
	Code string
	// Message is for people.
	Message string
	// Remaining lists the paths that are still on the disk after a delete
	// that stopped part way. It is empty for a refusal.
	Remaining []string
	// Err is the cause, or nil. It goes to the log, not to the caller.
	Err error
}

// Error returns the message for people.
func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.Err }

// PlanDelete lists every path that the delete of a model removes. root is
// the managed models folder. u holds the paths that the library gives for
// the model. PlanDelete changes nothing.
//
// For a set of files with u.Download, it plans the whole download: each
// path that the download owns and that is a regular file, each folder on
// the way to such a path that holds nothing else, and the folder of the
// download when it holds nothing else. Every other path in the folder stays
// and is listed in Plan.Stays; PlanDelete does not open it. When the folder
// is not a plain folder directly inside root, when an owned name is not a
// local path, or when a file of the model is not in that plan, PlanDelete
// plans the model's own files instead. For a folder model whose folder is
// u.Download.Dir and sits directly inside root, the plan of the folder is
// the whole download already, and Plan.Download names it.
//
// It refuses with an *Error:
//   - CodeModelNotManaged: root is empty or not a full path, or the first
//     path of u is not inside root.
//   - CodeModelPathOutside: another path of u is not inside root, or a path
//     is root itself.
//   - CodeModelPathLink: a path, a path inside the folder of the model, or a
//     folder between root and a path, is not a plain file or folder.
//   - CodeModelNotFound: a path is gone, or has changed its kind.
//   - CodeModelDeleteTooLarge: the model has more than MaxDeleteEntries
//     files and folders.
func PlanDelete(root string, u Unit) (*Plan, error) {
	return planDelete(root, u, MaxDeleteEntries)
}

// planDelete is PlanDelete with a limit of entries. Tests lower the limit.
func planDelete(root string, u Unit, limit int) (*Plan, error) {
	if root == "" || !filepath.IsAbs(root) {
		return nil, noMainFolder()
	}
	root = filepath.Clean(root)
	if isVolumeRoot(root) {
		return nil, noMainFolder()
	}
	if u.Dir == "" && len(u.Files) == 0 {
		return nil, errors.New("plan the delete: the model has no files")
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("open the managed models folder: %w", err)
	}
	defer r.Close()

	if u.Download != nil && u.Dir == "" {
		plan, err := planDownload(r, root, u, limit)
		if !errors.Is(err, errNotWhole) {
			return plan, err
		}
	}
	plan, err := planFiles(r, root, u, limit)
	if err != nil {
		return nil, err
	}
	if u.Download != nil && u.Dir != "" {
		dir := filepath.Clean(u.Dir)
		if filepath.Clean(u.Download.Dir) == dir && filepath.Dir(dir) == root {
			plan.Download = dir
		}
	}
	return plan, nil
}

// planFiles plans the delete of the paths that the library gives for the
// model: its folder with everything in it, or its files.
func planFiles(r *os.Root, root string, u Unit, limit int) (*Plan, error) {
	paths, folder := u.Files, false
	if u.Dir != "" {
		paths, folder = []string{u.Dir}, true
	}
	p := &planner{root: r, plan: &Plan{Root: root}, seen: map[string]bool{}, limit: limit}
	parents := map[string]bool{}
	for i, path := range paths {
		rel, err := relInside(root, path, i == 0)
		if err != nil {
			return nil, err
		}
		if dir, err := checkChain(r, rel); err != nil {
			return nil, p.pathError(dir, err)
		}
		if err := p.addTop(rel, folder); err != nil {
			return nil, err
		}
		for _, dir := range folderChain(rel) {
			parents[dir] = true
		}
	}
	for dir := range parents {
		p.plan.parents = append(p.plan.parents, dir)
	}
	slices.SortFunc(p.plan.parents, func(a, b string) int {
		return cmp.Or(cmp.Compare(depth(b), depth(a)), strings.Compare(a, b))
	})
	slices.SortFunc(p.plan.Entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	return p.plan, nil
}

// planDownload plans the delete of the whole download that holds a model
// that is a set of files. It returns errNotWhole when the model does not
// fit such a plan; see PlanDelete.
func planDownload(r *os.Root, root string, u Unit, limit int) (*Plan, error) {
	dir, err := relInside(root, u.Download.Dir, true)
	if err != nil || strings.ContainsRune(dir, filepath.Separator) {
		return nil, errNotWhole
	}
	info, err := r.Lstat(dir)
	if err != nil || info.Mode().Type() != fs.ModeDir {
		return nil, errNotWhole
	}
	owned, way := map[string]bool{}, map[string]bool{}
	for _, name := range u.Download.Owned {
		local := filepath.FromSlash(name)
		rel := filepath.Join(dir, local)
		if !filepath.IsLocal(local) || rel == dir {
			return nil, errNotWhole
		}
		owned[rel] = true
		for up := filepath.Dir(rel); up != dir; up = filepath.Dir(up) {
			way[up] = true
		}
	}
	p := &planner{root: r, plan: &Plan{Root: root, Download: filepath.Join(root, dir), Stays: []string{}},
		seen: map[string]bool{}, limit: limit}
	clean, err := p.walkDownload(dir, owned, way)
	if err != nil {
		return nil, err
	}
	if clean {
		if err := p.add(dir, info); err != nil {
			return nil, err
		}
	}
	for i, path := range u.Files {
		rel, err := relInside(root, path, i == 0)
		if err != nil || !p.seen[rel] {
			return nil, errNotWhole
		}
	}
	slices.Sort(p.plan.Stays)
	slices.SortFunc(p.plan.Entries, func(a, b Entry) int { return strings.Compare(a.Path, b.Path) })
	p.plan.Owned = true
	return p.plan, nil
}

// noMainFolder is the refusal for a managed folder that is empty, relative
// or the root of a volume. Spork never deletes in such a folder.
func noMainFolder() *Error {
	return &Error{Code: apitypes.CodeModelNotManaged,
		Message: "No main models folder is set, so Spork deletes no model. Spork only reads the other model folders."}
}

// isVolumeRoot reports whether a cleaned path is the root of its volume, such
// as the top of a drive or "/". A delete there would reach every file of the
// volume.
func isVolumeRoot(root string) bool {
	return filepath.Dir(root) == root || root == filepath.VolumeName(root)+string(filepath.Separator)
}

// relInside returns the path inside root of a path that the library gives.
// first says that the path is the first path of the model, which tells
// whether the model is in the managed folder at all. filepath.Rel ignores
// case on Windows, as Windows does.
func relInside(root, path string, first bool) (string, error) {
	rel, err := filepath.Rel(root, filepath.Clean(path))
	switch {
	case err == nil && rel == ".":
		return "", &Error{Code: apitypes.CodeModelPathOutside,
			Message: "A path of this model is the main models folder itself. Spork never deletes that folder."}
	case err == nil && filepath.IsAbs(path) && filepath.IsLocal(rel):
		return rel, nil
	case first:
		return "", &Error{Code: apitypes.CodeModelNotManaged, Message: fmt.Sprintf(
			"Spork only reads this folder. It deletes models of the main models folder %s only.", root)}
	}
	return "", &Error{Code: apitypes.CodeModelPathOutside, Message: fmt.Sprintf(
		"The path %s of this model is outside the main models folder %s, so Spork deletes nothing.", path, root)}
}

// checkChain checks each folder between the root and rel, from the top. It
// returns the first folder that is not a plain folder, with errNotPlain, or
// with the error of Lstat, which wraps fs.ErrNotExist for a folder that is
// gone.
func checkChain(r *os.Root, rel string) (string, error) {
	for _, dir := range folderChain(rel) {
		info, err := r.Lstat(dir)
		if err != nil {
			return dir, err
		}
		if info.Mode().Type() != fs.ModeDir {
			return dir, errNotPlain
		}
	}
	return "", nil
}

// folderChain returns the folders above rel inside the root, from the top.
// rel is a local path, so the loop ends at ".".
func folderChain(rel string) []string {
	var out []string
	for dir := filepath.Dir(rel); dir != "."; dir = filepath.Dir(dir) {
		out = append(out, dir)
	}
	slices.Reverse(out)
	return out
}

// depth returns the number of folders above rel.
func depth(rel string) int { return strings.Count(rel, string(filepath.Separator)) }

// planner builds a plan through an os.Root of the managed folder.
type planner struct {
	root  *os.Root
	plan  *Plan
	seen  map[string]bool
	limit int
}

// pathError turns an error of a path into the answer of the plan: a path
// that is not plain is a refusal, and a path that is gone means that the
// list of models is old.
func (p *planner) pathError(rel string, err error) error {
	switch {
	case errors.Is(err, errNotPlain):
		return &Error{Code: apitypes.CodeModelPathLink, Message: fmt.Sprintf(
			"%s is a link or another kind of redirect, so Spork deletes nothing of this model. Spork never follows a link when it deletes.",
			filepath.Join(p.plan.Root, rel))}
	case errors.Is(err, fs.ErrNotExist):
		return &Error{Code: apitypes.CodeModelNotFound,
			Message: "A file of this model is gone since Spork read the list of models. Read the list again.", Err: err}
	}
	return fmt.Errorf("look at a path of the model: %w", err)
}

// addTop adds a path that the library gives, and everything inside it when
// it is the folder of the model.
func (p *planner) addTop(rel string, folder bool) error {
	info, err := p.root.Lstat(rel)
	if err != nil {
		return p.pathError(rel, err)
	}
	kind := info.Mode().Type()
	if kind != 0 && kind != fs.ModeDir {
		return p.pathError(rel, errNotPlain)
	}
	if (kind == fs.ModeDir) != folder {
		return &Error{Code: apitypes.CodeModelNotFound,
			Message: "The files of this model changed since Spork read the list of models. Read the list again."}
	}
	if err := p.add(rel, info); err != nil {
		return err
	}
	if folder {
		return p.walk(rel)
	}
	return nil
}

// add puts one plain path into the plan, once.
func (p *planner) add(rel string, info fs.FileInfo) error {
	if p.seen[rel] {
		return nil
	}
	if len(p.plan.Entries) >= p.limit {
		return &Error{Code: apitypes.CodeModelDeleteTooLarge, Message: fmt.Sprintf(
			"This model has more than %d files and folders, and Spork lists %d at most for one delete. Delete its files yourself.",
			p.limit, p.limit)}
	}
	p.seen[rel] = true
	e := Entry{Path: filepath.Join(p.plan.Root, rel), Folder: info.IsDir(), ModTime: info.ModTime(), rel: rel}
	if !e.Folder {
		e.Size = info.Size()
		p.plan.TotalBytes += e.Size
	}
	p.plan.Entries = append(p.plan.Entries, e)
	return nil
}

// walk adds everything inside a folder of the model. It reads each entry
// with Lstat and refuses one that is not a plain file or folder.
func (p *planner) walk(rel string) error {
	f, err := p.root.Open(rel)
	if err != nil {
		return fmt.Errorf("open a folder of the model: %w", err)
	}
	names, err := f.Readdirnames(p.limit + 1)
	f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read a folder of the model: %w", err)
	}
	slices.Sort(names)
	for _, name := range names {
		child := filepath.Join(rel, name)
		info, err := p.root.Lstat(child)
		if err != nil {
			return p.pathError(child, err)
		}
		switch info.Mode().Type() {
		case 0:
			if err := p.add(child, info); err != nil {
				return err
			}
		case fs.ModeDir:
			if err := p.add(child, info); err != nil {
				return err
			}
			if err := p.walk(child); err != nil {
				return err
			}
		default:
			return p.pathError(child, errNotPlain)
		}
	}
	return nil
}

// walkDownload adds the paths inside the folder rel of a download that the
// download owns: each regular file that it owns, and each folder on the way
// to an owned path that holds nothing else. It reports whether rel holds
// nothing else. Any other path stays and is not opened. An owned path that
// is a link or another reparse point is refused.
func (p *planner) walkDownload(rel string, owned, way map[string]bool) (bool, error) {
	f, err := p.root.Open(rel)
	if err != nil {
		return false, fmt.Errorf("open a folder of the download: %w", err)
	}
	names, err := f.Readdirnames(p.limit + 1)
	f.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read a folder of the download: %w", err)
	}
	slices.Sort(names)
	// A folder with more names than the limit may hold a name that was not
	// read, so it is never planned.
	clean := len(names) <= p.limit
	for _, name := range names {
		child := filepath.Join(rel, name)
		info, err := p.root.Lstat(child)
		if err != nil {
			return false, p.pathError(child, err)
		}
		kind := info.Mode().Type()
		switch {
		case owned[child] && kind == 0:
			if err := p.add(child, info); err != nil {
				return false, err
			}
		case owned[child] && kind != fs.ModeDir:
			return false, p.pathError(child, errNotPlain)
		case way[child] && kind == fs.ModeDir:
			sub, err := p.walkDownload(child, owned, way)
			if err != nil {
				return false, err
			}
			if !sub {
				clean = false
				continue
			}
			if err := p.add(child, info); err != nil {
				return false, err
			}
		default:
			clean = false
			p.stay(child)
		}
	}
	return clean, nil
}

// stay records a path in the folder of a download that the delete leaves.
func (p *planner) stay(rel string) {
	p.plan.StayCount++
	if len(p.plan.Stays) < MaxStayEntries {
		p.plan.Stays = append(p.plan.Stays, filepath.Join(p.plan.Root, rel))
	}
}

// Holds reports whether path is a path of the plan, or lies inside a folder
// of the plan. The check compares path components, as Delete does.
func (p *Plan) Holds(path string) bool {
	if path == "" {
		return false
	}
	path = filepath.Clean(path)
	for _, e := range p.Entries {
		rel, err := filepath.Rel(e.Path, path)
		if err != nil {
			continue
		}
		if rel == "." || (e.Folder && filepath.IsLocal(rel)) {
			return true
		}
	}
	return false
}

// Digest returns a hash of the plan: the root, and the paths in order with
// the kind, the size and the time of each. Two plans of the same model have
// the same digest only when no path was added, removed or changed between
// them.
func (p *Plan) Digest() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", p.Root)
	for _, e := range p.Entries {
		fmt.Fprintf(h, "%s\x00%t\x00%d\x00%d\n", e.Path, e.Folder, e.Size, e.ModTime.UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Touches reports whether the folder dir is a path of the plan, lies inside
// a folder of the plan, or holds a path of the plan. A download into such a
// folder blocks the delete.
func (p *Plan) Touches(dir string) bool {
	if dir == "" {
		return false
	}
	dir = filepath.Clean(dir)
	for _, e := range p.Entries {
		if contains(dir, e.Path) || (e.Folder && contains(e.Path, dir)) {
			return true
		}
	}
	return false
}

// contains reports whether path is folder or lies inside it.
func contains(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// DeleteOptions holds the calls of Delete. The zero value is the real
// system. Tests replace the calls.
type DeleteOptions struct {
	// Remove removes one path inside the root. Nil means (*os.Root).Remove.
	Remove func(root *os.Root, rel string) error
	// Sleep waits between two tries of a remove. Nil means a timer that ctx
	// ends.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Result is what a delete removed.
type Result struct {
	// Deleted are the paths that are gone, in the order of the delete.
	Deleted []string
	// Remaining are the paths that are still on the disk.
	Remaining []string
	// FreedBytes is the size of the files that Delete removed.
	FreedBytes int64
}

// Delete removes the paths of a plan: the files first, then the folders,
// deepest first. Then it removes each folder above the model that it left
// empty, up to the managed folder and never that folder.
//
// Delete removes only the paths inside the managed folder that PlanDelete
// recorded, through an os.Root of that folder; Entry.Path is not read.
// Before each remove it checks the path and every folder above it again,
// and leaves a path that has become a link or changed its kind. A remove
// that fails is tried four times, with a short wait between tries. A path
// that is already gone counts as deleted.
//
// When a path is left, Delete goes on with the others and returns an *Error
// with the code CodeModelDeleteIncomplete that lists the paths still on the
// disk. The paths that it removed stay removed. Nothing is retried later.
func Delete(ctx context.Context, p *Plan, opts DeleteOptions) (Result, error) {
	remove := opts.Remove
	if remove == nil {
		remove = func(r *os.Root, rel string) error { return r.Remove(rel) }
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = sleepContext
	}
	r, err := os.OpenRoot(p.Root)
	if err != nil {
		return Result{}, fmt.Errorf("open the managed models folder: %w", err)
	}
	defer r.Close()

	res := Result{Deleted: []string{}, Remaining: []string{}}
	var cause error
	var waited time.Duration
	for _, e := range deleteOrder(p.Entries) {
		err := removeEntry(ctx, r, e, remove, sleep, &waited)
		switch {
		case err == nil:
			res.Deleted = append(res.Deleted, e.Path)
			res.FreedBytes += e.Size
		case errors.Is(err, fs.ErrNotExist):
			res.Deleted = append(res.Deleted, e.Path)
		default:
			res.Remaining = append(res.Remaining, e.Path)
			if cause == nil {
				cause = err
			}
		}
	}
	for _, dir := range p.parents {
		if _, err := checkChain(r, dir); err != nil {
			continue
		}
		if info, err := r.Lstat(dir); err != nil || info.Mode().Type() != fs.ModeDir {
			continue
		}
		// Remove refuses a folder that still holds something, such as a
		// file of another model.
		_ = r.Remove(dir)
	}
	if len(res.Remaining) > 0 {
		return res, &Error{Code: apitypes.CodeModelDeleteIncomplete, Message: fmt.Sprintf(
			"Spork deleted %d of the %d paths of this model, and %d are still on the disk. Another program may hold them. Close it, then delete what is left.",
			len(res.Deleted), len(p.Entries), len(res.Remaining)), Remaining: res.Remaining, Err: cause}
	}
	return res, nil
}

// deleteOrder returns the files first, then the folders, deepest first, so
// each folder is empty when its turn comes.
func deleteOrder(entries []Entry) []Entry {
	out := slices.Clone(entries)
	slices.SortStableFunc(out, func(a, b Entry) int {
		switch {
		case a.Folder != b.Folder && a.Folder:
			return 1
		case a.Folder != b.Folder:
			return -1
		case a.Folder:
			return cmp.Compare(depth(b.rel), depth(a.rel))
		}
		return 0
	})
	return out
}

// removeEntry checks one path again and removes it. The error wraps
// fs.ErrNotExist when the path is gone already. waited is the total of the
// waits of the delete so far; once a wait would pass deleteBudget, the path
// gets its one try and no wait.
func removeEntry(ctx context.Context, r *os.Root, e Entry, remove func(*os.Root, string) error,
	sleep func(context.Context, time.Duration) error, waited *time.Duration) error {
	if _, err := checkChain(r, e.rel); err != nil {
		return err
	}
	info, err := r.Lstat(e.rel)
	if err != nil {
		return err
	}
	want := fs.FileMode(0)
	if e.Folder {
		want = fs.ModeDir
	}
	if info.Mode().Type() != want {
		return errNotPlain
	}
	wait := firstRemoveWait
	for attempt := 1; ; attempt++ {
		err = remove(r, e.rel)
		if err == nil || errors.Is(err, fs.ErrNotExist) || attempt == removeAttempts {
			return err
		}
		if *waited+wait > deleteBudget {
			return err
		}
		if serr := sleep(ctx, wait); serr != nil {
			return err
		}
		*waited += wait
		wait *= 2
	}
}

// sleepContext waits for d, or until ctx ends.
func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
