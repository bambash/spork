package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// The fixtures of spork pull. The repository, the commit, the download and the
// folder are invented. The folder is the one that no output may hold.
const (
	pullCommit  = "0123456789abcdef0123456789abcdef01234567"
	pullCommit2 = "89abcdef0123456789abcdef0123456789abcdef"
	pullID      = "d-3e4f5a6b"
	pullFolder  = "/models/main/tern-9b-d3e4f5a6b"
	pullRepo    = "example/Tern-9B-Basalt"
)

// pullTernRequest is the request of the catalog variant basalt-tern-9b-q4.
var pullTernRequest = apitypes.HubDownloadRequest{Repo: pullRepo, Revision: pullCommit, Choice: "pack:tern-9b.basalt"}

// sizeOf returns a pointer to n, for the size of a choice.
func sizeOf(n int64) *int64 { return &n }

// pullCatalog returns a catalog of invented models. One variant has a source,
// one variant has none, one family has a source, and one family has none.
func pullCatalog() apitypes.Catalog {
	return apitypes.Catalog{Families: []apitypes.CatalogFamily{
		{ID: "tern-9b", Name: "Tern 9B", Variants: []apitypes.CatalogVariant{
			{ID: "basalt-tern-9b-q4", Format: "basalt_pack", Quant: "Q4_K_M", Engine: "basalt",
				Download: &apitypes.CatalogDownload{Repo: pullRepo, Revision: pullCommit, Choice: "pack:tern-9b.basalt", SizeBytes: 18 * gib}},
			{ID: "basalt-tern-9b-q8", Format: "basalt_pack", Quant: "Q8_0", Engine: "basalt"},
		}},
		{ID: "plover-3b", Name: "Plover 3B", Variants: []apitypes.CatalogVariant{
			{ID: "basalt-plover-3b-q8", Format: "gguf", Quant: "Q8_0", Engine: "basalt",
				Download: &apitypes.CatalogDownload{Repo: "example/Plover-3B-Basalt", Revision: pullCommit2, Choice: "gguf:plover-3b.Q8.gguf", SizeBytes: 2 * gib}},
		}},
		{ID: "lumen-1b", Name: "Lumen 1B", Variants: []apitypes.CatalogVariant{
			{ID: "basalt-lumen-1b-q4", Quant: "Q4_K_M", Engine: "basalt"},
		}},
	}}
}

// pullDownload returns a download of the fixture repo and choice, in a state.
func pullDownload(id string, state apitypes.HubDownloadState, folder string) apitypes.HubDownload {
	return apitypes.HubDownload{ID: id, Repo: pullRepo, Revision: "main", Commit: pullCommit,
		Choice: "pack:tern-9b.basalt", Kind: apitypes.HubChoicePack, Label: "Tern.basalt",
		Folder: folder, State: state, TotalBytes: 18 * gib, CreatedAt: testNow}
}

// pullFake returns a fake daemon with the catalog, a main models folder with
// 212 GB free, and an add that answers with a queued download.
func pullFake() *fakeHub {
	free := 212 * gib
	return &fakeHub{
		catalog:   pullCatalog(),
		storage:   apitypes.LibraryStorage{Folders: []apitypes.StorageFolder{{Path: "/models/main", Managed: true, FreeBytes: &free}}},
		addAnswer: pullDownload(pullID, apitypes.HubDownloadQueued, pullFolder),
	}
}

// pullDeps returns the dependencies of spork pull with the fake. terminal says
// whether the input is a terminal.
func pullDeps(h hubAPI, terminal bool) *hubDeps {
	deps := hubDepsWith(func(config.Layout) (hubAPI, error) { return h, nil })
	deps.isTerminal = func(any) bool { return terminal }
	return deps
}

// runPullCmd runs spork pull on the fake with the arguments.
func runPullCmd(t *testing.T, h hubAPI, terminal bool, args ...string) result {
	t.Helper()
	return runCmd(t, newPullCmd(pullDeps(h, terminal)), args...)
}

// pullJSON is the document of spork pull, as a test reads it.
type pullJSON struct {
	Download struct {
		ID    string `json:"id"`
		State string `json:"state"`
	} `json:"download"`
	Model *struct {
		ID string `json:"id"`
	} `json:"model"`
}

// stoppingHub answers the first read of the downloads and then reports that
// Spork is not running.
type stoppingHub struct {
	*fakeHub
	mu    sync.Mutex
	reads int
}

func (s *stoppingHub) HubDownloads(ctx context.Context) ([]apitypes.HubDownload, error) {
	s.mu.Lock()
	s.reads++
	n := s.reads
	s.mu.Unlock()
	if n > 1 {
		return nil, client.ErrNotRunning
	}
	return s.fakeHub.HubDownloads(ctx)
}

// repoCountingHub counts the requests that read a repo of the Hub.
type repoCountingHub struct {
	*fakeHub
	repoCalls int
}

func (c *repoCountingHub) HubRepo(ctx context.Context, repo, revision string) (apitypes.HubRepo, error) {
	c.repoCalls++
	return c.fakeHub.HubRepo(ctx, repo, revision)
}

