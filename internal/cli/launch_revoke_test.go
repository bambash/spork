package cli

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
)

// keyRevokePath is the route that revokes the key that the fake creates.
const keyRevokePath = "/api/v1/gateway/keys/k-example1"

// withOneKey gives the fake a key that is already there, so that launch
// creates its own key.
func withOneKey(r *launchRig) {
	r.fake.keys = []apitypes.GatewayKey{{ID: "k-old", Name: "Older"}}
}

func TestLaunchRevokesTheKeyWhenItsContextIsCancelled(t *testing.T) {
	r := newLaunchRig(t)
	withOneKey(r)
	started := make(chan struct{})
	r.deps.environ = func() []string { return append(os.Environ(), "SPORK_LAUNCH_HELPER=sleep") }
	r.deps.lookPath = func(string) (string, error) { return os.Args[0], nil }
	r.deps.run = func(cmd *exec.Cmd) error {
		close(started)
		return cmd.Run()
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runLaunch(ctx, r.deps, "claude-code", "", []string{"-test.run=^TestLaunchHelperProcess$"}, &r.stdout, &r.stderr)
	}()
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("the tool did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("launch did not end after the cancel")
	}
	if !reflect.DeepEqual(r.fake.revoked, []string{keyRevokePath}) {
		t.Errorf("revoked = %v, want the launch key", r.fake.revoked)
	}
}

func TestLaunchRevokesTheKeyWhenTheProgramIsNotFound(t *testing.T) {
	r := newLaunchRig(t)
	withOneKey(r)
	r.deps.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	err := r.launch("claude-code", "")
	if err == nil || !strings.Contains(err.Error(), "search path") {
		t.Fatalf("launch error = %v, want the search-path sentence", err)
	}
	if !reflect.DeepEqual(r.fake.revoked, []string{keyRevokePath}) {
		t.Errorf("revoked = %v, want the launch key", r.fake.revoked)
	}
}

func TestLaunchRevokesTheKeyWhenTheProgramDoesNotStart(t *testing.T) {
	r := newLaunchRig(t)
	withOneKey(r)
	r.deps.run = func(*exec.Cmd) error { return errors.New("start failed") }
	if err := r.launch("claude-code", ""); err == nil {
		t.Fatal("launch gave no error when the program did not start")
	}
	if !reflect.DeepEqual(r.fake.revoked, []string{keyRevokePath}) {
		t.Errorf("revoked = %v, want the launch key", r.fake.revoked)
	}
}

func TestLaunchRefusesAToolWhoseFolderIsMovedByAVariable(t *testing.T) {
	r := newLaunchRig(t)
	withOneKey(r)
	r.deps.environ = func() []string {
		return []string{"CODEX_HOME=example-folder", "PATH=/example/bin"}
	}
	err := r.launch("codex", "")
	if err == nil || !strings.Contains(err.Error(), "another folder") || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("launch error = %v, want the sentence about another folder and setting it up by hand", err)
	}
	if len(r.fake.calls) != 0 || len(r.cmds) != 0 {
		t.Errorf("launch called the daemon %d times and ran the tool %d times", len(r.fake.calls), len(r.cmds))
	}
}

// dropFleet is a daemon whose fleet never lists the instances it started.
type dropFleet struct {
	launchAPI
}

func (d dropFleet) Do(ctx context.Context, method, path string, in, out any) error {
	if err := d.launchAPI.Do(ctx, method, path, in, out); err != nil {
		return err
	}
	if method == http.MethodGet && path == "/api/v1/fleet" {
		out.(*apitypes.FleetResponse).Instances = nil
	}
	return nil
}

func TestLaunchGivesUpWhenTheLoadingInstanceIsMissing(t *testing.T) {
	r := newLaunchRig(t)
	r.fake.instances = nil
	r.deps.api = func(config.Layout) (launchAPI, error) { return dropFleet{r.fake}, nil }
	err := r.launch("claude-code", launchModel)
	// The text is the one of spork load: the command cannot prove why the
	// instance is gone, so it says only that the daemon no longer lists it.
	if err == nil || !strings.Contains(err.Error(), "Spork no longer lists it. [load_missing]") {
		t.Fatalf("launch error = %v, want the missing-instance sentence", err)
	}
	if len(r.cmds) != 0 {
		t.Error("the tool ran although the model did not load")
	}
	if n := countCalls(r.fake.calls, "GET /api/v1/fleet"); n != missingLimit+1 {
		t.Errorf("the fleet was read %d times, want %d", n, missingLimit+1)
	}
}

func countCalls(calls []string, want string) int {
	n := 0
	for _, c := range calls {
		if c == want {
			n++
		}
	}
	return n
}
