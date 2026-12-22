package integrations

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// refused is what a refused Apply must leave as it was.
type refused struct {
	home    map[string]string
	journal []byte // nil when the file does not exist
	values  int    // keys handed out
	live    int    // keys that are live
}

// beforeRefusal records what a refused Apply must leave as it is.
func beforeRefusal(t *testing.T, e *testEnv) refused {
	t.Helper()
	return refused{home: snapshot(t, e.home), journal: journalBytes(t, e), values: len(e.keys.values), live: len(e.keys.live)}
}

// check compares the state after a refusal with the recorded one.
func (r refused) check(t *testing.T, e *testEnv) {
	t.Helper()
	if !equalSnapshots(r.home, snapshot(t, e.home)) {
		t.Error("the home changed after a refusal")
	}
	got := journalBytes(t, e)
	if (r.journal == nil) != (got == nil) || !bytes.Equal(r.journal, got) {
		t.Error("the journal changed after a refusal")
	}
	if len(e.keys.values) != r.values {
		t.Errorf("%d keys were handed out, want %d", len(e.keys.values), r.values)
	}
	if len(e.keys.live) != r.live {
		t.Errorf("%d keys are live, want %d", len(e.keys.live), r.live)
	}
}

// journalBytes returns the journal file, or nil when it does not exist.
func journalBytes(t *testing.T, e *testEnv) []byte {
	t.Helper()
	b, err := os.ReadFile(e.svc.journal.path())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal("read the journal file: the read failed")
	}
	if b == nil {
		b = []byte{}
	}
	return b
}

// seedJournal writes an entry of an invented integration, so that the journal
// file has content before a refusal.
func seedJournal(t *testing.T, e *testEnv) {
	t.Helper()
	if err := e.svc.journal.put(journalEntry{Integration: "example-tool", Path: "example-settings.json", Written: "example"}); err != nil {
		t.Fatal("seed the journal: the write failed")
	}
}

// clockHook runs step at the second read of the clock after arm. Apply reads
// the clock once for the token and once for the name of the copy.
type clockHook struct {
	armed bool
	reads int
	step  func()
}

// wrap returns the clock that the hook reads through.
func (h *clockHook) wrap(next func() time.Time) func() time.Time {
	return func() time.Time {
		if h.armed {
			h.reads++
			if h.reads == 2 && h.step != nil {
				h.step()
			}
		}
		return next()
	}
}

// gatewayHook runs step once, when Apply reads the gateway settings: after it
// looked at the file, and before it makes the folder.
type gatewayHook struct {
	Gateway
	step func()
}

// GatewaySettings runs the step once and then reads the gateway.
func (g *gatewayHook) GatewaySettings(ctx context.Context) (apitypes.GatewaySettings, error) {
	if g.step != nil {
		step := g.step
		g.step = nil
		step()
	}
	return g.Gateway.GatewaySettings(ctx)
}

// renameFolder moves a folder for a hook. A failed rename ends the test.
func renameFolder(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal("rename a folder for the test: the rename failed")
	}
}

// stateAndReason returns the state and the reason of an integration in the list.
func stateAndReason(t *testing.T, e *testEnv, id string) (apitypes.IntegrationState, string) {
	t.Helper()
	list, err := e.svc.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range list.Integrations {
		if in.ID == id {
			return in.State, in.Reason
		}
	}
	t.Fatalf("no %s integration", id)
	return "", ""
}

// TestAVolumeWithoutRightsGetsNoKey checks that a settings file on a volume
// that keeps no access rights gets no key, in every place where the file may
// or may not exist. The list shows the reason, and Preview and Apply refuse
// with the same text before any key exists.
func TestAVolumeWithoutRightsGetsNoKey(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "claude-code")
	want := noRightsText + keyRemedy(tool)
	cases := []struct {
		name   string
		folder bool
		file   bool
	}{
		{name: "a settings file exists", folder: true, file: true},
		{name: "a folder without a settings file", folder: true},
		{name: "no folder"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, f := rightsEnv(t, pinnedTool(tool))
			if c.folder {
				e.install(t)
			}
			if c.file {
				writeFile(t, e.settingsPath(), sampleSettings)
			}
			f.noRights = true
			before := snapshot(t, e.home)

			state, reason := stateAndReason(t, e, "claude-code")
			if state != apitypes.IntegrationManual {
				t.Errorf("state %q, want manual", state)
			}
			if reason != want {
				t.Error("the reason of the list is not the reason of the volume")
			}
			_, err := e.svc.Preview(ctx, "claude-code")
			if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != want {
				t.Errorf("preview error code %q, want %q with the reason", codeOf(err), apitypes.CodeIntegrationCannotApply)
			}
			if len(e.keys.values) != 0 {
				t.Errorf("%d keys were created, want none", len(e.keys.values))
			}
			if !equalSnapshots(before, snapshot(t, e.home)) {
				t.Error("the home changed after a refusal")
			}
		})
	}
}