// TestPullTargetFromTheCatalog checks which catalog download a name means: a
// variant ID, a family ID, or a family name without regard to case. A prefix
// fits nothing, and a variant or a family without a source is refused.
func TestPullTargetFromTheCatalog(t *testing.T) {
	tests := []struct {
		name, arg string
		want      apitypes.HubDownloadRequest
		code      string
	}{
		{name: "a variant ID", arg: "basalt-tern-9b-q4", want: pullTernRequest},
		{name: "a family ID takes its first variant with a source", arg: "tern-9b", want: pullTernRequest},
		{name: "a family name without regard to case", arg: "tern 9b", want: pullTernRequest},
		{name: "a prefix fits nothing", arg: "tern", code: apitypes.CodeModelNotFound},
		{name: "a variant without a source", arg: "basalt-tern-9b-q8", code: codeNoDownloadSource},
		{name: "a family without a source", arg: "lumen-1b", code: codeNoDownloadSource},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			got := runPullCmd(t, h, false, "--yes", "--no-wait", tc.arg)
			if tc.code == "" {
				got.wantCode(t, ExitOK)
				if len(h.adds) != 1 || h.adds[0] != tc.want {
					t.Errorf("adds = %+v, want one add of %+v", h.adds, tc.want)
				}
				return
			}
			got.wantCode(t, exitNotFound)
			if !strings.Contains(got.stderr, "["+tc.code+"]") {
				t.Errorf("stderr lacks the code %s:\n%s", tc.code, got.stderr)
			}
			if len(h.adds) != 0 {
				t.Errorf("adds = %+v, want none", h.adds)
			}
		})
	}
}

// pullRepoFixture returns a repository with the given choices.
func pullRepoFixture(choices ...apitypes.HubChoice) apitypes.HubRepo {
	return apitypes.HubRepo{ID: pullRepo, Revision: "main", Commit: pullCommit, Choices: choices}
}

// The choices of the repository fixture. Each has a label and a quantization.
var (
	pullChoiceQ4 = apitypes.HubChoice{ID: "gguf:tern-9b.Q4.gguf", Kind: apitypes.HubChoiceGGUF,
		Label: "Tern 9B Q4", Quant: "Q4_K_M", SizeBytes: sizeOf(5 * gib), Complete: true}
	pullChoiceQ8 = apitypes.HubChoice{ID: "gguf:tern-9b.Q8.gguf", Kind: apitypes.HubChoiceGGUF,
		Label: "Tern 9B Q8", Quant: "Q8_0", SizeBytes: sizeOf(9 * gib), Complete: true}
	pullChoicePack = apitypes.HubChoice{ID: "pack:tern-9b.basalt", Kind: apitypes.HubChoicePack,
		Label: "Tern.basalt", SizeBytes: sizeOf(18 * gib), Complete: true}
)

// TestPullTargetFromARepository checks the choice of a repository: the only
// choice needs no flag, several choices need one, and --choice matches the ID,
// then the label, then the quantization.
func TestPullTargetFromARepository(t *testing.T) {
	tests := []struct {
		name  string
		repo  apitypes.HubRepo
		args  []string
		want  apitypes.HubDownloadRequest
		exit  int
		code  string
		noAdd bool
	}{
		{name: "one choice needs no flag", repo: pullRepoFixture(pullChoicePack), args: []string{pullRepo},
			want: apitypes.HubDownloadRequest{Repo: pullRepo, Revision: pullCommit, Choice: pullChoicePack.ID}},
		{name: "several choices without a flag", repo: pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack), args: []string{pullRepo},
			exit: exitNotFound, code: codeChoiceNeeded, noAdd: true},
		{name: "--choice by ID", repo: pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack),
			args: []string{pullRepo, "--choice", "gguf:tern-9b.Q8.gguf"},
			want: apitypes.HubDownloadRequest{Repo: pullRepo, Revision: pullCommit, Choice: pullChoiceQ8.ID}},
		{name: "--choice by label without regard to case", repo: pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack),
			args: []string{pullRepo, "--choice", "tern 9b q4"},
			want: apitypes.HubDownloadRequest{Repo: pullRepo, Revision: pullCommit, Choice: pullChoiceQ4.ID}},
		{name: "--choice by quantization", repo: pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack),
			args: []string{pullRepo, "--choice", "q4_k_m"},
			want: apitypes.HubDownloadRequest{Repo: pullRepo, Revision: pullCommit, Choice: pullChoiceQ4.ID}},
		{name: "--choice that fits nothing", repo: pullRepoFixture(pullChoiceQ4, pullChoiceQ8),
			args: []string{pullRepo, "--choice", "nope"}, exit: exitNotFound, code: apitypes.CodeHubChoiceNotFound, noAdd: true},
		{name: "--choice that fits two choices in one step", repo: pullRepoFixture(
			apitypes.HubChoice{ID: "gguf:a.gguf", Label: "Dup", Quant: "Q4_K_M", Complete: true},
			apitypes.HubChoice{ID: "gguf:b.gguf", Label: "Dup", Quant: "Q8_0", Complete: true}),
			args: []string{pullRepo, "--choice", "dup"}, exit: exitNotFound, code: codeChoiceAmbiguous, noAdd: true},
		{name: "no commit, so the revision is the request", repo: apitypes.HubRepo{ID: pullRepo, Revision: "main", Choices: []apitypes.HubChoice{pullChoicePack}},
			args: []string{pullRepo},
			want: apitypes.HubDownloadRequest{Repo: pullRepo, Revision: "main", Choice: pullChoicePack.ID}},
		{name: "no choice at all", repo: pullRepoFixture(), args: []string{pullRepo},
			exit: exitNotFound, code: apitypes.CodeHubChoiceNotFound, noAdd: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			h.repo = tc.repo
			got := runPullCmd(t, h, false, append(tc.args, "--yes", "--no-wait")...)
			if tc.code == "" {
				got.wantCode(t, ExitOK)
				if len(h.adds) != 1 || h.adds[0] != tc.want {
					t.Fatalf("adds = %+v, want one add of %+v", h.adds, tc.want)
				}
				return
			}
			got.wantCode(t, tc.exit)
			if !strings.Contains(got.stderr, "["+tc.code+"]") {
				t.Errorf("stderr lacks the code %s:\n%s", tc.code, got.stderr)
			}
			if tc.noAdd && len(h.adds) != 0 {
				t.Errorf("adds = %+v, want none", h.adds)
			}
		})
	}
}

