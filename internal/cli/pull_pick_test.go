package cli

import (
	"bufio"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// pickFamily returns a family of invented models with the variants.
func pickFamily(id, name string, variants ...apitypes.CatalogVariant) apitypes.CatalogFamily {
	return apitypes.CatalogFamily{ID: id, Name: name, Variants: variants}
}

// pickVariant returns a variant on an engine. withSource gives it a download.
func pickVariant(id, engine string, withSource bool) apitypes.CatalogVariant {
	v := apitypes.CatalogVariant{ID: id, Quant: "Q4_K_M", Engine: engine}
	if withSource {
		v.Download = &apitypes.CatalogDownload{Repo: "example/" + id, Revision: pullCommit,
			Choice: "pack:" + id + ".basalt", SizeBytes: gib}
	}
	return v
}

// TestRecommendedPicks checks the rule of Setup: for each family, the first
// variant with a download source on the basalt engine, in the order of the
// catalog, and at most four.
func TestRecommendedPicks(t *testing.T) {
	tests := []struct {
		name     string
		families []apitypes.CatalogFamily
		want     []string
	}{
		{name: "one for each family with a basalt source",
			families: []apitypes.CatalogFamily{
				pickFamily("a", "A", pickVariant("a1", "basalt", true)),
				pickFamily("b", "B", pickVariant("b1", "basalt", true)),
			},
			want: []string{"a1", "b1"}},
		{name: "a family without a source is left out",
			families: []apitypes.CatalogFamily{
				pickFamily("a", "A", pickVariant("a1", "basalt", false)),
				pickFamily("b", "B", pickVariant("b1", "basalt", true)),
			},
			want: []string{"b1"}},
		{name: "another engine is left out",
			families: []apitypes.CatalogFamily{
				pickFamily("a", "A", pickVariant("a1", "llamacpp", true)),
				pickFamily("b", "B", pickVariant("b1", "basalt", true)),
			},
			want: []string{"b1"}},
		{name: "the first variant with a basalt source wins",
			families: []apitypes.CatalogFamily{
				pickFamily("a", "A", pickVariant("a0", "basalt", false), pickVariant("a1", "basalt", true), pickVariant("a2", "basalt", true)),
				pickFamily("b", "B", pickVariant("b1", "llamacpp", true), pickVariant("b2", "basalt", true)),
			},
			want: []string{"a1", "b2"}},
		{name: "at most four, in the order of the catalog",
			families: []apitypes.CatalogFamily{
				pickFamily("a", "A", pickVariant("a1", "basalt", true)),
				pickFamily("b", "B", pickVariant("b1", "basalt", true)),
				pickFamily("c", "C", pickVariant("c1", "basalt", true)),
				pickFamily("d", "D", pickVariant("d1", "basalt", true)),
				pickFamily("e", "E", pickVariant("e1", "basalt", true)),
				pickFamily("f", "F", pickVariant("f1", "basalt", true)),
			},
			want: []string{"a1", "b1", "c1", "d1"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := recommendedPicks(apitypes.Catalog{Families: tc.families})
			var ids []string
			for _, p := range got {
				ids = append(ids, p.variant.ID)
			}
			if strings.Join(ids, ",") != strings.Join(tc.want, ",") {
				t.Errorf("picks = %v, want %v", ids, tc.want)
			}
		})
	}
}

// pickHub is the fake daemon with its fit read replaced.
type pickHub struct {
	*fakeHub
	fit        apitypes.FitListResponse
	fitErr     error
	storageErr error
}

func (p pickHub) CatalogFit(context.Context) (apitypes.FitListResponse, error) {
	return p.fit, p.fitErr
}

func (p pickHub) LibraryStorage(ctx context.Context) (apitypes.LibraryStorage, error) {
	if p.storageErr != nil {
		return apitypes.LibraryStorage{}, p.storageErr
	}
	return p.fakeHub.LibraryStorage(ctx)
}

// runCompletion asks the command for its completions, as the shell does, and
// returns what the command writes.
func runCompletion(t *testing.T, cmd *cobra.Command, args ...string) string {
	t.Helper()
	root := &cobra.Command{Use: "spork"}
	root.AddCommand(cmd)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{cobra.ShellCompRequestCmd}, args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("completion: %v", err)
	}
	return out.String()
}

