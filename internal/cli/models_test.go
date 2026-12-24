package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

const rmGiB = 1 << 30

// The models of the rm tests. Invented values.
var (
	rmTern = apitypes.Model{ID: "gguf-tern-9b-0a1b2c3d", Name: "Tern 9B", Engine: "llamacpp", Format: "gguf",
		SizeBytes: 5 * rmGiB, Path: "/models/main/tern/tern-9b.gguf"}
	rmPlover = apitypes.Model{ID: "basalt-plover-3b-1a2b3c4d", Name: "Plover 3B", Engine: "basalt", Format: "basalt_pack",
		SizeBytes: 2 * rmGiB, Path: "/models/more/plover-3b.basalt"}
)

// The routes of the delete of rmTern.
const (
	rmPreviewRoute = "/api/v1/library/gguf-tern-9b-0a1b2c3d/delete/preview"
	rmDeleteRoute  = "/api/v1/library/gguf-tern-9b-0a1b2c3d/delete"
)

func rmPreview() apitypes.ModelDeletePreview {
	return apitypes.ModelDeletePreview{
		Model: rmTern.ID, Name: rmTern.Name, Root: "/models/main",
		Paths: []apitypes.ModelDeletePath{
			{Path: "/models/main/tern", Folder: true},
			{Path: "/models/main/tern/tern-9b.gguf", SizeBytes: 5 * rmGiB},
		},
		TotalBytes: 5 * rmGiB, OtherModels: []apitypes.ModelDeleteModel{}, Token: "example-token",
	}
}

// fakeModels answers the routes that spork models rm calls, and keeps the
// calls.
type fakeModels struct {
	models     []apitypes.Model
	preview    apitypes.ModelDeletePreview
	listErr    error
	previewErr error
	deleteErr  error
	calls      []string
	deletes    []apitypes.ModelDeleteRequest
}

func (f *fakeModels) Close() {}

func (f *fakeModels) Do(_ context.Context, method, path string, in, out any) error {
	f.calls = append(f.calls, method+" "+path)
	switch {
	case method == http.MethodGet && path == "/api/v1/models":
		if f.listErr != nil {
			return f.listErr
		}
		*out.(*apitypes.ModelsResponse) = apitypes.ModelsResponse{Models: f.models}
	case method == http.MethodPost && strings.HasSuffix(path, "/delete/preview"):
		if f.previewErr != nil {
			return f.previewErr
		}
		*out.(*apitypes.ModelDeletePreview) = f.preview
	case method == http.MethodPost && strings.HasSuffix(path, "/delete"):
		f.deletes = append(f.deletes, in.(apitypes.ModelDeleteRequest))
		if f.deleteErr != nil {
			return f.deleteErr
		}
		*out.(*apitypes.ModelDeleteResult) = apitypes.ModelDeleteResult{
			Model: f.preview.Model, Deleted: []string{"/models/main/tern/tern-9b.gguf", "/models/main/tern"}, FreedBytes: f.preview.TotalBytes,
		}
	default:
		return errors.New("the fake daemon has no route for " + method + " " + path)
	}
	return nil
}

// modelsRig is spork models rm with a fake daemon and a temporary home.
type modelsRig struct {
	fake *fakeModels
	deps *modelsDeps
	out  bytes.Buffer
}

func newModelsRig(t *testing.T, terminal bool) *modelsRig {
	t.Helper()
	home := t.TempDir()
	r := &modelsRig{fake: &fakeModels{models: []apitypes.Model{rmTern, rmPlover}, preview: rmPreview()}}
	r.deps = &modelsDeps{
		layout:     func() (config.Layout, error) { return config.Layout{Home: home}, nil },
		api:        func(config.Layout) (modelsAPI, error) { return r.fake, nil },
		isTerminal: func(io.Reader) bool { return terminal },
	}
	return r
}

func (r *modelsRig) rm(arg string, yes bool, answer string) error {
	return runModelsRm(context.Background(), r.deps, arg, yes, strings.NewReader(answer), &r.out)
}

func wantModelsCode(t *testing.T, err error, code string) {
	t.Helper()
	var e modelsError
	if !errors.As(err, &e) || e.code != code {
		t.Fatalf("error = %v, want the code %s", err, code)
	}
}

