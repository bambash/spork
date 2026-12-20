package models

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// write makes a file with the content, and the folders above it.
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// exists reports whether something is at path. It does not follow a link.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// wantCode fails the test unless err is an *Error with the code.
func wantCode(t *testing.T, err error, code string) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error = %v, want the code %s", err, code)
	}
	return e
}

// symlinkOrSkip makes a symbolic link, or skips the test where the system
// refuses one: Windows needs Developer Mode or administrator rights.
func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links are not available: %v", err)
	}
}

// pathsOf returns the paths of a plan in order.
func pathsOf(p *Plan) []string {
	out := []string{}
	for _, e := range p.Entries {
		out = append(out, e.Path)
	}
	return out
}

// stepClock records the waits of a delete and returns at once.
type stepClock struct{ waits []time.Duration }

func (c *stepClock) sleep(_ context.Context, d time.Duration) error {
	c.waits = append(c.waits, d)
	return nil
}

func TestPlanDeleteRefusesAVolumeRoot(t *testing.T) {
	keep := filepath.Join(t.TempDir(), "keep.gguf")
	write(t, keep, "model")
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	_, err := PlanDelete(root, Unit{Files: []string{keep}})
	wantCode(t, err, apitypes.CodeModelNotManaged)
	if !exists(keep) {
		t.Error("a plan for a volume root removed a file")
	}
}