// TestApplyRefusesWhenTheVolumeKeepsNoRights checks that Apply refuses a
// volume that keeps no rights when the preview was made on a volume that
// keeps them. The refusal comes before the state check, so the answer is not
// a token error.
func TestApplyRefusesWhenTheVolumeKeepsNoRights(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "claude-code")
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	f.noRights = true
	before := beforeRefusal(t, e)

	_, err = e.svc.Apply(ctx, "claude-code", p.Token)
	if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != noRightsText+keyRemedy(tool) {
		t.Errorf("apply error code %q, want %q with the reason", codeOf(err), apitypes.CodeIntegrationCannotApply)
	}
	before.check(t, e)
	if e.stateOf(t) == apitypes.IntegrationApplied {
		t.Error("the integration is applied after a refusal")
	}
}

// TestPreviewSaysWhatIsKnownOfTheVolume checks the sentence about the rights
// of the file. Only a proven volume shows the sentence that only the owner can
// open the file; any other case shows the check that comes at Apply.
func TestPreviewSaysWhatIsKnownOfTheVolume(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		unproven  bool
		file      bool
		onlyYou   int
		checkWill int
	}{
		{name: "kept and a file exists", file: true, onlyYou: 1},
		{name: "kept and no file", onlyYou: 0},
		{name: "unknown and a file exists", unproven: true, file: true, checkWill: 1},
		{name: "unknown and no file", unproven: true, checkWill: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, f := rightsEnv(t)
			e.install(t)
			if c.file {
				writeFile(t, e.settingsPath(), sampleSettings)
			}
			if c.unproven {
				f.volumeErr = errors.New("the volume cannot be read")
			}
			p, err := e.svc.Preview(ctx, "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			if n := countNotes(p.Notes, onlyYouNote); n != c.onlyYou {
				t.Errorf("only-you notes = %d, want %d", n, c.onlyYou)
			}
			if n := countNotes(p.Notes, checkFirstNote); n != c.checkWill {
				t.Errorf("check-first notes = %d, want %d", n, c.checkWill)
			}
		})
	}
}

// TestApplyMakesNoKeyWithoutAProof checks that Apply refuses before it creates
// a key when the copy that proves the rights is not owner only, or when its
// rights cannot be read. Nothing stays behind: no copy, no folder and no key.
func TestApplyMakesNoKeyWithoutAProof(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "claude-code")
	want := noProofText + keyRemedy(tool)
	cases := []struct {
		name     string
		loose    bool
		ownerErr bool
		folder   bool
		file     bool
	}{
		{name: "loose copy, a file exists", loose: true, folder: true, file: true},
		{name: "loose copy, no folder", loose: true},
		{name: "rights cannot be checked, a file exists", ownerErr: true, folder: true, file: true},
		{name: "rights cannot be checked, no folder", ownerErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, f := rightsEnv(t, pinnedTool(tool))
			seedJournal(t, e)
			if c.folder {
				e.install(t)
			}
			if c.file {
				writeFile(t, e.settingsPath(), sampleSettings)
			}
			p, err := e.svc.Preview(ctx, "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			f.looseCopies = c.loose
			if c.ownerErr {
				f.ownerErr = errors.New("the rights cannot be compared")
			}
			before := beforeRefusal(t, e)

			_, err = e.svc.Apply(ctx, "claude-code", p.Token)
			if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != want {
				t.Errorf("apply error code %q, want %q with the reason of the proof", codeOf(err), apitypes.CodeIntegrationCannotApply)
			}
			before.check(t, e)
			if e.stateOf(t) == apitypes.IntegrationApplied {
				t.Error("the integration is applied after a refusal")
			}
			// The log lines of the proof hold the system error and no path. The
			// text handler quotes a path, so the check also looks for the quoted form.
			quoted := strings.Trim(strconv.Quote(e.home), `"`)
			for _, line := range strings.Split(e.logs.String(), "\n") {
				if !strings.Contains(line, "an integration cannot prove that a new file") &&
					!strings.Contains(line, "an integration could not remove its empty proof file") &&
					!strings.Contains(line, "an integration cannot make the file that proves") {
					continue
				}
				if strings.Contains(line, e.home) || strings.Contains(line, quoted) {
					t.Error("a log line of the proof holds the path of the settings folder")
				}
			}
		})
	}
}