func TestModelsRmPrintsThePreviewAndDeletesAfterTheWord(t *testing.T) {
	r := newModelsRig(t, true)
	if err := r.rm(rmTern.ID, false, "delete\n"); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v1/models", "POST " + rmPreviewRoute, "POST " + rmDeleteRoute}
	if !slices.Equal(r.fake.calls, want) {
		t.Errorf("calls = %q, want %q", r.fake.calls, want)
	}
	if len(r.fake.deletes) != 1 || r.fake.deletes[0].Token != "example-token" {
		t.Errorf("deletes = %+v, want one with the token of the preview", r.fake.deletes)
	}
	out := r.out.String()
	for _, text := range []string{"/models/main/tern  (folder)", "/models/main/tern/tern-9b.gguf  5 GB", "5 GB in all",
		"no recycle bin", `Type "delete"`, "5 GB of disk space is free again"} {
		if !strings.Contains(out, text) {
			t.Errorf("output holds no %q:\n%s", text, out)
		}
	}
}

func TestModelsRmDeletesNothingWithoutTheWord(t *testing.T) {
	for _, answer := range []string{"", "\n", "y\n", "yes\n", "Delete\n", "tern\n"} {
		t.Run(strings.TrimSpace(answer), func(t *testing.T) {
			r := newModelsRig(t, true)
			if err := r.rm(rmTern.ID, false, answer); err != nil {
				t.Fatal(err)
			}
			if len(r.fake.deletes) != 0 || !strings.Contains(r.out.String(), "Nothing was deleted.") {
				t.Errorf("deletes = %+v, output %q, want no delete", r.fake.deletes, r.out.String())
			}
			if !slices.Contains(r.fake.calls, "POST "+rmPreviewRoute) {
				t.Error("the command asked without a preview")
			}
		})
	}
}

func TestModelsRmRefusesWithoutATerminal(t *testing.T) {
	r := newModelsRig(t, false)
	err := r.rm(rmTern.ID, false, "delete\n")
	wantModelsCode(t, err, codeConfirmNeeded)
	if len(r.fake.calls) != 0 {
		t.Errorf("calls = %q, want none", r.fake.calls)
	}
}