// TestPullChoiceListShowsEveryID checks that the refusal of several choices
// lists every choice, so that no ID is hidden.
func TestPullChoiceListShowsEveryID(t *testing.T) {
	var choices []apitypes.HubChoice
	for i := range listLimit + 2 {
		choices = append(choices, apitypes.HubChoice{ID: fmt.Sprintf("gguf:tern-9b.%02d.gguf", i), Label: fmt.Sprintf("Part %02d", i), Complete: true})
	}
	h := pullFake()
	h.repo = pullRepoFixture(choices...)
	got := runPullCmd(t, h, false, pullRepo, "--yes")
	got.wantCode(t, exitNotFound)
	for _, c := range choices {
		if !strings.Contains(got.stderr, c.ID) {
			t.Errorf("stderr lacks the ID %s:\n%s", c.ID, got.stderr)
		}
	}
	if strings.Contains(got.stderr, " more") {
		t.Errorf("stderr says that choices are left out:\n%s", got.stderr)
	}
}

// TestPullAmbiguousChoiceListsTheIDs checks that a --choice that fits two
// choices lists the IDs of those two, and not of the others.
func TestPullAmbiguousChoiceListsTheIDs(t *testing.T) {
	a := apitypes.HubChoice{ID: "gguf:a.gguf", Label: "Dup", Quant: "Q4_K_M", Complete: true}
	b := apitypes.HubChoice{ID: "gguf:b.gguf", Label: "Dup", Quant: "Q8_0", Complete: true}
	h := pullFake()
	h.repo = pullRepoFixture(a, b, pullChoicePack)
	got := runPullCmd(t, h, false, pullRepo, "--choice", "dup", "--yes")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, "["+codeChoiceAmbiguous+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
	for _, id := range []string{a.ID, b.ID} {
		if !strings.Contains(got.stderr, id) {
			t.Errorf("stderr lacks the ID %s:\n%s", id, got.stderr)
		}
	}
	if strings.Contains(got.stderr, pullChoicePack.ID) {
		t.Errorf("stderr lists a choice that does not fit:\n%s", got.stderr)
	}
}

// TestPullAnswersYes checks that a y at the question starts the download once,
// after the plan is printed.
func TestPullAnswersYes(t *testing.T) {
	h := pullFake()
	cmd := newPullCmd(pullDeps(h, true))
	cmd.SetIn(strings.NewReader("y\n"))
	got := runCmd(t, cmd, "basalt-tern-9b-q4", "--no-wait")
	got.wantCode(t, ExitOK)
	plan := strings.Index(got.stdout, "Download:    18 GB")
	question := strings.Index(got.stdout, "Download it? [y/N] ")
	if plan < 0 || question < plan {
		t.Errorf("stdout lacks the plan before the question:\n%s", got.stdout)
	}
	if len(h.adds) != 1 || h.adds[0] != pullTernRequest {
		t.Errorf("adds = %+v, want one add of %+v", h.adds, pullTernRequest)
	}
}

// TestPullProgressGoesToStderr checks that the progress of a wait is written to
// standard error, and that standard output holds only the result.
func TestPullProgressGoesToStderr(t *testing.T) {
	folder := pullFolder
	h := pullFake()
	h.lists = [][]apitypes.HubDownload{
		{},
		{pullDownload(pullID, apitypes.HubDownloadQueued, folder)},
		{pullDownload(pullID, apitypes.HubDownloadRunning, folder)},
		{pullDownload(pullID, apitypes.HubDownloadDone, folder)},
	}
	h.models = [][]apitypes.Model{{{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Path: folder + "/tern.basalt"}}}
	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stderr, "Downloading ") {
		t.Errorf("stderr lacks the progress:\n%s", got.stderr)
	}
	if strings.Contains(got.stdout, "Downloading") {
		t.Errorf("stdout holds the progress:\n%s", got.stdout)
	}
	if !strings.Contains(got.stdout, "Downloaded ") {
		t.Errorf("stdout lacks the result:\n%s", got.stdout)
	}
}

// busyModels answers the first silent calls of the models with no answer, and
// then like the fake.
type busyModels struct {
	*fakeHub
	silent int
	calls  int
}

func (b *busyModels) Models(ctx context.Context) ([]apitypes.Model, error) {
	b.calls++
	if b.calls <= b.silent {
		return nil, client.ErrNoAnswer
	}
	return b.fakeHub.Models(ctx)
}

// TestPullCountsASilentLookAsALook checks that a busy daemon during the look for
// the model counts as one of the looks, so that a model that is listed later is
// still found, and that five silent looks end with exit 4.
func TestPullCountsASilentLookAsALook(t *testing.T) {
	folder := pullFolder
	model := apitypes.Model{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Path: folder + "/tern.basalt"}
	t.Run("listed after two silent looks", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadDone, folder)}}
		h.models = [][]apitypes.Model{{model}}
		b := &busyModels{fakeHub: h, silent: 2}
		got := runCmd(t, newPullCmd(hubDepsWith(func(config.Layout) (hubAPI, error) { return b, nil })), "basalt-tern-9b-q4", "--yes")
		got.wantCode(t, ExitOK)
		if b.calls != 3 {
			t.Errorf("the models were read %d times, want 3", b.calls)
		}
	})
	t.Run("five silent looks", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadDone, folder)}}
		b := &busyModels{fakeHub: h, silent: 1 << 30}
		got := runCmd(t, newPullCmd(hubDepsWith(func(config.Layout) (hubAPI, error) { return b, nil })), "basalt-tern-9b-q4", "--yes")
		got.wantCode(t, exitNoAnswer)
		if !strings.Contains(got.stderr, "["+codeNoAnswer+"]") {
			t.Errorf("stderr lacks the code:\n%s", got.stderr)
		}
		if b.calls != instanceMissingLimit {
			t.Errorf("the models were read %d times, want %d", b.calls, instanceMissingLimit)
		}
	})
}