// TestPullCompletionThroughTheCommand checks that the command itself offers the
// catalog IDs that have a download source. It fails when the command does not
// set its completion.
func TestPullCompletionThroughTheCommand(t *testing.T) {
	out := runCompletion(t, newPullCmd(pullDeps(pullFake(), false)), "pull", "")
	for _, id := range []string{"basalt-tern-9b-q4", "basalt-plover-3b-q8"} {
		if !strings.Contains(out, id) {
			t.Errorf("completion lacks %s:\n%s", id, out)
		}
	}
	if strings.Contains(out, "basalt-tern-9b-q8") {
		t.Errorf("completion offers a variant without a source:\n%s", out)
	}
}

// TestDownloadsCompletionThroughTheCommand checks that pause offers the
// downloads that it fits, through the command.
func TestDownloadsCompletionThroughTheCommand(t *testing.T) {
	h := &fakeHub{lists: [][]apitypes.HubDownload{fixtureDownloads()}}
	out := runCompletion(t, newDownloadsCmd(fakeHubDeps(h)), "downloads", "pause", "")
	if !strings.Contains(out, dRunning) {
		t.Errorf("completion lacks the running download %s:\n%s", dRunning, out)
	}
	if strings.Contains(out, dPaused) {
		t.Errorf("completion offers a paused download to pause:\n%s", out)
	}
}

// TestPullPickRefusesBeforeTheList checks that a daemon that cannot download
// refuses before the list is printed, with its code and exit 1.
func TestPullPickRefusesBeforeTheList(t *testing.T) {
	h := pickHub{fakeHub: pullFake(), storageErr: &client.Error{Status: 503, Code: apitypes.CodeNotAvailable,
		Message: "not available"}}
	got := runPullWithInput(t, h, "1\n")
	got.wantCode(t, ExitError)
	if strings.Contains(got.stdout, "Recommended models") {
		t.Errorf("the list was printed before the refusal:\n%s", got.stdout)
	}
	if !strings.Contains(got.stderr, "["+apitypes.CodeNotAvailable+"]") {
		t.Errorf("stderr lacks the code %s:\n%s", apitypes.CodeNotAvailable, got.stderr)
	}
	if len(h.adds) != 0 {
		t.Errorf("adds = %+v, want none", h.adds)
	}
}

// runPullWithInput runs spork pull on the fake, with the input as the answers.
// The input is a terminal.
func runPullWithInput(t *testing.T, h hubAPI, input string, args ...string) result {
	t.Helper()
	cmd := newPullCmd(pullDeps(h, true))
	cmd.SetIn(strings.NewReader(input))
	return runCmd(t, cmd, args...)
}

// lineStarting returns the line of the output that starts with the prefix,
// after its spaces.
func lineStarting(out, prefix string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			return line
		}
	}
	return ""
}

// TestPullOffersTheRecommendedModels checks that the second model of the list
// is downloaded after its number and a yes, from one reader. A question that
// read ahead would lose the yes.
func TestPullOffersTheRecommendedModels(t *testing.T) {
	h := pullFake()
	got := runPullWithInput(t, h, "2\ny\n", "--no-wait")
	got.wantCode(t, ExitOK)
	want := apitypes.HubDownloadRequest{Repo: "example/Plover-3B-Basalt", Revision: pullCommit2, Choice: "gguf:plover-3b.Q8.gguf"}
	if len(h.adds) != 1 || h.adds[0] != want {
		t.Fatalf("adds = %+v, want one add of %+v", h.adds, want)
	}
	if !strings.Contains(got.stdout, "Download it? [y/N]") {
		t.Errorf("the question is missing:\n%s", got.stdout)
	}
}

// TestPullPickStops checks that Enter, the end of the input and three answers
// that are not a number each start no download, and end with 0.
func TestPullPickStops(t *testing.T) {
	tests := []struct {
		name, input string
	}{
		{name: "Enter", input: "\n"},
		{name: "the end of the input", input: ""},
		{name: "three wrong answers", input: "9\n0\nx\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			got := runPullWithInput(t, h, tc.input, "--no-wait")
			got.wantCode(t, ExitOK)
			if len(h.adds) != 0 {
				t.Errorf("adds = %+v, want none", h.adds)
			}
			if !strings.Contains(got.stdout, "Nothing was downloaded.") {
				t.Errorf("stdout lacks the stop:\n%s", got.stdout)
			}
		})
	}
}

