package integrations

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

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
	before := snapshot(t, e.home)

	_, err = e.svc.Apply(ctx, "claude-code", p.Token)
	if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != noRightsText+keyRemedy(tool) {
		t.Errorf("apply error code %q, want %q with the reason", codeOf(err), apitypes.CodeIntegrationCannotApply)
	}
	if len(e.keys.values) != 0 {
		t.Errorf("%d keys were created, want none", len(e.keys.values))
	}
	if !equalSnapshots(before, snapshot(t, e.home)) {
		t.Error("the home changed after a refusal")
	}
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
			before := snapshot(t, e.home)

			_, err = e.svc.Apply(ctx, "claude-code", p.Token)
			if codeOf(err) != apitypes.CodeIntegrationCannotApply || err.Error() != want {
				t.Errorf("apply error code %q, want %q with the reason of the proof", codeOf(err), apitypes.CodeIntegrationCannotApply)
			}
			if len(e.keys.values) != 0 {
				t.Errorf("%d keys were created, want none", len(e.keys.values))
			}
			if !equalSnapshots(before, snapshot(t, e.home)) {
				t.Error("the home changed after a refusal: a copy or a folder stayed")
			}
			if e.stateOf(t) == apitypes.IntegrationApplied {
				t.Error("the integration is applied after a refusal")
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

// TestKeyRemedyNamesTheLaunch checks the way out that the reason names. A tool
// that reads its key from the environment gets the launch; a tool that reads
// its gateway from its file gets the advice about the drive.
func TestKeyRemedyNamesTheLaunch(t *testing.T) {
	claude := toolByID(t, "claude-code")
	if !strings.Contains(keyRemedy(claude), "spork launch claude-code") {
		t.Error("the remedy of Claude Code does not name the launch")
	}
	codex := toolByID(t, "codex")
	remedy := keyRemedy(codex)
	if strings.Contains(remedy, "spork launch") {
		t.Error("the remedy of a tool with a file names the launch")
	}
	if !strings.Contains(remedy, "drive that keeps access rights") {
		t.Error("the remedy of a tool with a file does not name the drive")
	}
}