// slowRepo answers every read of a repo as if its time had run out.
type slowRepo struct{ *fakeHub }

func (s slowRepo) HubRepo(context.Context, string, string) (apitypes.HubRepo, error) {
	return apitypes.HubRepo{}, context.DeadlineExceeded
}

// TestPullRepoReadWithoutAnswer checks that a repo read that runs out of its time
// ends with exit 4 and the words of the other commands, not a raw error.
func TestPullRepoReadWithoutAnswer(t *testing.T) {
	s := slowRepo{fakeHub: pullFake()}
	got := runCmd(t, newPullCmd(hubDepsWith(func(config.Layout) (hubAPI, error) { return s, nil })), pullRepo, "--yes")
	got.wantCode(t, exitNoAnswer)
	if !strings.Contains(got.stderr, "["+codeNoAnswer+"]") || !strings.Contains(got.stderr, "did not answer within 45 seconds") {
		t.Errorf("stderr lacks the words of a missing answer:\n%s", got.stderr)
	}
	if strings.Contains(got.stderr, "talk to Spork") {
		t.Errorf("stderr holds the raw error:\n%s", got.stderr)
	}
}

// terminalInputOnly reports a terminal for the input and none for the output.
// A test then asks its question and keeps the progress line out of the output,
// since a carriage return is a control character.
func terminalInputOnly(f any) bool {
	_, isWriter := f.(io.Writer)
	return !isWriter
}

// TestPullKeepsControlCharactersOut checks that no text from the daemon or the
// catalog reaches a terminal with an escape character in it: a repository ID, a
// choice label, a family name and a failure message. It runs the question, the
// list of choices and a failed wait.
func TestPullKeepsControlCharactersOut(t *testing.T) {
	const esc = "\x1b[31m"

	t.Run("question and a failed wait", func(t *testing.T) {
		repoID := "example/Tern-9B" + esc + "-Basalt"
		choice := apitypes.HubChoice{ID: "pack:tern.basalt", Kind: apitypes.HubChoicePack,
			Label: "Tern" + esc + ".basalt", SizeBytes: sizeOf(gib), Complete: true}
		job := apitypes.HubDownload{ID: pullID, Repo: repoID, Revision: "main", Commit: pullCommit,
			Choice: choice.ID, Kind: apitypes.HubChoicePack, Label: choice.Label, Folder: pullFolder,
			State: apitypes.HubDownloadQueued, TotalBytes: gib, CreatedAt: testNow}
		failed := job
		failed.State = apitypes.HubDownloadFailed
		failed.Failure = &apitypes.HubDownloadFailure{Code: apitypes.HubFailureHubFailed, Message: "The Hub" + esc + " failed."}
		h := pullFake()
		h.repo = apitypes.HubRepo{ID: repoID, Revision: "main", Commit: pullCommit, Choices: []apitypes.HubChoice{choice}}
		h.addAnswer = job
		h.lists = [][]apitypes.HubDownload{{}, {job}, {failed}}
		deps := hubDepsWith(func(config.Layout) (hubAPI, error) { return h, nil })
		deps.isTerminal = terminalInputOnly
		cmd := newPullCmd(deps)
		cmd.SetIn(strings.NewReader("y\n"))
		got := runCmd(t, cmd, pullRepo)
		got.wantCode(t, exitFailed)
		assertNoEscape(t, got.stdout)
		assertNoEscape(t, got.stderr)
		if !strings.Contains(got.stdout, `\u001b`) || !strings.Contains(got.stderr, "did not download.") {
			t.Errorf("the run did not reach the question and the failed wait:\nstdout:\n%s\nstderr:\n%s", got.stdout, got.stderr)
		}
	})

	t.Run("list of choices", func(t *testing.T) {
		h := pullFake()
		h.repo = pullRepoFixture(
			apitypes.HubChoice{ID: "gguf:tern" + esc + ".Q4.gguf", Label: "Q4" + esc, Complete: true},
			apitypes.HubChoice{ID: "gguf:tern.Q8.gguf", Label: "Q8", Complete: true})
		got := runPullCmd(t, h, false, pullRepo, "--yes")
		got.wantCode(t, exitNotFound)
		assertNoEscape(t, got.stdout)
		assertNoEscape(t, got.stderr)
		if !strings.Contains(got.stderr, `\u001b`) {
			t.Errorf("stderr lacks the escaped ID:\n%s", got.stderr)
		}
	})

	t.Run("family name in the plan", func(t *testing.T) {
		h := pullFake()
		h.catalog.Families[0].Name = "Tern" + esc + " 9B"
		cmd := newPullCmd(pullDeps(h, true))
		cmd.SetIn(strings.NewReader("n\n"))
		got := runCmd(t, cmd, "basalt-tern-9b-q4")
		got.wantCode(t, ExitOK)
		assertNoEscape(t, got.stdout)
		assertNoEscape(t, got.stderr)
		if !strings.Contains(got.stdout, `\u001b`) || len(h.adds) != 0 {
			t.Errorf("the plan lacks the name, or a download started:\n%s", got.stdout)
		}
	})
}