// TestPullPickWithoutFit checks that a failed fit read keeps the list, with a
// dash in the fit column, and that a label of the fit is shown.
func TestPullPickWithoutFit(t *testing.T) {
	t.Run("the fit read fails", func(t *testing.T) {
		h := pickHub{fakeHub: pullFake(), fitErr: context.DeadlineExceeded}
		got := runPullWithInput(t, h, "\n")
		got.wantCode(t, ExitOK)
		line := lineStarting(got.stdout, "1")
		if !strings.HasSuffix(strings.TrimSpace(line), "-") {
			t.Errorf("fit column is not a dash: %q\n%s", line, got.stdout)
		}
	})
	t.Run("the fit label is shown", func(t *testing.T) {
		fits := apitypes.FitLabelFits
		h := pickHub{fakeHub: pullFake(), fit: apitypes.FitListResponse{Models: []apitypes.FitListEntry{
			{Model: "basalt-tern-9b-q4", Label: &fits},
		}}}
		got := runPullWithInput(t, h, "\n")
		got.wantCode(t, ExitOK)
		line := lineStarting(got.stdout, "1")
		if !strings.HasSuffix(strings.TrimSpace(line), "Fits") {
			t.Errorf("fit column is not Fits: %q\n%s", line, got.stdout)
		}
	})
}

// TestPullPicksAChoice checks that a repository with three choices in a terminal
// lists them, and that the number picks the choice and starts its download.
func TestPullPicksAChoice(t *testing.T) {
	t.Run("the number picks", func(t *testing.T) {
		h := pullFake()
		h.repo = pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack)
		got := runPullWithInput(t, h, "3\ny\n", "--no-wait", pullRepo)
		got.wantCode(t, ExitOK)
		if len(h.adds) != 1 || h.adds[0] != pullTernRequest {
			t.Errorf("adds = %+v, want one add of %+v", h.adds, pullTernRequest)
		}
		if !strings.Contains(got.stdout, "pack:tern-9b.basalt") {
			t.Errorf("the choices are not listed:\n%s", got.stdout)
		}
	})
	t.Run("Enter stops", func(t *testing.T) {
		h := pullFake()
		h.repo = pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack)
		got := runPullWithInput(t, h, "\n", "--no-wait", pullRepo)
		got.wantCode(t, ExitOK)
		if len(h.adds) != 0 {
			t.Errorf("adds = %+v, want none", h.adds)
		}
	})
	t.Run("--yes asks nothing and refuses the choices", func(t *testing.T) {
		h := pullFake()
		h.repo = pullRepoFixture(pullChoiceQ4, pullChoiceQ8, pullChoicePack)
		got := runPullWithInput(t, h, "3\n", "--yes", "--no-wait", pullRepo)
		got.wantCode(t, exitNotFound)
		if !strings.Contains(got.stderr, "["+codeChoiceNeeded+"]") {
			t.Errorf("stderr lacks the code %s:\n%s", codeChoiceNeeded, got.stderr)
		}
		if len(h.adds) != 0 {
			t.Errorf("adds = %+v, want none", h.adds)
		}
	})
}

// TestPullWithoutANameNeedsATerminal checks the usage errors of a call without
// a MODEL: no terminal, --yes, and --choice. None of them calls the daemon's
// downloads.
func TestPullWithoutANameNeedsATerminal(t *testing.T) {
	tests := []struct {
		name     string
		terminal bool
		args     []string
		message  string
	}{
		{name: "no terminal", terminal: false, args: []string{}, message: "needs a MODEL when the input is not a terminal"},
		{name: "--yes", terminal: true, args: []string{"--yes"}, message: "--yes needs a MODEL"},
		{name: "--choice", terminal: true, args: []string{"--choice", "q4"}, message: "--choice needs a MODEL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := pullFake()
			got := runPullCmd(t, h, tc.terminal, tc.args...)
			got.wantCode(t, ExitUsage)
			if !strings.Contains(got.stderr, tc.message) {
				t.Errorf("stderr lacks %q:\n%s", tc.message, got.stderr)
			}
			if h.listCalls != 0 || len(h.adds) != 0 {
				t.Errorf("the daemon was called: lists %d, adds %v", h.listCalls, h.adds)
			}
		})
	}
}

// TestPullPickEscapes checks that a family name with an escape character
// prints no control character in the list.
func TestPullPickEscapes(t *testing.T) {
	const esc = "\x1b[31m"
	t.Run("the family name", func(t *testing.T) {
		h := pullFake()
		h.catalog.Families[0].Name = "Tern" + esc + " 9B"
		got := runPullWithInput(t, h, "\n")
		got.wantCode(t, ExitOK)
		assertNoEscape(t, got.stdout)
		if !strings.Contains(got.stdout, "Tern") {
			t.Errorf("the name is missing:\n%s", got.stdout)
		}
	})
	t.Run("the quantization", func(t *testing.T) {
		h := pullFake()
		h.catalog.Families[0].Variants[0].Quant = "Q4" + esc
		got := runPullWithInput(t, h, "\n")
		got.wantCode(t, ExitOK)
		assertNoEscape(t, got.stdout)
	})
	t.Run("a choice label", func(t *testing.T) {
		h := pullFake()
		choice := pullChoicePack
		choice.Label = "Tern" + esc + ".basalt"
		h.repo = pullRepoFixture(pullChoiceQ4, pullChoiceQ8, choice)
		got := runPullWithInput(t, h, "\n", pullRepo)
		got.wantCode(t, ExitOK)
		assertNoEscape(t, got.stdout)
	})
}

