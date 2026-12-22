package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/config"
)

func TestServeRefusesSettingsWithProblems(t *testing.T) {
	cases := map[string]struct {
		file string
		args []string
		code string
	}{
		"control port 80 from the flag":                                {"", []string{"--control-port", "80"}, config.CodePortHTTPDefault},
		"gateway port 80 from the flag":                                {"", []string{"--gateway-port=80", "--control-port=0"}, config.CodePortHTTPDefault},
		"control port 80 in the config":                                {"[control]\nport = 80\n", []string{"--gateway-port=0"}, config.CodePortHTTPDefault},
		"a port out of range":                                          {"", []string{"--control-port=70000"}, config.CodePortOutOfRange},
		"a loopback host that the gateway does not hold in the config": {"[gateway]\nhost = \"127.0.0.2\"\n", []string{"--gateway-port=0"}, config.CodeInvalidHost},
		"a gateway host with a zone in the config":                     {"[gateway]\nhost = \"fe80::1%eth0\"\nlan = true\n", []string{"--gateway-port=0"}, config.CodeInvalidHost},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			home := configHome(t)
			if tc.file != "" {
				writeConfigFile(t, home, tc.file)
			}
			code, out, errOut := run(t, append([]string{"serve"}, tc.args...)...)
			if code != ExitError {
				t.Fatalf("exit code = %d, want %d (stdout %q, stderr %q)", code, ExitError, out, errOut)
			}
			if !strings.Contains(errOut, "["+tc.code+"]") || !strings.Contains(errOut, "[invalid_config]") {
				t.Errorf("stderr = %q, want the problem %s and the code invalid_config", errOut, tc.code)
			}
			// The daemon refused before it made its folders: no lock, no run
			// file, no listener.
			if _, err := os.Stat(filepath.Join(home, "run")); err == nil {
				t.Error("the run folder exists, want none")
			}
		})
	}
}

func TestServeTakesNoArguments(t *testing.T) {
	configHome(t)
	if code, _, _ := run(t, "serve", "now"); code != ExitError && code != ExitUsage {
		t.Errorf("exit code = %d, want an error", code)
	}
}

func TestDetachedIsHidden(t *testing.T) {
	_, out, _ := run(t, "serve", "--help")
	if strings.Contains(out, detachedFlag) {
		t.Errorf("the help of serve shows the hidden flag:\n%s", out)
	}
	for _, want := range []string{"--demo", "--control-port", "--gateway-port"} {
		if !strings.Contains(out, want) {
			t.Errorf("the help of serve does not show %s", want)
		}
	}
}
