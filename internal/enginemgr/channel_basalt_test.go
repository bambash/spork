package enginemgr

import (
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