// TestTheStandInCopyIsRemoved checks that the empty copy of a proof is gone
// after an Apply that creates the settings file, and that Undo removes the
// folder that Apply made. The journal holds no copy for it.
func TestTheStandInCopyIsRemoved(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "claude-code")
	e, _ := rightsEnv(t, pinnedTool(tool))
	e.previewAndApply(t)

	dir := filepath.Dir(e.settingsPath())
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		if strings.Contains(en.Name(), ".spork-backup-") {
			t.Error("a copy of the settings file stayed after the apply")
		}
	}
	list, err := e.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range list.Integrations {
		if in.ID == "claude-code" && in.Backup != "" {
			t.Error("the journal holds a copy for a file that Apply created")
		}
	}
	if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Error("undo kept the folder that apply made")
	}
}

// TestUndoClaimsOnlyWhatIsProven checks that Undo says "only your account" only
// when it has read that back. A volume that keeps no rights, and rights that
// cannot be compared, both give the sentence that Spork cannot tell.
func TestUndoClaimsOnlyWhatIsProven(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		noRights bool
		ownerErr bool
	}{
		{name: "the volume keeps no rights", noRights: true},
		{name: "owner only cannot be checked", ownerErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, f := rightsEnv(t)
			e.install(t)
			writeFile(t, e.settingsPath(), sampleSettings)
			e.previewAndApply(t)
			writeFile(t, e.settingsPath(), sampleApplied+"\n")
			f.set(e.settingsPath(), fakeOwner)
			e.previewAndApply(t)
			f.noRights = c.noRights
			if c.ownerErr {
				f.ownerErr = errors.New("the rights cannot be compared")
			}
			res, err := e.svc.Undo(ctx, "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			if n := countNotes(res.Notes, rightsNotKnown); n != 1 {
				t.Errorf("rights-not-known notes = %d, want 1", n)
			}
			if n := countNotes(res.Notes, rightsClosed); n != 0 {
				t.Errorf("rights-closed notes = %d, want none: nothing proves it", n)
			}
		})
	}
}

// TestAnEarlierSetupCanStillBeUndone checks that a setup made on a volume that
// keeps rights can be undone when the volume keeps none now. A changed setup
// is refused by Preview, because a new key would need the proof.
func TestAnEarlierSetupCanStillBeUndone(t *testing.T) {
	ctx := context.Background()
	t.Run("applied stays applied and undoes", func(t *testing.T) {
		e, f := rightsEnv(t)
		e.install(t)
		writeFile(t, e.settingsPath(), sampleSettings)
		e.previewAndApply(t)
		f.noRights = true
		if state, _ := stateAndReason(t, e, "claude-code"); state != apitypes.IntegrationApplied {
			t.Errorf("state %q, want applied", state)
		}
		if _, err := e.svc.Undo(ctx, "claude-code"); err != nil {
			t.Fatalf("undo failed: %v", err)
		}
	})
	t.Run("changed is refused by preview", func(t *testing.T) {
		e, f := rightsEnv(t)
		e.install(t)
		writeFile(t, e.settingsPath(), sampleSettings)
		e.previewAndApply(t)
		writeFile(t, e.settingsPath(), sampleApplied+"\n")
		f.noRights = true
		state, reason := stateAndReason(t, e, "claude-code")
		if state != apitypes.IntegrationChanged {
			t.Errorf("state %q, want changed", state)
		}
		if reason != noRightsText+keyRemedy(toolByID(t, "claude-code")) {
			t.Error("the reason of a changed setup on a volume without rights is not the reason of the volume")
		}
		_, err := e.svc.Preview(ctx, "claude-code")
		if codeOf(err) != apitypes.CodeIntegrationCannotApply {
			t.Errorf("preview error code %q, want %q", codeOf(err), apitypes.CodeIntegrationCannotApply)
		}
	})
}

