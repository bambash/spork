package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
	"github.com/bambash/spork/internal/config"
)

// reportMarkdown is the report of the fake daemon. Invented.
const reportMarkdown = "## Spork device report\n\nInvented.\n"

// reportHint is what the command writes on standard error after the report.
const reportHint = "Read the report before you post it. Spork sent nothing.\n" +
	"Paste it into the form at " + reportFormURL + "\n"

// TestReportHelpNamesNoLaptop checks that the help of spork report names the
// machine, not a laptop: Spork runs on other machines too.
func TestReportHelpNamesNoLaptop(t *testing.T) {
	cmd := newReportCmd(nil)
	for _, text := range []string{cmd.Short, cmd.Long} {
		for _, word := range []string{"laptop", "Windows"} {
			if strings.Contains(text, word) {
				t.Errorf("the help of spork report names %q:\n%s", word, text)
			}
		}
	}
}

// fakeReportAPI answers the routes that spork report calls, and keeps the
// calls.
type fakeReportAPI struct {
	list    apitypes.BenchListResponse
	report  apitypes.BenchReport
	listErr error
	postErr error
	calls   []string
	// bodies are the requests of the POST calls, in order.
	bodies []apitypes.BenchReportRequest
}

func (f *fakeReportAPI) Close() {}

func (f *fakeReportAPI) Do(_ context.Context, method, path string, in, out any) error {
	f.calls = append(f.calls, method+" "+path)
	switch method + " " + path {
	case "GET /api/v1/bench":
		if f.listErr != nil {
			return f.listErr
		}
		*out.(*apitypes.BenchListResponse) = f.list
	case "POST /api/v1/bench/report":
		f.bodies = append(f.bodies, in.(apitypes.BenchReportRequest))
		if f.postErr != nil {
			return f.postErr
		}
		*out.(*apitypes.BenchReport) = f.report
	}
	return nil
}

// reportResult is what a run of the command leaves behind.
type reportResult struct {
	stdout, stderr string
	code           int
}

// runReportCmd runs spork report against a fake daemon. apiErr is the error
// of building the connection, if any.
func runReportCmd(t *testing.T, fake *fakeReportAPI, apiErr error, args ...string) reportResult {
	t.Helper()
	deps := &reportDeps{
		layout: func() (config.Layout, error) { return config.Layout{Home: t.TempDir()}, nil },
		api: func(config.Layout) (reportAPI, error) {
			if apiErr != nil {
				return nil, apiErr
			}
			return fake, nil
		},
	}
	cmd := newReportCmd(deps)
	var out, errOut bytes.Buffer
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	err := cmd.Execute()
	return reportResult{stdout: out.String(), stderr: errOut.String(), code: exitCodeOf(err, &errOut)}
}

// finishedList is a list of saved runs: a cancelled run, then two that
// finished, newest first.
func finishedList() apitypes.BenchListResponse {
	return apitypes.BenchListResponse{Results: []apitypes.BenchSummary{
		{ID: "b-2", State: apitypes.BenchCancelled},
		{ID: "b-1", State: apitypes.BenchDone},
		{ID: "b-0", State: apitypes.BenchDone},
	}}
}

func TestReportPrintsTheNewestFinishedRun(t *testing.T) {
	fake := &fakeReportAPI{list: finishedList(), report: apitypes.BenchReport{Markdown: reportMarkdown}}
	got := runReportCmd(t, fake, nil)
	if got.code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", got.code, got.stderr)
	}
	if want := []apitypes.BenchReportRequest{{Runs: []string{"b-1"}}}; !reflect.DeepEqual(fake.bodies, want) {
		t.Errorf("bodies = %v, want %v", fake.bodies, want)
	}
	if got.stdout != reportMarkdown {
		t.Errorf("stdout = %q, want the Markdown exactly", got.stdout)
	}
	if got.stderr != reportHint {
		t.Errorf("stderr = %q, want the two hint lines", got.stderr)
	}
}

func TestReportPassesEachRunFlag(t *testing.T) {
	fake := &fakeReportAPI{report: apitypes.BenchReport{Markdown: reportMarkdown}}
	got := runReportCmd(t, fake, nil, "--run", "b-1", "--run", "b-0")
	if got.code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", got.code, got.stderr)
	}
	for _, call := range fake.calls {
		if call == "GET /api/v1/bench" {
			t.Errorf("the command listed the runs with --run: %v", fake.calls)
		}
	}
	if want := []apitypes.BenchReportRequest{{Runs: []string{"b-1", "b-0"}}}; !reflect.DeepEqual(fake.bodies, want) {
		t.Errorf("bodies = %v, want %v", fake.bodies, want)
	}
}

func TestReportWithoutResultsSendsAnEmptyList(t *testing.T) {
	fake := &fakeReportAPI{report: apitypes.BenchReport{Markdown: reportMarkdown}}
	got := runReportCmd(t, fake, nil)
	if got.code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", got.code, got.stderr)
	}
	if len(fake.bodies) != 1 {
		t.Fatalf("POST calls = %d, want 1", len(fake.bodies))
	}
	body, err := json.Marshal(fake.bodies[0])
	if err != nil {
		t.Fatalf("encode the request: %v", err)
	}
	if string(body) != `{"runs":[]}` {
		t.Errorf("request body = %s, want {\"runs\":[]}", body)
	}
}

func TestReportPrintsJSON(t *testing.T) {
	answer := apitypes.BenchReport{Markdown: reportMarkdown, FormURL: "https://example.invalid/form", FormComplete: true}
	fake := &fakeReportAPI{list: finishedList(), report: answer}
	got := runReportCmd(t, fake, nil, "--json")
	if got.code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", got.code, got.stderr)
	}
	var decoded apitypes.BenchReport
	if err := json.Unmarshal([]byte(got.stdout), &decoded); err != nil {
		t.Fatalf("stdout is not a report: %v; stdout: %s", err, got.stdout)
	}
	if !reflect.DeepEqual(decoded, answer) {
		t.Errorf("decoded = %+v, want %+v", decoded, answer)
	}
	if got.stderr != "" {
		t.Errorf("stderr = %q, want nothing with --json", got.stderr)
	}
}

func TestReportWhenSporkIsNotRunning(t *testing.T) {
	got := runReportCmd(t, &fakeReportAPI{}, client.ErrNotRunning)
	if got.code != exitNotRunning {
		t.Errorf("exit code = %d, want %d", got.code, exitNotRunning)
	}
	if !strings.Contains(got.stderr, "the Spork daemon is not running") {
		t.Errorf("stderr = %q, want the words of a daemon that is not running", got.stderr)
	}
}

func TestReportWhenSporkDoesNotAnswer(t *testing.T) {
	fake := &fakeReportAPI{postErr: fmt.Errorf("send the report: %w", client.ErrNoAnswer)}
	got := runReportCmd(t, fake, nil)
	if got.code != exitNoAnswer {
		t.Errorf("exit code = %d, want %d; stderr: %s", got.code, exitNoAnswer, got.stderr)
	}
}

func TestReportKeepsTheCodeOfARefusal(t *testing.T) {
	fake := &fakeReportAPI{
		list:    finishedList(),
		postErr: &client.Error{Status: http.StatusConflict, Code: apitypes.CodeBenchNotDone, Message: "Example message."},
	}
	got := runReportCmd(t, fake, nil)
	if got.code != ExitError {
		t.Errorf("exit code = %d, want %d", got.code, ExitError)
	}
	if !strings.Contains(got.stderr, "["+apitypes.CodeBenchNotDone+"]") {
		t.Errorf("stderr = %q, want the code of the refusal in brackets", got.stderr)
	}
}