// TestPullNeedsYesWithoutATerminal checks that a command without a terminal and
// without --yes is refused before any request.
func TestPullNeedsYesWithoutATerminal(t *testing.T) {
	deps := hubDepsWith(func(config.Layout) (hubAPI, error) {
		t.Fatal("the command reached the daemon")
		return nil, nil
	})
	got := runCmd(t, newPullCmd(deps), "basalt-tern-9b-q4")
	got.wantCode(t, ExitError)
	if !strings.Contains(got.stderr, "["+codeConfirmNeeded+"]") {
		t.Errorf("stderr lacks the code %s:\n%s", codeConfirmNeeded, got.stderr)
	}
}

// TestPullStartsNothingAfterANo checks that an empty line, n and the end of the
// input each stop the command after the plan. Nothing is downloaded.
func TestPullStartsNothingAfterANo(t *testing.T) {
	for _, input := range []string{"\n", "n\n", ""} {
		h := pullFake()
		cmd := newPullCmd(pullDeps(h, true))
		cmd.SetIn(strings.NewReader(input))
		got := runCmd(t, cmd, "basalt-tern-9b-q4")
		got.wantCode(t, ExitOK)
		for _, want := range []string{"Download:    18 GB", "Free space:", "Nothing was downloaded."} {
			if !strings.Contains(got.stdout, want) {
				t.Errorf("input %q: stdout lacks %q:\n%s", input, want, got.stdout)
			}
		}
		if len(h.adds) != 0 {
			t.Errorf("input %q: adds = %+v, want none", input, h.adds)
		}
	}
}

// TestPullRefusesWithoutSpace checks that the daemon's refusal of a full disk
// ends the command with 6 and its code, and that there is no wait.
func TestPullRefusesWithoutSpace(t *testing.T) {
	h := pullFake()
	h.addErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeHubNoSpace,
		Message: "Spork keeps 2 GB free, and this download leaves less."}
	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, exitRefused)
	if !strings.Contains(got.stderr, "["+apitypes.CodeHubNoSpace+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
	if h.listCalls != 1 {
		t.Errorf("the downloads were read %d times, want 1: the command must not wait", h.listCalls)
	}
}

// TestPullWithoutAModelsFolder checks that a daemon without a main models
// folder ends the command with 6, before any add.
func TestPullWithoutAModelsFolder(t *testing.T) {
	h := pullFake()
	h.storage = apitypes.LibraryStorage{}
	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, exitRefused)
	if !strings.Contains(got.stderr, "["+apitypes.CodeHubNoModelsFolder+"]") {
		t.Errorf("stderr lacks the code:\n%s", got.stderr)
	}
	if len(h.adds) != 0 {
		t.Errorf("adds = %+v, want none", h.adds)
	}
}

// TestPullWaitsUntilTheModelIsListed checks that the command waits through the
// queue and the run, and then looks for the model until the list shows it. It
// fails if the command stops at done.
func TestPullWaitsUntilTheModelIsListed(t *testing.T) {
	folder := "/models/main/tern-9b-d3e4f5a6b"
	h := pullFake()
	h.lists = [][]apitypes.HubDownload{
		{},
		{pullDownload(pullID, apitypes.HubDownloadQueued, folder)},
		{pullDownload(pullID, apitypes.HubDownloadRunning, folder)},
		{pullDownload(pullID, apitypes.HubDownloadDone, folder)},
	}
	model := apitypes.Model{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Kind: apitypes.ModelKindModel,
		Path: filepath.Join(folder, "tern.basalt")}
	h.models = [][]apitypes.Model{{}, {model}}

	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, "Load it with spork load "+model.ID+".") {
		t.Errorf("stdout lacks the model ID:\n%s", got.stdout)
	}
	if h.modelsCalls != 2 {
		t.Errorf("the models were read %d times, want 2", h.modelsCalls)
	}
}

// TestPullEnds checks the end of a wait: each state that ends it, the code and
// the text of its refusal, and a daemon that stops during the wait.
func TestPullEnds(t *testing.T) {
	folder := pullFolder
	tests := []struct {
		name string
		job  apitypes.HubDownload
		code string
		text string
	}{
		{name: "failed with a code", code: apitypes.HubFailureHashMismatch, text: "did not download.",
			job: func() apitypes.HubDownload {
				j := pullDownload(pullID, apitypes.HubDownloadFailed, folder)
				j.Failure = &apitypes.HubDownloadFailure{Code: apitypes.HubFailureHashMismatch,
					Message: "The file in " + folder + " does not match the Hub."}
				return j
			}()},
		{name: "failed without a code", code: codeDownloadFailed, text: "did not download.",
			job: pullDownload(pullID, apitypes.HubDownloadFailed, folder)},
		{name: "cancelled", code: codeDownloadCancelled, text: "was canceled.",
			job: pullDownload(pullID, apitypes.HubDownloadCancelled, folder)},
		{name: "paused", code: codeDownloadPaused, text: "is paused. Resume it with spork downloads resume " + pullID + ".",
			job: pullDownload(pullID, apitypes.HubDownloadPaused, folder)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			h.lists = [][]apitypes.HubDownload{{}, {tc.job}}
			got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
			got.wantCode(t, exitFailed)
			if !strings.Contains(got.stderr, "["+tc.code+"]") || !strings.Contains(got.stderr, tc.text) {
				t.Errorf("stderr lacks %q or the code %s:\n%s", tc.text, tc.code, got.stderr)
			}
			if tc.job.State == apitypes.HubDownloadFailed && !strings.Contains(got.stderr, "Go on with spork downloads retry "+pullID+".") {
				t.Errorf("stderr lacks the next step:\n%s", got.stderr)
			}
		})
	}

	t.Run("not listed for five looks", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}}
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
		got.wantCode(t, exitFailed)
		if !strings.Contains(got.stderr, "["+codeDownloadMissing+"]") {
			t.Errorf("stderr lacks the code:\n%s", got.stderr)
		}
	})

	t.Run("daemon stopped during the wait", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadRunning, folder)}}
		s := &stoppingHub{fakeHub: h}
		deps := hubDepsWith(func(config.Layout) (hubAPI, error) { return s, nil })
		got := runCmd(t, newPullCmd(deps), "basalt-tern-9b-q4", "--yes")
		got.wantCode(t, exitNotRunning)
		if !strings.Contains(got.stderr, "Spork stopped while") || !strings.Contains(got.stderr, "["+codeNotRunning+"]") {
			t.Errorf("stderr lacks the stop:\n%s", got.stderr)
		}
	})
}