func TestModelsRmWithYesDeletesWithoutAQuestion(t *testing.T) {
	r := newModelsRig(t, false)
	if err := r.rm(rmTern.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if len(r.fake.deletes) != 1 || strings.Contains(r.out.String(), `Type "delete"`) {
		t.Errorf("deletes = %+v, output %q, want one delete and no question", r.fake.deletes, r.out.String())
	}
	if !strings.Contains(r.out.String(), "/models/main/tern/tern-9b.gguf") {
		t.Error("--yes printed no preview")
	}
}

func TestModelsRmFindsAModelByItsName(t *testing.T) {
	r := newModelsRig(t, true)
	if err := r.rm("tern 9b", false, "delete\n"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.fake.calls, "POST "+rmPreviewRoute) {
		t.Errorf("calls = %q, want the preview of %s", r.fake.calls, rmTern.ID)
	}
}

// TestModelsRmFindsADraft checks that rm finds a draft by its ID and by its
// name, as it finds any model.
func TestModelsRmFindsADraft(t *testing.T) {
	draft := apitypes.Model{ID: "gguf-heron-draft-3c4d5e6f", Name: "Heron Draft", Engine: "llamacpp", Format: "gguf",
		SizeBytes: 300 << 20, Path: "/models/main/heron-draft.gguf", Kind: apitypes.ModelKindDraft}
	for _, arg := range []string{draft.ID, "heron draft"} {
		t.Run(arg, func(t *testing.T) {
			r := newModelsRig(t, true)
			r.fake.models = append(r.fake.models, draft)
			r.fake.preview.Model, r.fake.preview.Name = draft.ID, draft.Name
			if err := r.rm(arg, true, ""); err != nil {
				t.Fatal(err)
			}
			want := []string{"GET /api/v1/models",
				"POST /api/v1/library/" + draft.ID + "/delete/preview",
				"POST /api/v1/library/" + draft.ID + "/delete"}
			if !slices.Equal(r.fake.calls, want) {
				t.Errorf("calls = %q, want %q", r.fake.calls, want)
			}
		})
	}
}

func TestModelsRmRefusesAnUnknownModel(t *testing.T) {
	r := newModelsRig(t, true)
	wantModelsCode(t, r.rm("heron 7b", false, "delete\n"), apitypes.CodeModelNotFound)
	if len(r.fake.calls) != 1 {
		t.Errorf("calls = %q, want the list only", r.fake.calls)
	}
}

func TestModelsRmRefusesANameOfTwoModels(t *testing.T) {
	r := newModelsRig(t, true)
	twin := rmTern
	twin.ID, twin.Path = "basalt-tern-9b-2b3c4d5e", "/models/more/tern-9b.basalt"
	r.fake.models = append(r.fake.models, twin)
	err := r.rm("Tern 9B", false, "delete\n")
	wantModelsCode(t, err, codeModelAmbiguous)
	if !strings.Contains(err.Error(), rmTern.ID) || !strings.Contains(err.Error(), twin.ID) {
		t.Errorf("error = %v, want both IDs", err)
	}
}

func TestModelsRmKeepsTheCodeOfTheDaemon(t *testing.T) {
	for _, code := range []string{
		apitypes.CodeModelNotManaged, apitypes.CodeModelInUse, apitypes.CodeModelDownloading,
		apitypes.CodeModelPathLink, apitypes.CodeModelPathOutside, apitypes.CodeModelDeleteTooLarge,
		apitypes.CodeModelHoldsAnother, apitypes.CodeModelNotFound,
	} {
		t.Run(code, func(t *testing.T) {
			r := newModelsRig(t, true)
			r.fake.previewErr = &client.Error{Status: http.StatusConflict, Code: code, Message: "Example message."}
			err := r.rm(rmTern.ID, false, "delete\n")
			wantModelsCode(t, err, code)
			if len(r.fake.deletes) != 0 {
				t.Error("the command deleted after a refused preview")
			}
		})
	}
}

func TestModelsRmRefusesAPreviewOfAnotherModel(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.preview.Model = "gguf-other-00000000"
	wantModelsCode(t, r.rm(rmTern.ID, true, ""), codePreviewMismatch)
	if len(r.fake.deletes) != 0 {
		t.Error("the command deleted after a preview of another model")
	}
	if strings.Contains(r.out.String(), `Type "delete"`) {
		t.Errorf("output %q asks for the word after a mismatched preview", r.out.String())
	}
}

func TestModelsRmRefusesAStaleToken(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.deleteErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeModelDeleteStale, Message: "Example message."}
	wantModelsCode(t, r.rm(rmTern.ID, false, "delete\n"), apitypes.CodeModelDeleteStale)
}

func TestModelsRmNamesThePathsThatRemain(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.deleteErr = &client.Error{Status: http.StatusInternalServerError, Code: apitypes.CodeModelDeleteIncomplete,
		Message: "Example message.", Detail: map[string]any{apitypes.ModelDeleteDetailRemaining: []any{"/models/main/tern/tern-9b.gguf"}}}
	err := r.rm(rmTern.ID, false, "delete\n")
	wantModelsCode(t, err, apitypes.CodeModelDeleteIncomplete)
	if !strings.Contains(err.Error(), "Still on the disk:\n  /models/main/tern/tern-9b.gguf") {
		t.Errorf("error = %v, want the path that remains", err)
	}
}

func TestModelsRmExitsNonZeroOnARefusal(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.previewErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeModelInUse, Message: "Example message."}
	cmd := newModelsCmd(r.deps)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{"rm", rmTern.ID})
	cmd.SetIn(strings.NewReader("delete\n"))
	cmd.SetOut(&r.out)
	var stderr bytes.Buffer
	if code := exitCodeOf(cmd.Execute(), &stderr); code != ExitError {
		t.Errorf("exit code = %d, want %d", code, ExitError)
	}
	if !strings.Contains(stderr.String(), "[model_in_use]") {
		t.Errorf("stderr = %q, want the code", stderr.String())
	}
}

// serveExit returns the exit code and the code of a serve error, or -1 when
// the error is not one.
func serveExit(err error) (int, string) {
	var se serveError
	if errors.As(err, &se) {
		return se.exit, se.code
	}
	return -1, ""
}

func TestModelsRmWithTheNullDevice(t *testing.T) {
	f, err := os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := newModelsRig(t, false)
	r.deps.isTerminal = isTerminal
	err = runModelsRm(context.Background(), r.deps, rmTern.ID, false, f, &r.out)
	wantModelsCode(t, err, codeConfirmNeeded)
	if len(r.fake.calls) != 0 {
		t.Errorf("calls = %q, want none", r.fake.calls)
	}
}

