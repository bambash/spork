package basalt

import (
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// The log tails are invented. They have the shape of the lines that Basalt
// and Python write, and they hold paths and a model name that no answer may
// repeat.
func TestExitClasses(t *testing.T) {
	const secretPath = `Z:\invented-user\models\Private-Model-9B.basalt`
	cases := []struct {
		name      string
		code      int
		tail      string
		want      engine.ExitClass
		cause     string
		setting   string
		mustSay   string
		mustNotSa []string
	}{
		{"a clean exit", 0, "", engine.ExitClean, "", "", "", nil},
		{"a console break", int(uint32(0xC000013A)), "", engine.ExitClean, "", "", "", nil},
		{"a refused setting", 78, "[server] error: --kv: this model takes fp16, int8\n", engine.ExitRefusedSetting, CauseRefusedSetting, "kv", "kv", nil},
		{"a refused setting with no name", 78, "[server] the start was refused\n", engine.ExitRefusedSetting, CauseRefusedSetting, "", "refused a setting", nil},
		{"a refused setting that names memory", 78, "out of memory\n", engine.ExitRefusedSetting, CauseRefusedSetting, "", "", nil},
		{"a refused setting with a path", 78, "error: cannot use " + secretPath + " with --kv-resident\n", engine.ExitRefusedSetting, CauseRefusedSetting, "kv-resident", "", []string{"Private-Model", "invented-user", "Z:"}},
		{"a refused setting that names a path with dashes", 78, "error: invalid Z:\\data\\--odd--dir\\file\n", engine.ExitRefusedSetting, CauseRefusedSetting, "", "", []string{"odd"}},
		{"no model passed", 2, "", engine.ExitRefusedSetting, CauseNoModel, "", "No model passed", nil},
		{"the parser of the server", 2, "server.py: error: argument --max-running: invalid int value: 'x'\n", engine.ExitRefusedSetting, CauseNoModel, "max-running", "", nil},
		{"a pack that cannot be read", 2, "error: " + secretPath + ": not a basalt model file (bad magic)\n", engine.ExitRefusedSetting, CausePackUnreadable, "", "cannot read the pack", []string{"Private-Model", "invented-user"}},
		{"memory at the load", 1, "basalt load: weights 3 40\ncudaDeviceSynchronize: out of memory for the load\n", engine.ExitOutOfMemory, CauseOutOfMemory, "", "ran out of memory", nil},
		{"memory that cannot be locked", 1, "error: cannot pin 12.7 GB of RAM: free commit is 9.1 GB\n", engine.ExitOutOfMemory, CauseOutOfMemory, "", "", nil},
		{"memory with an exception code", int(int32(-1073741819)), "std::bad_alloc\n", engine.ExitOutOfMemory, CauseOutOfMemory, "", "", nil},
		{"RAM that ran out, with the expert options", 1, "[server] error: Private-Model did not load: RAM ran out loading (412 MiB free); use --resident-experts or --mmap-experts\n[server] engine log: " + secretPath + "\n[server] stopped\n", engine.ExitOutOfMemory, CauseRAMRanOut, "", "RAM ran out", []string{"412", "Private-Model", "mmap-experts"}},
		{"RAM that ran out, with a budget", 1, "basalt: error: RAM ran out loading (730 MiB free); use --resident-budget-gib 11\n", engine.ExitOutOfMemory, CauseRAMRanOut, "", "RAM ran out", []string{"730", "11"}},
		{"RAM that something else holds", 1, "basalt: error: RAM ran out loading (655 MiB free); the resident copy is only 96 MiB, so something else is holding the memory (other programs, or file pages read while loading)\n", engine.ExitOutOfMemory, CauseRAMRanOut, "", "RAM ran out", []string{"655", "96"}},
		{"a commit charge that is used up", 1, "[server] error: Private-Model did not load: commit charge used up while loading; 0.0 GiB of commit charge free out of 40.0 GiB (RAM plus page file), 24.0 GiB of RAM; make the page file larger\n", engine.ExitOutOfMemory, CauseOutOfMemory, "", "page file", []string{"Private-Model", "40.0"}},
		{"a request that waits for commit charge", 1, "basalt: commit charge used up (10 MiB free, RAM plus page file)\n", engine.ExitUnknown, "", "", "", nil},
		{"the check of the free RAM alone", 1, "basalt: RAM load check: 940 MiB available (OS fallback), 940 MiB on host, 1024 MiB required, 2048 MiB reserve\n", engine.ExitUnknown, "", "", "", nil},
		{"a later cause after the RAM line", 1, "basalt: error: RAM ran out loading (412 MiB free); use --resident-experts or --mmap-experts\naddress already in use\n", engine.ExitPortInUse, CausePortInUse, "", "", nil},
		{"a refused setting that names the RAM", 78, "RAM ran out loading (412 MiB free)\n", engine.ExitRefusedSetting, CauseRefusedSetting, "", "", nil},
		{"a missing cuBLAS library", 1, "error: cublas64_13.dll was not found\n", engine.ExitMissingLibrary, CauseCublasMissing, "", "cuBLAS", nil},
		{"a cuBLAS library that cannot be loaded", 1, "cuBLAS: cublasLt64_13.dll could not be loaded (126)\n", engine.ExitMissingLibrary, CauseCublasMissing, "", "", nil},
		{"a healthy line about cuBLAS", 1, "cuBLAS 13.5 loaded\nsomething else ended\n", engine.ExitUnknown, "", "", "", nil},
		{"a driver that is too old", 1, "CUDA error: CUDA driver version is insufficient for CUDA runtime version\n", engine.ExitMissingLibrary, CauseDriverTooOld, "", "R616", nil},
		{"a port that is taken", 1, "OSError: [WinError 10048] Only one usage of each socket address\n", engine.ExitPortInUse, CausePortInUse, "", "port", nil},
		{"a port that is taken, in another spelling", 1, "listen tcp 127.0.0.1:9: bind: address already in use\n", engine.ExitPortInUse, CausePortInUse, "", "", nil},
		{"the last cause wins", 1, "address already in use\nthen\nout of memory\n", engine.ExitOutOfMemory, CauseOutOfMemory, "", "", nil},
		{"an unknown crash", int(int32(-1073741819)), "", engine.ExitCrash, "", "", "crashed", nil},
		{"an unknown failure", 1, "the server stopped\n", engine.ExitUnknown, "", "", "nothing in its log", nil},
		{"a library that windows could not find", int(uint32(0xC0000135)), "", engine.ExitMissingLibrary, "", "", "", nil},
	}
	a := New(Options{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := a.Explain(tc.code, tc.tail)
			if got.Class != tc.want {
				t.Errorf("class = %q, want %q (%+v)", got.Class, tc.want, got)
			}
			if got.Cause != tc.cause {
				t.Errorf("cause = %q, want %q", got.Cause, tc.cause)
			}
			if got.Setting != tc.setting {
				t.Errorf("setting = %q, want %q", got.Setting, tc.setting)
			}
			if tc.mustSay != "" && !strings.Contains(got.Message, tc.mustSay) {
				t.Errorf("message %q does not hold %q", got.Message, tc.mustSay)
			}
			for _, bad := range append(tc.mustNotSa, secretPath) {
				if strings.Contains(got.Message, bad) {
					t.Errorf("message %q holds %q", got.Message, bad)
				}
			}
			if got.Class != engine.ExitClean && got.Message == "" {
				t.Error("no message")
			}
			if a.ClassifyExit(tc.code, tc.tail) != got.Class {
				t.Error("ClassifyExit differs from Explain")
			}
		})
	}
}

// A refused setting is never retried: the class says so for every log.
func TestRefusedSettingDoesNotDependOnTheLog(t *testing.T) {
	a := New(Options{})
	for _, tail := range []string{"", "out of memory", "address already in use", "driver version is insufficient", "cublas not found", "\x00\xff garbage"} {
		for _, code := range []int{78, 2} {
			if got := a.ClassifyExit(code, tail); got != engine.ExitRefusedSetting {
				t.Errorf("ClassifyExit(%d, %q) = %q", code, tail, got)
			}
		}
	}
}

func TestExitNeverNamesAnOptionThatIsNotPlain(t *testing.T) {
	a := New(Options{})
	for _, tail := range []string{
		"error: --Bad-Name is refused\n", "error: --x__y is refused\n", "error: --\u00e4 is refused\n",
		"error: x--y is refused\n", "error: --" + strings.Repeat("a", 100) + " is refused\n",
	} {
		if got := a.Explain(78, tail); got.Setting != "" {
			t.Errorf("tail %q names the setting %q", tail, got.Setting)
		}
	}
}