// TestAToolWithoutAKeyNeedsNoProof checks that a tool without a key in its
// file is not held to the rule of the key. Its Apply works on a volume that
// keeps no rights, and a note of owner only comes only with a proof.
func TestAToolWithoutAKeyNeedsNoProof(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "pi")
	setup := func(t *testing.T, mutate ...func(*Deps)) (*testEnv, *fakeRights) {
		t.Helper()
		e, f := rightsEnv(t, append([]func(*Deps){pinnedTool(tool)}, mutate...)...)
		path := filepath.Join(append([]string{e.home}, tool.File...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, piSample)
		return e, f
	}
	t.Run("no rights, apply works", func(t *testing.T) {
		e, f := setup(t)
		f.noRights = true
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.svc.Apply(ctx, "pi", p.Token)
		if err != nil {
			t.Fatalf("apply failed: %v", err)
		}
		for _, n := range res.Notes {
			if strings.Contains(n, "Only your account") {
				t.Error("a tool without a key says that only the owner can open the file")
			}
		}
	})
	t.Run("rights cannot be read or checked", func(t *testing.T) {
		e, f := setup(t)
		f.set(filepath.Join(append([]string{e.home}, tool.File...)...), "open")
		p, err := e.svc.Preview(ctx, "pi")
		if err != nil {
			t.Fatal(err)
		}
		f.recordErr = errors.New("the rights cannot be read")
		f.ownerErr = errors.New("the rights cannot be compared")
		res, err := e.svc.Apply(ctx, "pi", p.Token)
		if err != nil {
			t.Fatalf("apply failed: %v", err)
		}
		if n := countNotes(res.Notes, rightsNotKnown); n != 1 {
			t.Errorf("rights-not-known notes = %d, want 1", n)
		}
		if n := countNotes(res.Notes, rightsLost); n != 0 {
			t.Errorf("a rights-lost note = %d, want none without a proof", n)
		}
	})
}

// TestNearestExisting checks the folder that decides the volume of a path that
// may not exist yet.
func TestNearestExisting(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	writeFile(t, file, "{}")
	cases := []struct {
		name string
		path string
		want string
	}{
		{name: "an existing file", path: file, want: file},
		{name: "a missing file in a folder", path: filepath.Join(dir, "missing.json"), want: dir},
		{name: "two missing folders", path: filepath.Join(dir, "a", "b", "c.json"), want: dir},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := nearestExisting(c.path)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Error("nearest existing path is not the wanted one")
			}
		})
	}
}

// TestEveryFailureOfTheProofIsOneRefusal checks that a failure to make the
// folder, the copy or the empty stand-in gives the refusal of the proof. Each
// case makes a real failure that is not a permission error, by moving a folder
// away during Apply.
func TestEveryFailureOfTheProofIsOneRefusal(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "claude-code")
	text := noProofText + keyRemedy(tool)
	cases := []struct {
		name     string
		folder   bool // the settings folder exists before Preview
		file     bool // the settings file exists before Preview
		moveHome bool // the home folder goes away before the settings folder is made
	}{
		{name: "the folder goes away before the copy", folder: true, file: true},
		{name: "the folder goes away before the stand-in", folder: true},
		{name: "the home goes away before the folder is made", moveHome: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clock := &clockHook{}
			gate := &gatewayHook{}
			e, _ := rightsEnv(t, pinnedTool(tool), func(d *Deps) {
				d.Now = clock.wrap(d.Now)
				gate.Gateway = d.Gateway
				d.Gateway = gate
			})
			seedJournal(t, e)
			if c.folder {
				e.install(t)
			}
			if c.file {
				writeFile(t, e.settingsPath(), sampleSettings)
			}
			p, err := e.svc.Preview(ctx, "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			before := beforeRefusal(t, e)

			home := e.home
			movedHome := home + "-moved"
			folder := filepath.Join(home, ".claude")
			movedFolder := folder + "-moved"
			if c.moveHome {
				gate.step = func() { renameFolder(t, home, movedHome) }
			} else {
				clock.armed = true
				clock.step = func() { renameFolder(t, folder, movedFolder) }
			}
			_, err = e.svc.Apply(ctx, "claude-code", p.Token)

			// The log must not name the settings folder.
			if strings.Contains(e.logs.String(), ".claude") {
				t.Error("the log holds the settings folder")
			}
			// Put the folder back before the comparison.
			if c.moveHome {
				if gate.step != nil {
					t.Fatal("the hook of the gateway did not run")
				}
				renameFolder(t, movedHome, home)
			} else {
				if clock.reads < 2 {
					t.Fatal("the hook of the clock did not run")
				}
				renameFolder(t, movedFolder, folder)
			}

			if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != text {
				t.Errorf("apply error code %q, want %q with the text of the proof", codeOf(err), apitypes.CodeIntegrationCannotApply)
			}
			before.check(t, e)
		})
	}
}