func TestModelsRmWhenSporkIsStopped(t *testing.T) {
	t.Run("the connection", func(t *testing.T) {
		r := newModelsRig(t, true)
		r.deps.api = func(config.Layout) (modelsAPI, error) { return nil, client.ErrNotRunning }
		err := r.rm(rmTern.ID, true, "")
		if exit, code := serveExit(err); exit != exitNotRunning || code != codeNotRunning {
			t.Fatalf("error = %v, want exit %d and [%s]", err, exitNotRunning, codeNotRunning)
		}
	})
	t.Run("the preview", func(t *testing.T) {
		r := newModelsRig(t, true)
		r.fake.previewErr = client.ErrNotRunning
		err := r.rm(rmTern.ID, true, "")
		if exit, code := serveExit(err); exit != exitNotRunning || code != codeNotRunning {
			t.Fatalf("error = %v, want exit %d and [%s]", err, exitNotRunning, codeNotRunning)
		}
	})
}

func TestModelsRmKeepsTheReasonOfASetupError(t *testing.T) {
	r := newModelsRig(t, true)
	r.deps.api = func(config.Layout) (modelsAPI, error) {
		return nil, errors.New("read the admin token file: test")
	}
	err := r.rm(rmTern.ID, true, "")
	if err == nil || !strings.Contains(err.Error(), "read the admin token file: test") {
		t.Fatalf("error = %v, want the reason of the setup error", err)
	}
	if strings.Contains(err.Error(), "is not running") {
		t.Errorf("error = %v, must not say that Spork is not running", err)
	}
}

func TestModelsRmDeleteWithoutAnAnswer(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.deleteErr = context.DeadlineExceeded
	err := r.rm(rmTern.ID, true, "")
	if exit, code := serveExit(err); exit != exitNoAnswer || code != codeNoAnswer {
		t.Fatalf("error = %v, want exit %d and [%s]", err, exitNoAnswer, codeNoAnswer)
	}
	if !strings.Contains(err.Error(), "The delete may still run.") {
		t.Errorf("error = %v, want the words that the delete may still run", err)
	}
}

func TestModelsRmPreviewWithoutAnAnswer(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.previewErr = client.ErrNoAnswer
	err := r.rm(rmTern.ID, true, "")
	if exit, code := serveExit(err); exit != exitNoAnswer || code != codeNoAnswer {
		t.Fatalf("error = %v, want exit %d and [%s]", err, exitNoAnswer, codeNoAnswer)
	}
}

// A list or a preview that runs out of its time deletes nothing, and ends with
// exit 4 and the same words as the other commands.
func TestModelsRmWhenTheCallRunsOutOfTime(t *testing.T) {
	t.Run("the list", func(t *testing.T) {
		r := newModelsRig(t, true)
		r.fake.listErr = context.DeadlineExceeded
		err := r.rm(rmTern.ID, true, "")
		assertNoAnswerNothingDeleted(t, err, r.fake)
	})
	t.Run("the preview", func(t *testing.T) {
		r := newModelsRig(t, true)
		r.fake.previewErr = context.DeadlineExceeded
		err := r.rm(rmTern.ID, true, "")
		assertNoAnswerNothingDeleted(t, err, r.fake)
	})
}

func assertNoAnswerNothingDeleted(t *testing.T, err error, f *fakeModels) {
	t.Helper()
	if exit, code := serveExit(err); exit != exitNoAnswer || code != codeNoAnswer {
		t.Fatalf("error = %v, want exit %d and [%s]", err, exitNoAnswer, codeNoAnswer)
	}
	if !strings.Contains(err.Error(), "Nothing was deleted.") || strings.Contains(err.Error(), "deadline") {
		t.Errorf("error = %q, want the words that nothing was deleted and no Go text", err)
	}
	if len(f.deletes) != 0 {
		t.Errorf("deletes = %+v, want none", f.deletes)
	}
}