// TestPullInterruptLeavesTheDownload checks that a Ctrl+C ends the wait with
// 130 and the text that names the next step, and sends no action to the
// daemon.
func TestPullInterruptLeavesTheDownload(t *testing.T) {
	h := pullFake()
	h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)}}
	deps := pullDeps(h, false)
	interrupt := make(chan struct{}, 1)
	interrupt <- struct{}{}
	deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
	deps.poll = time.Hour

	got := runCmd(t, newPullCmd(deps), "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, exitInterrupted)
	if !strings.Contains(got.stderr, "Stopped waiting. Spork goes on downloading") ||
		!strings.Contains(got.stderr, "spork downloads cancel "+pullID) {
		t.Errorf("stderr lacks the text of the interrupt:\n%s", got.stderr)
	}
	if acts := h.sentActions(); len(acts) != 0 {
		t.Errorf("actions = %v, want none", acts)
	}
}

// TestPullJoinsADownload checks that a download in progress is joined without a
// question and without an add. A paused or a failed one is refused with the
// next command.
func TestPullJoinsADownload(t *testing.T) {
	t.Run("running, with no wait", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)}}
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes", "--no-wait")
		got.wantCode(t, ExitOK)
		if !strings.Contains(got.stdout, "is downloading already.") {
			t.Errorf("stdout lacks the join:\n%s", got.stdout)
		}
		if len(h.adds) != 0 {
			t.Errorf("adds = %+v, want none", h.adds)
		}
	})
	t.Run("running, then done with its model", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{
			{pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)},
			{pullDownload(pullID, apitypes.HubDownloadDone, pullFolder)},
		}
		h.models = [][]apitypes.Model{{{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Path: pullFolder + "/tern.basalt"}}}
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
		got.wantCode(t, ExitOK)
		if len(h.adds) != 0 {
			t.Errorf("adds = %+v, want none", h.adds)
		}
	})
	for _, tc := range []struct {
		name  string
		state apitypes.HubDownloadState
		text  string
	}{
		{name: "paused", state: apitypes.HubDownloadPaused, text: "is paused. Resume it with spork downloads resume " + pullID + "."},
		{name: "failed", state: apitypes.HubDownloadFailed, text: "failed. Go on with spork downloads retry " + pullID + "."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			h.lists = [][]apitypes.HubDownload{{pullDownload(pullID, tc.state, pullFolder)}}
			got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
			got.wantCode(t, exitRefused)
			if !strings.Contains(got.stderr, tc.text) || !strings.Contains(got.stderr, "["+apitypes.CodeHubDownloadExists+"]") {
				t.Errorf("stderr lacks the next step:\n%s", got.stderr)
			}
			if len(h.adds) != 0 {
				t.Errorf("adds = %+v, want none", h.adds)
			}
		})
	}
}

// TestPullIsDoneAlready checks that a download that is done, with its model in
// the list, ends with 0 and adds nothing.
func TestPullIsDoneAlready(t *testing.T) {
	h := pullFake()
	h.lists = [][]apitypes.HubDownload{{pullDownload(pullID, apitypes.HubDownloadDone, pullFolder)}}
	h.models = [][]apitypes.Model{{{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Path: pullFolder + "/tern.basalt"}}}
	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, ExitOK)
	if !strings.Contains(got.stdout, "is already installed as basalt-tern-9b-q4-1a2b3c4d.") {
		t.Errorf("stdout lacks the installed model:\n%s", got.stdout)
	}
	if len(h.adds) != 0 {
		t.Errorf("adds = %+v, want none", h.adds)
	}
}

// TestPullRetriesACancelledFolder checks that a folder left by a cancelled
// download names the next step, and that the refusal of the folder holds no
// path.
func TestPullRetriesACancelledFolder(t *testing.T) {
	h := pullFake()
	h.lists = [][]apitypes.HubDownload{{pullDownload(pullID, apitypes.HubDownloadCancelled, pullFolder)}}
	h.addErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeHubFolderRefused,
		Message: "The folder " + pullFolder + " exists already."}
	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, exitRefused)
	if !strings.Contains(got.stderr, "still there. Go on with spork downloads retry "+pullID+", or remove them") {
		t.Errorf("stderr lacks the next step:\n%s", got.stderr)
	}
	if strings.Contains(got.stderr, "/models/main") {
		t.Errorf("stderr holds a path:\n%s", got.stderr)
	}
}

// TestPullPrintsNoPath checks that no output holds the folder of a download,
// with or without --json: not in a refusal, nor in the failure of a wait.
func TestPullPrintsNoPath(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		args := []string{"basalt-tern-9b-q4", "--yes"}
		if asJSON {
			args = append(args, "--json")
		}

		h := pullFake()
		h.addErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeHubFolderRefused,
			Message: "The folder " + pullFolder + " exists already."}
		got := runPullCmd(t, h, false, args...)
		got.wantCode(t, exitRefused)
		assertNoFolder(t, got)

		h = pullFake()
		failed := pullDownload(pullID, apitypes.HubDownloadFailed, pullFolder)
		failed.Failure = &apitypes.HubDownloadFailure{Code: apitypes.HubFailureNoSpace,
			Message: "The disk ran out of space in " + pullFolder + "."}
		h.lists = [][]apitypes.HubDownload{{}, {failed}}
		got = runPullCmd(t, h, false, args...)
		got.wantCode(t, exitFailed)
		assertNoFolder(t, got)
	}
}