// TestCopyFailureKeepsNoErrorWithoutACode checks that a failed copy of a tool
// with a key gives the refusal for any error, and that the log holds no path.
// A tool without a key keeps its own error.
func TestCopyFailureKeepsNoErrorWithoutACode(t *testing.T) {
	claude := toolByID(t, "claude-code")
	pi := toolByID(t, "pi")
	pathErr := &fs.PathError{Op: "chmod", Path: "/example/settings.json", Err: syscall.EINVAL}
	cases := []struct {
		name string
		err  error
	}{
		{name: "a permission error", err: fs.ErrPermission},
		{name: "a system error in a path error", err: pathErr},
		{name: "an unsupported operation", err: errors.ErrUnsupported},
		{name: "another error", err: errors.New("example")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newTestEnv(t)
			err := e.svc.copyFailure(claude, c.err)
			if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != noProofText+keyRemedy(claude) {
				t.Errorf("error code %q, want %q with the text of the proof", codeOf(err), apitypes.CodeIntegrationCannotApply)
			}
			if strings.Contains(e.logs.String(), "/example") {
				t.Error("the log holds the path of the settings file")
			}
			if err := e.svc.copyFailure(pi, c.err); !errors.Is(err, c.err) || codeOf(err) != "" {
				t.Error("a tool without a key does not keep its own error")
			}
		})
	}
}

// TestCopyNameSearchEndsOnAnError checks that the search for a free name of the
// copy ends when the file system gives an error. The name holds a zero byte,
// which no system takes in a path.
func TestCopyNameSearchEndsOnAnError(t *testing.T) {
	e := newTestEnv(t)
	path := filepath.Join(t.TempDir(), "settings\x00.json")
	if _, err := e.svc.writeBackup(path, nil); err == nil {
		t.Error("a copy with an invalid name was written")
	}
}

// TestARefusedSecondApplyKeepsTheFirstSetup checks that a second Apply that is
// refused for the proof keeps the first key live and leaves the journal as it
// was.
func TestARefusedSecondApplyKeepsTheFirstSetup(t *testing.T) {
	ctx := context.Background()
	tool := toolByID(t, "claude-code")
	e, f := rightsEnv(t)
	e.install(t)
	writeFile(t, e.settingsPath(), sampleSettings)
	e.previewAndApply(t)
	writeFile(t, e.settingsPath(), sampleApplied+"\n")
	p, err := e.svc.Preview(ctx, "claude-code")
	if err != nil {
		t.Fatal(err)
	}
	f.looseCopies = true
	before := beforeRefusal(t, e)

	_, err = e.svc.Apply(ctx, "claude-code", p.Token)
	if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != noProofText+keyRemedy(tool) {
		t.Errorf("apply error code %q, want %q with the reason of the proof", codeOf(err), apitypes.CodeIntegrationCannotApply)
	}
	if len(e.keys.live) != 1 {
		t.Errorf("%d keys are live, want the first one", len(e.keys.live))
	}
	before.check(t, e)
}

// TestKeyRemedyNamesTheLaunch checks the way out that a refusal names. New
// refuses a tool with a key in its file and no launch without that file, so
// the launch of every such tool of the registry works.
func TestKeyRemedyNamesTheLaunch(t *testing.T) {
	n := 0
	for _, tool := range Registry() {
		if !tool.KeyInFile {
			continue
		}
		n++
		remedy := keyRemedy(tool)
		if !strings.Contains(remedy, "spork launch ") || !strings.Contains(remedy, tool.ID) {
			t.Errorf("the remedy of the tool %q does not name its launch", tool.ID)
		}
	}
	if n == 0 {
		t.Fatal("no tool of the registry has its key in a file")
	}
}