// TestModelsRmFindsAModelByItsServedNameOrShortName: a served name or a short
// name of one model deletes that model after the preview.
func TestModelsRmFindsAModelByItsServedNameOrShortName(t *testing.T) {
	for _, tc := range []struct{ name, served, alias string }{
		{name: "served name", served: "tern-served"},
		{name: "short name", alias: "tern-coder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newModelsRig(t, true)
			r.fake.models[0].ServedName, r.fake.models[0].Alias = tc.served, tc.alias
			arg := tc.served + tc.alias
			if err := r.rm(arg, true, ""); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(r.fake.calls, "POST "+rmPreviewRoute) || len(r.fake.deletes) != 1 {
				t.Errorf("calls = %q, deletes = %+v, want the preview and one delete of %s", r.fake.calls, r.fake.deletes, rmTern.ID)
			}
		})
	}
}

// TestModelsRmFindsADraftByItsServedName: a draft fits by its served name, as
// it fits by its ID.
func TestModelsRmFindsADraftByItsServedName(t *testing.T) {
	draft := apitypes.Model{ID: "gguf-heron-draft-3c4d5e6f", Name: "Heron Draft", Engine: "llamacpp", Format: "gguf",
		SizeBytes: 300 << 20, Path: "/models/main/heron-draft.gguf", Kind: apitypes.ModelKindDraft, ServedName: "heron-draft"}
	r := newModelsRig(t, true)
	r.fake.models = append(r.fake.models, draft)
	r.fake.preview.Model, r.fake.preview.Name = draft.ID, draft.Name
	if err := r.rm("heron-draft", true, ""); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v1/models",
		"POST /api/v1/library/" + draft.ID + "/delete/preview",
		"POST /api/v1/library/" + draft.ID + "/delete"}
	if !slices.Equal(r.fake.calls, want) {
		t.Errorf("calls = %q, want %q", r.fake.calls, want)
	}
}

// TestModelsRmRefusesATextThatFitsTwoModelsByDifferentNames: the served name of
// one model is the display name of another. The command deletes nothing, sends
// no preview, and lists both models.
func TestModelsRmRefusesATextThatFitsTwoModelsByDifferentNames(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.models[1].ServedName = "Tern 9B"
	err := r.rm("Tern 9B", true, "")
	wantModelsCode(t, err, codeModelAmbiguous)
	if !strings.Contains(err.Error(), rmTern.ID) || !strings.Contains(err.Error(), rmPlover.ID) {
		t.Errorf("error = %v, want both IDs", err)
	}
	if want := []string{"GET /api/v1/models"}; !slices.Equal(r.fake.calls, want) {
		t.Errorf("calls = %q, want %q: no preview and no delete", r.fake.calls, want)
	}
	if len(r.fake.deletes) != 0 {
		t.Errorf("deletes = %+v, want none", r.fake.deletes)
	}
}

// TestModelsRmRefusesASharedServedNameWhenOneModelIsLoaded: a served name that
// two models share refuses, also when one of them is loaded. The command reads
// the library only, so it makes no preview and no delete.
func TestModelsRmRefusesASharedServedNameWhenOneModelIsLoaded(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.models[0].ServedName = "tern-shared"
	r.fake.models[1].ServedName = "tern-shared"
	err := r.rm("tern-shared", true, "")
	wantModelsCode(t, err, codeModelAmbiguous)
	if want := []string{"GET /api/v1/models"}; !slices.Equal(r.fake.calls, want) {
		t.Errorf("calls = %q, want %q: no preview and no delete", r.fake.calls, want)
	}
	if len(r.fake.deletes) != 0 {
		t.Errorf("deletes = %+v, want none", r.fake.deletes)
	}
}

// TestModelsRmRefusesAShortNameThatIsTheDisplayNameOfAnother: the short name of
// one model is the display name of another. The command refuses, and makes no
// preview and no delete.
func TestModelsRmRefusesAShortNameThatIsTheDisplayNameOfAnother(t *testing.T) {
	r := newModelsRig(t, true)
	r.fake.models[0].Alias = "Plover 3B"
	err := r.rm("Plover 3B", true, "")
	wantModelsCode(t, err, codeModelAmbiguous)
	if want := []string{"GET /api/v1/models"}; !slices.Equal(r.fake.calls, want) {
		t.Errorf("calls = %q, want %q: no preview and no delete", r.fake.calls, want)
	}
	if len(r.fake.deletes) != 0 {
		t.Errorf("deletes = %+v, want none", r.fake.deletes)
	}
}
