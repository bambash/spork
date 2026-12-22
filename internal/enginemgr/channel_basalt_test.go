package enginemgr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/basalt"
)

// TestBasaltDoctorFailure checks which install code a failing doctor gives.
// The cuBLAS answer is the real output of the doctor. The answer with the
// healthy cuBLAS check is invented.
func TestBasaltDoctorFailure(t *testing.T) {
	cublasFail := []byte(readBasaltTestdata(t, "doctor-cublas-fail.json"))
	gpuFail := []byte(`{"checks":[{"id":"gpu","status":"fail","message":"invented: GPU not found"},` +
		`{"id":"cublas","status":"ok","message":"invented: cuBLAS loaded"}]}`)
	cases := []struct {
		name     string
		platform string
		res      RunResult
		want     string
	}{
		{"cuBLAS failed", "linux-x64", RunResult{ExitCode: 1, Stdout: cublasFail}, apitypes.InstallFailureCublasNotFound},
		{"cuBLAS ok beside a failed GPU", "linux-x64", RunResult{ExitCode: 1, Stdout: gpuFail}, ""},
		{"exit code 0", "linux-x64", RunResult{ExitCode: 0, Stdout: cublasFail}, ""},
		{"Windows on Arm keeps the doctor failure", "windows-arm64", RunResult{ExitCode: 1, Stdout: cublasFail}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := basaltChannel{adapter: basalt.New(basalt.Options{GOOS: "linux"}), platform: tc.platform}
			err := c.doctorFailure(tc.res)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("doctorFailure = %v, want nil", err)
				}
				return
			}
			wantInstallCode(t, err, tc.want)
		})
	}
}

// TestUnpackRefusesAnUnknownArchiveFormat checks the stable code of an archive
// format that the install does not unpack. Nothing is written for it.
func TestUnpackRefusesAnUnknownArchiveFormat(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	budget := archiveLimits
	err := (&work{}).unpackInto(t.Context(), "sample.tar.xz", dir, &budget)
	wantInstallCode(t, err, apitypes.InstallFailureUnpack)
	if err != nil && !strings.Contains(err.Error(), "sample.tar.xz") {
		t.Errorf("message = %q, want the file name", err.Error())
	}
	if _, statErr := os.Stat(dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the folder of the unpack exists: %v", statErr)
	}
}

// TestDoctorOutputReachesTheDetail checks that the standard output of the
// doctor reaches the detail of the failure, and that it is read from a file
// beside the log.
func TestDoctorOutputReachesTheDetail(t *testing.T) {
	fx := newFixture(t)
	fx.runner.doctorExit = 1
	fx.runner.doctorStdout = []byte("an invented answer line\n")
	in := fx.installer()
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.Code != apitypes.InstallFailureDoctorFailed {
		t.Fatalf("code = %s, want doctor_failed (%s)", end.Code, end.Message)
	}
	for _, want := range []string{"an invented answer line", "an invented problem line"} {
		if !strings.Contains(end.Detail, want) {
			t.Errorf("detail %q does not hold %q", end.Detail, want)
		}
	}
	cmds := fx.runner.commands()
	if len(cmds) < 2 || !strings.HasSuffix(cmds[1].StdoutFile, "-doctor.out") {
		t.Errorf("the doctor run has no standard output file: %+v", cmds)
	}
}

// invented is one check of an invented answer of the doctor.
type invented struct{ id, status, message string }