// assertNoFolder checks that neither stream of a run holds the invented folder.
func assertNoFolder(t *testing.T, got result) {
	t.Helper()
	for _, text := range []string{got.stdout, got.stderr} {
		if strings.Contains(text, "/models/main") || strings.Contains(text, "tern-9b-d3e4f5a6b") {
			t.Errorf("output holds a path:\n%s", text)
		}
	}
}

// TestPullJSON checks that --json writes one document on standard output for a
// success, a --no-wait, a failure and an interrupt, and nothing for a refusal.
func TestPullJSON(t *testing.T) {
	parse := func(t *testing.T, stdout string) pullJSON {
		t.Helper()
		var doc pullJSON
		if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
			t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout)
		}
		return doc
	}

	t.Run("success", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadDone, pullFolder)}}
		h.models = [][]apitypes.Model{{{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Path: pullFolder + "/tern.basalt"}}}
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes", "--json")
		got.wantCode(t, ExitOK)
		doc := parse(t, got.stdout)
		if doc.Download.ID != pullID || doc.Download.State != "done" || doc.Model == nil || doc.Model.ID != "basalt-tern-9b-q4-1a2b3c4d" {
			t.Errorf("document = %+v", doc)
		}
	})
	t.Run("no wait", func(t *testing.T) {
		h := pullFake()
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes", "--no-wait", "--json")
		got.wantCode(t, ExitOK)
		doc := parse(t, got.stdout)
		if doc.Download.ID != pullID || doc.Model != nil {
			t.Errorf("document = %+v, want the download and no model", doc)
		}
	})
	t.Run("failure", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadCancelled, pullFolder)}}
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes", "--json")
		got.wantCode(t, exitFailed)
		if doc := parse(t, got.stdout); doc.Download.State != "cancelled" {
			t.Errorf("document = %+v, want the cancelled download", doc)
		}
	})
	t.Run("interrupt", func(t *testing.T) {
		h := pullFake()
		h.lists = [][]apitypes.HubDownload{{}, {pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)}}
		deps := pullDeps(h, false)
		interrupt := make(chan struct{}, 1)
		interrupt <- struct{}{}
		deps.interrupts = func() (<-chan struct{}, func()) { return interrupt, func() {} }
		deps.poll = time.Hour
		got := runCmd(t, newPullCmd(deps), "basalt-tern-9b-q4", "--yes", "--json")
		got.wantCode(t, exitInterrupted)
		if doc := parse(t, got.stdout); doc.Download.State != "running" {
			t.Errorf("document = %+v, want the running download", doc)
		}
	})
	t.Run("refusal prints nothing", func(t *testing.T) {
		h := pullFake()
		h.addErr = &client.Error{Status: http.StatusConflict, Code: apitypes.CodeHubNoSpace, Message: "No space."}
		got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes", "--json")
		got.wantCode(t, exitRefused)
		if got.stdout != "" {
			t.Errorf("stdout = %q, want nothing", got.stdout)
		}
	})
}

// TestPullLine checks the two forms of the progress line, the speed that is
// left out at 0, and that a log gets at most ten lines for a hundred looks.
func TestPullLine(t *testing.T) {
	job := pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)
	job.TotalBytes = 18 * gib
	job.DoneBytes = 18 * gib * 42 / 100
	job.BytesPerSecond = 93000000
	name := downloadName(job)

	want := fmt.Sprintf("Downloading %s: 41%%, %s of %s, %s/s", name,
		bytesText(job.DoneBytes), bytesText(job.TotalBytes), bytesText(int64(job.BytesPerSecond)))
	if got := pullLine(job, true); got != want {
		t.Errorf("terminal line = %q, want %q", got, want)
	}

	job.BytesPerSecond = 0
	if got := pullLine(job, true); strings.Contains(got, "/s") {
		t.Errorf("terminal line with no speed = %q, want no speed", got)
	}

	if got, want := pullLine(job, false), fmt.Sprintf("Downloading %s: 40%% of %s", name, bytesText(job.TotalBytes)); got != want {
		t.Errorf("log line = %q, want %q", got, want)
	}

	queued := pullDownload(pullID, apitypes.HubDownloadQueued, pullFolder)
	if got := pullLine(queued, false); got != "Waiting for another download to end." {
		t.Errorf("queued line = %q", got)
	}

	var out strings.Builder
	prog := &progressWriter{w: &out, terminal: false}
	for i := range 100 {
		step := pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)
		step.TotalBytes = 100
		step.DoneBytes = int64(i)
		prog.show(pullLine(step, false))
	}
	if lines := strings.Count(out.String(), "\n"); lines > 10 {
		t.Errorf("a log got %d lines for a hundred looks, want at most 10:\n%s", lines, out.String())
	}
}

// TestModelInFolder checks which models lie inside a download's folder: a
// model in the folder, the folder itself, and not a model beside it, in a
// folder whose name starts the same way, or with no path.
func TestModelInFolder(t *testing.T) {
	folder := filepath.Join("models", "main", "tern-9b-d1")
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "in the folder", path: filepath.Join(folder, "tern.basalt"), want: true},
		{name: "the folder itself", path: folder, want: true},
		{name: "beside the folder", path: filepath.Join("models", "main", "plover.gguf")},
		{name: "in a folder whose name starts the same way", path: filepath.Join("models", "main", "tern-9b-d1a2b3c4d", "tern.basalt")},
		{name: "no path", path: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := modelInFolder([]apitypes.Model{{ID: "m", Path: tc.path}}, folder)
			if ok != tc.want {
				t.Errorf("modelInFolder(%q) = %v, want %v", tc.path, ok, tc.want)
			}
		})
	}
	if _, ok := modelInFolder([]apitypes.Model{{ID: "m", Path: filepath.Join(folder, "x")}}, ""); ok {
		t.Error("an empty folder holds a model")
	}
}