func TestPlanHoldsAPathOfTheFolderByComponents(t *testing.T) {
	root, _ := layout(t)
	dir := filepath.Join(root, "heron-7b")
	write(t, filepath.Join(dir, "model.safetensors"), "w")
	p, err := PlanDelete(root, Unit{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path string
		want bool
	}{
		{filepath.Join(dir, "model.safetensors"), true},
		{filepath.Join(dir, "other.gguf"), true},
		{dir, true},
		{dir + "-two", false},
		{filepath.Join(root, "tern-9b.gguf"), false},
		{"", false},
	}
	for _, tt := range tests {
		if got := p.Holds(tt.path); got != tt.want {
			t.Errorf("Holds(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestDeleteStopsRetriesAtTheBudget(t *testing.T) {
	root, _ := layout(t)
	var files []string
	for i := range 30 {
		f := filepath.Join(root, fmt.Sprintf("tern-9b-%02d.gguf", i))
		write(t, f, "x")
		files = append(files, f)
	}
	p, err := PlanDelete(root, Unit{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	clock := &stepClock{}
	tries := map[string]int{}
	remove := func(_ *os.Root, rel string) error {
		tries[rel]++
		return errors.New("the file is in use by another program")
	}
	res, err := Delete(t.Context(), p, DeleteOptions{Remove: remove, Sleep: clock.sleep})
	e := wantCode(t, err, apitypes.CodeModelDeleteIncomplete)
	var total time.Duration
	for _, w := range clock.waits {
		total += w
	}
	if total > deleteBudget {
		t.Errorf("the waits add up to %v, want at most %v", total, deleteBudget)
	}
	if len(e.Remaining) != len(files) || len(res.Remaining) != len(files) {
		t.Errorf("remaining = %d paths, want all %d", len(e.Remaining), len(files))
	}
	last := filepath.Base(files[len(files)-1])
	if tries[last] != 1 {
		t.Errorf("the last path had %d tries, want one try with no wait", tries[last])
	}
}

// layout returns a managed folder and a folder beside it under one
// temporary folder, so a path can lead from one to the other with "..".
func layout(t *testing.T) (root, other string) {
	t.Helper()
	base := t.TempDir()
	root, other = filepath.Join(base, "main"), filepath.Join(base, "more")
	for _, dir := range []string{root, other} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root, other
}

func TestPlanDeleteListsTheFilesOfAModel(t *testing.T) {
	root, _ := layout(t)
	first := filepath.Join(root, "heron", "heron-7b-00001-of-00002.gguf")
	second := filepath.Join(root, "heron", "heron-7b-00002-of-00002.gguf")
	write(t, first, "aaaa")
	write(t, second, "bb")
	write(t, filepath.Join(root, "heron", "notes.txt"), "n")

	p, err := PlanDelete(root, Unit{Files: []string{first, second, first}})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := pathsOf(p), []string{first, second}; !slices.Equal(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
	if p.TotalBytes != 6 || p.Root != root {
		t.Errorf("total = %d, root = %q, want 6 and %q", p.TotalBytes, p.Root, root)
	}
	if want := []string{"heron"}; !slices.Equal(p.parents, want) {
		t.Errorf("parents = %q, want %q", p.parents, want)
	}
}

func TestPlanDeleteListsAFolderWithEverythingInIt(t *testing.T) {
	root, _ := layout(t)
	dir := filepath.Join(root, "mapleworks", "heron-7b")
	write(t, filepath.Join(dir, "config.json"), "{}")
	write(t, filepath.Join(dir, "model.safetensors"), "wwww")
	write(t, filepath.Join(dir, "extra", "notes.md"), "n")
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	p, err := PlanDelete(root, Unit{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		dir,
		filepath.Join(dir, "config.json"),
		filepath.Join(dir, "empty"),
		filepath.Join(dir, "extra"),
		filepath.Join(dir, "extra", "notes.md"),
		filepath.Join(dir, "model.safetensors"),
	}
	slices.Sort(want)
	if got := pathsOf(p); !slices.Equal(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
	if p.TotalBytes != 7 {
		t.Errorf("total = %d, want 7", p.TotalBytes)
	}
	folders := 0
	for _, e := range p.Entries {
		if e.Folder {
			folders++
		}
	}
	if folders != 3 {
		t.Errorf("folders = %d, want 3", folders)
	}
}

func TestPlanDeleteRefusesAPathOutsideTheManagedFolder(t *testing.T) {
	root, other := layout(t)
	inside := filepath.Join(root, "tern-9b.gguf")
	outside := filepath.Join(other, "tern-9b.gguf")
	write(t, inside, "model")
	write(t, outside, "model")
	sep := string(filepath.Separator)
	dotDot := root + sep + ".." + sep + "more" + sep + "tern-9b.gguf"
	tests := []struct {
		name string
		root string
		unit Unit
		code string
	}{
		{"no main folder", "", Unit{Files: []string{inside}}, apitypes.CodeModelNotManaged},
		{"a relative main folder", "main", Unit{Files: []string{inside}}, apitypes.CodeModelNotManaged},
		{"a model of another folder", root, Unit{Files: []string{outside}}, apitypes.CodeModelNotManaged},
		{"a model that leads out with dot-dot", root, Unit{Files: []string{dotDot}}, apitypes.CodeModelNotManaged},
		{"a part in another folder", root, Unit{Files: []string{inside, outside}}, apitypes.CodeModelPathOutside},
		{"a part that leads out with dot-dot", root, Unit{Files: []string{inside, dotDot}}, apitypes.CodeModelPathOutside},
		{"a relative part", root, Unit{Files: []string{inside, "tern-9b.gguf"}}, apitypes.CodeModelPathOutside},
		{"the main folder itself", root, Unit{Dir: root}, apitypes.CodeModelPathOutside},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := PlanDelete(tt.root, tt.unit)
			wantCode(t, err, tt.code)
			if !exists(inside) || !exists(outside) {
				t.Error("a plan removed a file")
			}
		})
	}
}

func TestPlanDeleteRefusesALink(t *testing.T) {
	tests := []struct {
		name string
		// build makes the link under root and returns the unit of the model.
		build func(t *testing.T, root, other string) Unit
	}{
		{"the model file is a link", func(t *testing.T, root, other string) Unit {
			link := filepath.Join(root, "tern-9b.gguf")
			symlinkOrSkip(t, filepath.Join(other, "secret.gguf"), link)
			return Unit{Files: []string{link}}
		}},
		{"a folder above the model file is a link", func(t *testing.T, root, other string) Unit {
			symlinkOrSkip(t, filepath.Join(other, "inner"), filepath.Join(root, "mapleworks"))
			return Unit{Files: []string{filepath.Join(root, "mapleworks", "w.safetensors")}}
		}},
		{"the model folder is a link", func(t *testing.T, root, other string) Unit {
			link := filepath.Join(root, "heron-7b")
			symlinkOrSkip(t, filepath.Join(other, "inner"), link)
			return Unit{Dir: link}
		}},
		{"a file inside the model folder is a link", func(t *testing.T, root, other string) Unit {
			dir := filepath.Join(root, "heron-7b")
			write(t, filepath.Join(dir, "config.json"), "{}")
			symlinkOrSkip(t, filepath.Join(other, "secret.gguf"), filepath.Join(dir, "model.safetensors"))
			return Unit{Dir: dir}
		}},
		{"a folder inside the model folder is a link", func(t *testing.T, root, other string) Unit {
			dir := filepath.Join(root, "heron-7b")
			write(t, filepath.Join(dir, "config.json"), "{}")
			symlinkOrSkip(t, filepath.Join(other, "inner"), filepath.Join(dir, "shards"))
			return Unit{Dir: dir}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, other := layout(t)
			write(t, filepath.Join(other, "secret.gguf"), "secret")
			write(t, filepath.Join(other, "inner", "w.safetensors"), "weights")
			unit := tt.build(t, root, other)
			_, err := PlanDelete(root, unit)
			wantCode(t, err, apitypes.CodeModelPathLink)
			if !exists(filepath.Join(other, "secret.gguf")) || !exists(filepath.Join(other, "inner", "w.safetensors")) {
				t.Error("a plan touched a file outside the managed folder")
			}
		})
	}
}

func TestPlanDeleteRefusesAPathThatIsGone(t *testing.T) {
	root, _ := layout(t)
	_, err := PlanDelete(root, Unit{Files: []string{filepath.Join(root, "gone.gguf")}})
	wantCode(t, err, apitypes.CodeModelNotFound)
}

func TestPlanDeleteRefusesAModelWithTooManyPaths(t *testing.T) {
	root, _ := layout(t)
	dir := filepath.Join(root, "heron-7b")
	write(t, filepath.Join(dir, "a.safetensors"), "a")
	write(t, filepath.Join(dir, "b.safetensors"), "b")
	_, err := planDelete(root, Unit{Dir: dir}, 2)
	wantCode(t, err, apitypes.CodeModelDeleteTooLarge)
	if _, err := planDelete(root, Unit{Dir: dir}, 3); err != nil {
		t.Errorf("a plan within the limit: %v", err)
	}
}

func TestPlanDigestChangesWithThePaths(t *testing.T) {
	root, _ := layout(t)
	file := filepath.Join(root, "tern-9b.gguf")
	write(t, file, "model")
	dir := filepath.Join(root, "heron-7b")
	write(t, filepath.Join(dir, "model.safetensors"), "w")

	digest := func(u Unit) string {
		t.Helper()
		p, err := PlanDelete(root, u)
		if err != nil {
			t.Fatal(err)
		}
		return p.Digest()
	}
	fileUnit, dirUnit := Unit{Files: []string{file}}, Unit{Dir: dir}
	before, beforeDir := digest(fileUnit), digest(dirUnit)
	if digest(fileUnit) != before || digest(dirUnit) != beforeDir {
		t.Fatal("two plans of the same files have different digests")
	}
	write(t, file, "a longer model")
	if digest(fileUnit) == before {
		t.Error("the digest did not change when the file grew")
	}
	write(t, filepath.Join(dir, "extra.safetensors"), "x")
	if digest(dirUnit) == beforeDir {
		t.Error("the digest did not change when a file was added to the folder")
	}
}

func TestPlanTouchesAFolderOfTheModel(t *testing.T) {
	root, other := layout(t)
	dir := filepath.Join(root, "mapleworks", "heron-7b")
	write(t, filepath.Join(dir, "model.safetensors"), "w")
	p, err := PlanDelete(root, Unit{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		dir  string
		want bool
	}{
		{dir, true},
		{filepath.Join(dir, "partial"), true},
		{filepath.Join(root, "mapleworks"), true},
		{root, true},
		{filepath.Join(root, "plover"), false},
		{other, false},
		{"", false},
	}
	for _, tt := range tests {
		if got := p.Touches(tt.dir); got != tt.want {
			t.Errorf("Touches(%q) = %v, want %v", tt.dir, got, tt.want)
		}
	}
}

func TestDeleteRemovesTheFilesAndTheFoldersThatItEmptied(t *testing.T) {
	root, _ := layout(t)
	first := filepath.Join(root, "mapleworks", "heron", "heron-7b-00001-of-00002.gguf")
	second := filepath.Join(root, "mapleworks", "heron", "heron-7b-00002-of-00002.gguf")
	keep := filepath.Join(root, "mapleworks", "plover-3b.gguf")
	write(t, first, "aaaa")
	write(t, second, "bb")
	write(t, keep, "other model")
	p, err := PlanDelete(root, Unit{Files: []string{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Delete(t.Context(), p, DeleteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{first, second}; !slices.Equal(res.Deleted, want) || len(res.Remaining) != 0 || res.FreedBytes != 6 {
		t.Errorf("result = %+v, want %q deleted and 6 bytes freed", res, want)
	}
	if exists(first) || exists(second) || exists(filepath.Join(root, "mapleworks", "heron")) {
		t.Error("a file or the emptied folder is still there")
	}
	if !exists(keep) || !exists(root) {
		t.Error("the delete removed a file of another model or the managed folder")
	}
}

func TestDeleteRemovesAModelFolder(t *testing.T) {
	root, _ := layout(t)
	dir := filepath.Join(root, "mapleworks", "heron-7b")
	write(t, filepath.Join(dir, "config.json"), "{}")
	write(t, filepath.Join(dir, "shards", "model-00001-of-00001.safetensors"), "wwww")
	p, err := PlanDelete(root, Unit{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	res, err := Delete(t.Context(), p, DeleteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.FreedBytes != 6 || len(res.Deleted) != 4 {
		t.Errorf("result = %+v, want 4 paths and 6 bytes", res)
	}
	if exists(dir) || exists(filepath.Join(root, "mapleworks")) {
		t.Error("the model folder or its emptied parent is still there")
	}
	if !exists(root) {
		t.Error("the delete removed the managed folder")
	}
}

func TestDeleteLeavesAFileThatTheModelDoesNotOwn(t *testing.T) {
	root, _ := layout(t)
	model := filepath.Join(root, "tern", "tern-9b.gguf")
	projector := filepath.Join(root, "tern", "mmproj-tern-9b.gguf")
	write(t, model, "model")
	write(t, projector, "projector")
	p, err := PlanDelete(root, Unit{Files: []string{model}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Delete(t.Context(), p, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if exists(model) || !exists(projector) || !exists(filepath.Join(root, "tern")) {
		t.Error("want the model file gone, and the other file and its folder kept")
	}
}

func TestDeleteCannotFollowALinkOutOfTheManagedFolder(t *testing.T) {
	root, other := layout(t)
	symlinkOrSkip(t, other, filepath.Join(t.TempDir(), "probe"))
	file := filepath.Join(root, "mapleworks", "tern-9b.gguf")
	write(t, file, "model")
	bait := filepath.Join(other, "tern-9b.gguf")
	write(t, bait, "a file of the user")
	p, err := PlanDelete(root, Unit{Files: []string{file}})
	if err != nil {
		t.Fatal(err)
	}
	// Between the plan and the delete, the folder becomes a link to a
	// folder outside that holds a file of the same name.
	if err := os.RemoveAll(filepath.Join(root, "mapleworks")); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, other, filepath.Join(root, "mapleworks"))

	res, err := Delete(t.Context(), p, DeleteOptions{Sleep: (&stepClock{}).sleep})
	e := wantCode(t, err, apitypes.CodeModelDeleteIncomplete)
	if want := []string{file}; !slices.Equal(e.Remaining, want) || !slices.Equal(res.Remaining, want) {
		t.Errorf("remaining = %q, want %q", e.Remaining, want)
	}
	if !exists(bait) {
		t.Error("the delete followed the link and removed a file outside the managed folder")
	}
}

func TestDeleteUsesOnlyThePathsThatThePlanChecked(t *testing.T) {
	root, other := layout(t)
	file := filepath.Join(root, "tern-9b.gguf")
	bait := filepath.Join(other, "notes.txt")
	write(t, file, "model")
	write(t, bait, "a file of the user")
	p, err := PlanDelete(root, Unit{Files: []string{file}})
	if err != nil {
		t.Fatal(err)
	}
	p.Entries[0].Path = bait
	if _, err := Delete(t.Context(), p, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !exists(bait) {
		t.Error("the delete removed the path that an edit put into the plan")
	}
	if exists(file) {
		t.Error("the delete left the file that the plan checked")
	}
}

func TestDeleteRetriesAFileThatIsHeldForAMoment(t *testing.T) {
	root, _ := layout(t)
	file := filepath.Join(root, "tern-9b.gguf")
	write(t, file, "model")
	p, err := PlanDelete(root, Unit{Files: []string{file}})
	if err != nil {
		t.Fatal(err)
	}
	clock := &stepClock{}
	tries := 0
	held := func(r *os.Root, rel string) error {
		tries++
		if tries <= 2 {
			return errors.New("the file is in use by another program")
		}
		return r.Remove(rel)
	}
	if _, err := Delete(t.Context(), p, DeleteOptions{Remove: held, Sleep: clock.sleep}); err != nil {
		t.Fatal(err)
	}
	if exists(file) {
		t.Error("the file is still there")
	}
	if want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}; !slices.Equal(clock.waits, want) {
		t.Errorf("waits = %v, want %v", clock.waits, want)
	}
}

func TestDeleteStopsAfterFourTriesAndSaysWhatRemains(t *testing.T) {
	root, _ := layout(t)
	stuck := filepath.Join(root, "tern-9b-00001-of-00002.gguf")
	freed := filepath.Join(root, "tern-9b-00002-of-00002.gguf")
	write(t, stuck, "aaaa")
	write(t, freed, "bb")
	p, err := PlanDelete(root, Unit{Files: []string{stuck, freed}})
	if err != nil {
		t.Fatal(err)
	}
	clock := &stepClock{}
	cause := errors.New("the file is in use by another program")
	remove := func(r *os.Root, rel string) error {
		if rel == filepath.Base(stuck) {
			return cause
		}
		return r.Remove(rel)
	}
	res, err := Delete(t.Context(), p, DeleteOptions{Remove: remove, Sleep: clock.sleep})
	e := wantCode(t, err, apitypes.CodeModelDeleteIncomplete)
	if !errors.Is(err, cause) {
		t.Errorf("error = %v, want it to wrap the cause", err)
	}
	if !slices.Equal(e.Remaining, []string{stuck}) || !slices.Equal(res.Deleted, []string{freed}) || res.FreedBytes != 2 {
		t.Errorf("result = %+v, remaining = %q", res, e.Remaining)
	}
	if !exists(stuck) || exists(freed) {
		t.Error("want the held file kept and the other file gone")
	}
	want := []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond}
	if !slices.Equal(clock.waits, want) {
		t.Errorf("waits = %v, want %v", clock.waits, want)
	}
}

// downloadLayout makes the folder of a finished download directly in root:
// a model file, a projector in a subfolder with a leftover part file, and
// the record. It returns the folder, the model file and the Download that
// the daemon passes.
func downloadLayout(t *testing.T, root string) (dir, model string, dl *Download) {
	t.Helper()
	dir = filepath.Join(root, "mapleworks--heron-7b-gguf--Q4_K_M")
	model = filepath.Join(dir, "heron-7b-Q4_K_M.gguf")
	write(t, model, "weights")
	write(t, filepath.Join(dir, "vision", "mmproj-heron-F16.gguf"), "projector")
	write(t, filepath.Join(dir, "vision", "mmproj-heron-F16.gguf.part"), "left")
	write(t, filepath.Join(dir, "record.json"), "{}")
	return dir, model, &Download{Dir: dir, Owned: []string{
		"heron-7b-Q4_K_M.gguf", "heron-7b-Q4_K_M.gguf.part", "heron-7b-Q4_K_M.gguf.part.json",
		"vision/mmproj-heron-F16.gguf", "vision/mmproj-heron-F16.gguf.part", "vision/mmproj-heron-F16.gguf.part.json",
		"record.json",
	}}
}

func TestPlanDeleteRemovesAWholeDownload(t *testing.T) {
	root, _ := layout(t)
	dir, model, dl := downloadLayout(t, root)
	p, err := PlanDelete(root, Unit{Files: []string{model}, Download: dl})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		dir, model, filepath.Join(dir, "record.json"), filepath.Join(dir, "vision"),
		filepath.Join(dir, "vision", "mmproj-heron-F16.gguf"), filepath.Join(dir, "vision", "mmproj-heron-F16.gguf.part"),
	}
	if got := pathsOf(p); !slices.Equal(got, want) {
		t.Errorf("paths = %q, want %q", got, want)
	}
	if !p.Owned {
		t.Error("a files-case download plan says that the record does not own its files")
	}
	if p.Download != dir || p.StayCount != 0 || len(p.Stays) != 0 || len(p.parents) != 0 {
		t.Errorf("download = %q, stays = %q (%d), parents = %q, want the folder and nothing that stays", p.Download, p.Stays, p.StayCount, p.parents)
	}
	if _, err := Delete(context.Background(), p, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if exists(dir) || !exists(root) {
		t.Error("want the download folder gone and the managed folder kept")
	}
}

func TestPlanDeleteLeavesWhatTheDownloadDoesNotOwn(t *testing.T) {
	root, _ := layout(t)
	dir, model, dl := downloadLayout(t, root)
	notes := filepath.Join(dir, "notes.txt")
	write(t, notes, "mine")
	write(t, filepath.Join(dir, "extra", "x.txt"), "mine too")
	p, err := PlanDelete(root, Unit{Files: []string{model}, Download: dl})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(dir, "extra"), notes}; !slices.Equal(p.Stays, want) || p.StayCount != 2 {
		t.Errorf("stays = %q (%d), want %q", p.Stays, p.StayCount, want)
	}
	if slices.Contains(pathsOf(p), dir) {
		t.Error("the plan removes a folder that holds a file that stays")
	}
	if _, err := Delete(context.Background(), p, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if exists(model) || exists(filepath.Join(dir, "record.json")) || exists(filepath.Join(dir, "vision")) {
		t.Error("a file of the download is still there")
	}
	if !exists(notes) || !exists(filepath.Join(dir, "extra", "x.txt")) {
		t.Error("the delete removed a file that the download does not own")
	}
}

func TestPlanDeleteFallsBackToTheFilesOfTheModel(t *testing.T) {
	tests := []struct {
		name   string
		owned  []string
		nested bool
	}{
		{"a name that leaves the folder", []string{"heron-7b-Q4_K_M.gguf", "../keep.txt"}, false},
		{"the folder itself as a name", []string{"heron-7b-Q4_K_M.gguf", "."}, false},
		{"a model file that the download does not own", []string{"record.json"}, false},
		{"a folder below another folder", []string{"heron-7b-Q4_K_M.gguf"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, _ := layout(t)
			dir, model, dl := downloadLayout(t, root)
			write(t, filepath.Join(root, "keep.txt"), "keep")
			dl.Owned = tt.owned
			if tt.nested {
				// The model file lies below root/inner: its folder is not
				// directly in the managed folder.
				inner := filepath.Join(root, "inner")
				if err := os.Mkdir(inner, 0o755); err != nil {
					t.Fatal(err)
				}
				moved := filepath.Join(inner, filepath.Base(dir))
				if err := os.Rename(dir, moved); err != nil {
					t.Fatal(err)
				}
				dir, model = moved, filepath.Join(moved, filepath.Base(model))
				dl.Dir = dir
			}
			p, err := PlanDelete(root, Unit{Files: []string{model}, Download: dl})
			if err != nil {
				t.Fatal(err)
			}
			if got := pathsOf(p); p.Download != "" || !slices.Equal(got, []string{model}) {
				t.Errorf("download = %q, paths = %q, want the model file only", p.Download, got)
			}
		})
	}
}

func TestPlanDeleteOfADownloadRefusesAnOwnedLink(t *testing.T) {
	root, other := layout(t)
	dir, model, dl := downloadLayout(t, root)
	write(t, filepath.Join(other, "secret.gguf"), "secret")
	symlinkOrSkip(t, filepath.Join(other, "secret.gguf"), filepath.Join(dir, "heron-7b-Q4_K_M.gguf.part"))
	_, err := PlanDelete(root, Unit{Files: []string{model}, Download: dl})
	wantCode(t, err, apitypes.CodeModelPathLink)
}

func TestPlanDeleteOfADownloadLeavesAnotherLink(t *testing.T) {
	root, other := layout(t)
	dir, model, dl := downloadLayout(t, root)
	secret := filepath.Join(other, "inner", "secret.gguf")
	write(t, secret, "secret")
	link := filepath.Join(dir, "elsewhere")
	symlinkOrSkip(t, filepath.Join(other, "inner"), link)
	p, err := PlanDelete(root, Unit{Files: []string{model}, Download: dl})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Stays, []string{link}) {
		t.Errorf("stays = %q, want the link", p.Stays)
	}
	if _, err := Delete(context.Background(), p, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if !exists(secret) || !exists(link) {
		t.Error("the delete followed the link or removed it")
	}
}

func TestPlanDeleteOfADownloadInALinkedFolderIsRefused(t *testing.T) {
	root, other := layout(t)
	write(t, filepath.Join(other, "inner", "heron-7b-Q4_K_M.gguf"), "weights")
	dir := filepath.Join(root, "mapleworks--heron-7b-gguf--Q4_K_M")
	symlinkOrSkip(t, filepath.Join(other, "inner"), dir)
	dl := &Download{Dir: dir, Owned: []string{"heron-7b-Q4_K_M.gguf"}}
	_, err := PlanDelete(root, Unit{Files: []string{filepath.Join(dir, "heron-7b-Q4_K_M.gguf")}, Download: dl})
	wantCode(t, err, apitypes.CodeModelPathLink)
}

func TestPlanDeleteNamesTheDownloadOfACheckpoint(t *testing.T) {
	root, _ := layout(t)
	dir := filepath.Join(root, "mapleworks--heron-7b--checkpoint")
	write(t, filepath.Join(dir, "config.json"), "{}")
	p, err := PlanDelete(root, Unit{Dir: dir, Download: &Download{Dir: dir}})
	if err != nil || p.Download != dir {
		t.Fatalf("plan = %+v, %v, want the download %s", p, err, dir)
	}
	if p.Owned {
		t.Error("a folder-case plan says that the record owns every file of the folder")
	}
	nested := filepath.Join(root, "inner", "heron")
	write(t, filepath.Join(nested, "config.json"), "{}")
	p, err = PlanDelete(root, Unit{Dir: nested, Download: &Download{Dir: nested}})
	if err != nil || p.Download != "" {
		t.Fatalf("plan = %+v, %v, want no download for a folder below another folder", p, err)
	}
}