// doctorAnswerOf returns the indented answer of "basalt doctor --json" for the
// checks, in their order.
func doctorAnswerOf(t *testing.T, checks ...invented) []byte {
	t.Helper()
	list := make([]map[string]string, 0, len(checks))
	for _, c := range checks {
		list = append(list, map[string]string{"id": c.id, "status": c.status, "message": c.message})
	}
	out, err := json.MarshalIndent(map[string]any{"checks": list}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestDoctorDetailNamesTheFailedCheck checks that a failed check starts the
// detail, also when the check is above the last lines of a long answer. Only
// the failed check is named.
func TestDoctorDetailNamesTheFailedCheck(t *testing.T) {
	fx := newFixture(t)
	fx.runner.doctorExit = 1
	fx.runner.doctorStdout = doctorAnswerOf(t,
		invented{"driver", "fail", "an invented driver problem"},
		invented{"gpu", "ok", "invented"}, invented{"ram", "ok", "invented"}, invented{"python", "ok", "invented"},
		invented{"port", "ok", "invented"}, invented{"cublas", "ok", "invented"}, invented{"disk", "ok", "invented"})
	in := fx.installer()
	in.scrub = makeScrubber(fx.layout.Home, `C:\Users\Ana Example`)
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if end.Code != apitypes.InstallFailureDoctorFailed {
		t.Fatalf("code = %s, want doctor_failed", end.Code)
	}
	if !strings.HasPrefix(end.Detail, "Failed check driver: an invented driver problem") {
		t.Errorf("the detail does not start with the failed check")
	}
	if !strings.Contains(end.Detail, "an invented problem line") {
		t.Errorf("the detail does not hold the last line of the output")
	}
	if n := strings.Count(end.Detail, "Failed check"); n != 1 {
		t.Errorf("the detail names %d failed checks, want 1", n)
	}
}

// TestDoctorFailureHoldsNoUserFolder checks that a user folder in the message
// of a failed check, and in another field of the answer, is not in the detail
// or in the log tail. The answer is marshalled, so its separators are escaped.
func TestDoctorFailureHoldsNoUserFolder(t *testing.T) {
	fx := newFixture(t)
	fx.runner.doctorExit = 1
	answer, err := json.MarshalIndent(map[string]any{"checks": []map[string]string{{
		"id": "driver", "status": "fail",
		"message": "invented driver problem in " + filepath.Join(fx.layout.Home, "bin") + ` and C:\Users\Ben Other\x`,
		"path":    `C:\Users\Ben Other\x`,
	}}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	fx.runner.doctorStdout = answer
	in := fx.installer()
	in.scrub = makeScrubber(fx.layout.Home, `C:\Users\Ana Example`)
	if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
		t.Fatal(err)
	}
	end := fx.wait()
	if strings.Contains(end.Detail, "Ben Other") || strings.Contains(strings.Join(end.LogTail, "\n"), "Ben Other") {
		t.Errorf("the detail or the log tail holds a user folder")
	}
	if !strings.Contains(end.Detail, "<spork home>") {
		t.Errorf("the detail does not hold the Spork home in its short form")
	}
}

// TestDoctorThatDoesNotEndKeepsItsOutput checks the detail of a doctor that
// timed out, or that ended with an unknown exit. The output so far must reach
// the detail.
func TestDoctorThatDoesNotEndKeepsItsOutput(t *testing.T) {
	failedGPU := doctorAnswerOf(t, invented{"gpu", "fail", "invented gpu problem"})
	cases := []struct {
		name   string
		err    error
		answer []byte
		code   string
		holds  []string
		absent []string
	}{
		{name: "timed out with an answer line", err: ErrRunTimeout, answer: []byte("an invented answer line\n"),
			code: apitypes.InstallFailureDoctorTimedOut, holds: []string{"an invented answer line"}},
		{name: "timed out with a complete answer and a failed GPU", err: ErrRunTimeout, answer: failedGPU,
			code: apitypes.InstallFailureDoctorTimedOut, holds: []string{"Failed check gpu: invented gpu problem"}},
		{name: "timed out with an answer cut in the middle", err: ErrRunTimeout,
			answer: []byte(`{"checks":[{"id":"gpu","status":"fail","mes`), code: apitypes.InstallFailureDoctorTimedOut,
			holds: []string{"cuBLAS: an invented problem line"}, absent: []string{"Failed check"}},
		{name: "unknown exit with an answer line", err: errors.New("an invented unknown exit"),
			answer: []byte("an invented answer line\n"), code: apitypes.InstallFailureDoctorFailed,
			holds: []string{"an invented answer line"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.runner.doctorErr = tc.err
			fx.runner.doctorStdout = tc.answer
			in := fx.installer()
			in.scrub = makeScrubber(fx.layout.Home, `C:\Users\Ana Example`)
			if _, err := in.Install(t.Context(), "basalt", apitypes.EngineInstallRequest{Version: testVersion}); err != nil {
				t.Fatal(err)
			}
			end := fx.wait()
			if end.Code != tc.code {
				t.Fatalf("code = %s, want %s", end.Code, tc.code)
			}
			for _, want := range tc.holds {
				if !strings.Contains(end.Detail, want) {
					t.Errorf("case %q: the detail does not hold the wanted line", tc.name)
				}
			}
			for _, bad := range tc.absent {
				if strings.Contains(end.Detail, bad) {
					t.Errorf("case %q: the detail holds an unwanted line", tc.name)
				}
			}
		})
	}
}