// TestPullCompletion checks the first argument: the variants of the catalog that
// have a source, with their family and quantization. It asks for no repo, and
// it completes nothing when Spork does not run.
func TestPullCompletion(t *testing.T) {
	h := &repoCountingHub{fakeHub: pullFake()}
	deps := pullDeps(h, false)
	entries, directive := completePull(deps)(newPullCmd(deps), nil, "")
	if directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("directive = %v, want no file completion", directive)
	}
	want := []string{"basalt-tern-9b-q4\tTern 9B Q4_K_M", "basalt-plover-3b-q8\tPlover 3B Q8_0"}
	if strings.Join(entries, "|") != strings.Join(want, "|") {
		t.Errorf("entries = %q, want %q", entries, want)
	}
	if h.repoCalls != 0 {
		t.Errorf("the completion asked the Hub for %d repos, want none", h.repoCalls)
	}

	down := hubDepsWith(func(config.Layout) (hubAPI, error) { return nil, errors.New("down") })
	if got, _ := completePull(down)(newPullCmd(down), nil, ""); len(got) != 0 {
		t.Errorf("entries with Spork down = %q, want none", got)
	}
	if got, _ := completePull(deps)(newPullCmd(deps), []string{"x"}, ""); len(got) != 0 {
		t.Errorf("entries for the second argument = %q, want none", got)
	}
}

// TestPullUsage checks that no MODEL, two MODELs, and --choice with a catalog
// name are usage errors, with exit 2 and no request.
func TestPullUsage(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "no MODEL", args: []string{"--yes"}},
		{name: "two MODELs", args: []string{"basalt-tern-9b-q4", "basalt-plover-3b-q8", "--yes"}},
		{name: "--choice with a catalog name", args: []string{"basalt-tern-9b-q4", "--choice", "q4", "--yes"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			got := runPullCmd(t, h, false, tc.args...)
			got.wantCode(t, ExitUsage)
			if h.listCalls != 0 || len(h.adds) != 0 {
				t.Errorf("the daemon was called: lists %d, adds %v", h.listCalls, h.adds)
			}
		})
	}
}

// TestPullAgainstDemoDaemon checks that the demo daemon has no downloads: its
// route answers that the feature is not available, with exit 1.
func TestPullAgainstDemoDaemon(t *testing.T) {
	startTestDaemon(t)
	got := runCmd(t, newPullCmd(nil), pullRepo, "--yes")
	got.wantCode(t, ExitError)
	if !strings.Contains(got.stderr, "["+apitypes.CodeNotAvailable+"]") {
		t.Errorf("stderr lacks the code %s:\n%s", apitypes.CodeNotAvailable, got.stderr)
	}
}

// TestPullJoinShowsTheRealPercent: a download that is joined shows its real
// percent in the first line of a log, and the later lines come in steps of ten
// that never go back. The first line never says 0% for a download at 7%.
func TestPullJoinShowsTheRealPercent(t *testing.T) {
	h := pullFake()
	running := func(done int64) apitypes.HubDownload {
		d := pullDownload(pullID, apitypes.HubDownloadRunning, pullFolder)
		d.TotalBytes = 100
		d.DoneBytes = done
		return d
	}
	h.lists = [][]apitypes.HubDownload{
		{running(7)}, {running(8)}, {running(12)},
		{pullDownload(pullID, apitypes.HubDownloadDone, pullFolder)},
	}
	h.models = [][]apitypes.Model{{{ID: "basalt-tern-9b-q4-1a2b3c4d", Name: "Tern 9B", Path: pullFolder + "/tern.basalt"}}}
	got := runPullCmd(t, h, false, "basalt-tern-9b-q4", "--yes")
	got.wantCode(t, ExitOK)
	var shown []int
	for _, m := range regexp.MustCompile(`: (\d+)%`).FindAllStringSubmatch(got.stderr, -1) {
		n, _ := strconv.Atoi(m[1])
		shown = append(shown, n)
	}
	if len(shown) == 0 || shown[0] == 0 {
		t.Fatalf("first line shows %v, want the real percent of the download:\n%s", shown, got.stderr)
	}
	for i := 1; i < len(shown); i++ {
		if shown[i] < shown[i-1] {
			t.Errorf("percent goes back: %v", shown)
		}
	}
}

// TestChoiceLinesAreInColumns: the sizes of the choices start at one column,
// whatever the length of the IDs.
func TestChoiceLinesAreInColumns(t *testing.T) {
	short, long := 1*gib, 18*gib
	text := choiceLines([]apitypes.HubChoice{
		{ID: "pack:a.basalt", SizeBytes: &short},
		{ID: "pack:example-long-name-q4.basalt", SizeBytes: &long},
	})
	var starts []int
	for _, line := range strings.Split(strings.TrimPrefix(text, "\n"), "\n") {
		size := bytesText(short)
		if strings.Contains(line, bytesText(long)) {
			size = bytesText(long)
		}
		starts = append(starts, strings.Index(line, size))
	}
	if len(starts) != 2 || starts[0] != starts[1] || starts[0] < 0 {
		t.Errorf("size columns = %v, want the same column for both choices:\n%s", starts, text)
	}
}