// TestPullPickWithNoRecommendedModel checks that a catalog with no model on the
// basalt engine refuses, with the code of an unknown model, and no download.
func TestPullPickWithNoRecommendedModel(t *testing.T) {
	h := pullFake()
	h.catalog = apitypes.Catalog{Families: []apitypes.CatalogFamily{
		pickFamily("a", "A", pickVariant("a1", "llamacpp", true)),
	}}
	got := runPullWithInput(t, h, "1\n")
	got.wantCode(t, exitNotFound)
	if !strings.Contains(got.stderr, "["+apitypes.CodeModelNotFound+"]") {
		t.Errorf("stderr lacks the code %s:\n%s", apitypes.CodeModelNotFound, got.stderr)
	}
	if len(h.adds) != 0 {
		t.Errorf("adds = %+v, want none", h.adds)
	}
}

// TestPickNumber checks the answers of a numbered list: a number from 1 to n
// is picked, Enter and the end of the input stop, and three answers that are
// not a number stop, and the fourth is not read.
func TestPickNumber(t *testing.T) {
	tests := []struct {
		name, input string
		n           int
		want        int
		ok          bool
	}{
		{name: "a number", input: "2\n", n: 3, want: 2, ok: true},
		{name: "Enter", input: "\n", n: 3},
		{name: "the end of the input", input: "", n: 3},
		{name: "a zero and then a number", input: "0\n3\n", n: 3, want: 3, ok: true},
		{name: "a number above the list", input: "9\n1\n", n: 2, want: 1, ok: true},
		{name: "three answers that are not a number", input: "9\n8\n7\n1\n", n: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := bufio.NewReader(strings.NewReader(tc.input))
			var out strings.Builder
			got, ok := pickNumber(in, &out, tc.n)
			if got != tc.want || ok != tc.ok {
				t.Errorf("pickNumber = %d, %v, want %d, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
	t.Run("a fourth answer is not read", func(t *testing.T) {
		in := bufio.NewReader(strings.NewReader("9\n8\n7\n1\n"))
		var out strings.Builder
		pickNumber(in, &out, 2)
		if rest, _ := in.ReadString('\n'); rest != "1\n" {
			t.Errorf("the rest of the input = %q, want %q", rest, "1\n")
		}
		if n := strings.Count(out.String(), "Type a number from 1 to 2."); n != maxPickTries {
			t.Errorf("hints = %d, want %d", n, maxPickTries)
		}
	})
}

// TestPullPickMarksAModelLargerThanTheFreeSpace: a pick larger than the free
// space says so, a pick that fits does not, and an unknown free space marks
// nothing. The order does not change.
func TestPullPickMarksAModelLargerThanTheFreeSpace(t *testing.T) {
	const gb = 1000 * 1000 * 1000
	big := pickFamily("example-big", "Example Big", pickVariant("example-big-q4", setupEngine, true))
	big.Variants[0].Download.SizeBytes = 18 * gb
	fit := pickFamily("example-fit", "Example Fit", pickVariant("example-fit-q4", setupEngine, true))
	fit.Variants[0].Download.SizeBytes = 12 * gb
	picks := []catalogPick{{family: big, variant: big.Variants[0]}, {family: fit, variant: fit.Variants[0]}}
	free := int64(12 * gb)

	var out strings.Builder
	printPicks(&out, picks, nil, &free)
	lines := strings.Split(out.String(), "\n")
	want := "Needs " + bytesText(18*gb) + ". The disk has " + bytesText(12*gb) + " free."
	if !strings.Contains(out.String(), want) {
		t.Errorf("output lacks the mark of the larger model:\n%s", out.String())
	}
	if strings.Count(out.String(), "Needs ") != 1 {
		t.Errorf("output marks more than the larger model:\n%s", out.String())
	}
	if !strings.Contains(lines[2], "Example Big") || !strings.Contains(lines[3], "Example Fit") {
		t.Errorf("order changed:\n%s", out.String())
	}

	out.Reset()
	printPicks(&out, picks, nil, nil)
	if strings.Contains(out.String(), "Needs ") {
		t.Errorf("unknown free space marks a model:\n%s", out.String())
	}
}
