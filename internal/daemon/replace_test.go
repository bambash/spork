package daemon

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// freePortRange returns the first port of n ports in a row that are all free
// now. It asks the system for a port, and tries again when a port after it is
// taken.
func freePortRange(t *testing.T, n int) int {
	t.Helper()
	for range 50 {
		first := freePort(t)
		var lns []net.Listener
		ok := true
		for p := first; p < first+n; p++ {
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
			if err != nil {
				ok = false
				break
			}
			lns = append(lns, ln)
		}
		for _, ln := range lns {
			_ = ln.Close()
		}
		if ok {
			return first
		}
	}
	t.Fatal("no range of free ports was found")
	return 0
}

// TestDemoReplaceCutsNoReply: a reply that runs when a replacement is asked
// for ends whole. The replacement waits for it, then loads the new model. The
// client that asked for the replacement is not needed for that: the load goes
// on in the daemon.
func TestDemoReplaceCutsNoReply(t *testing.T) {
	r, a, in := demoServingPorts(t, 10, 4)
	_, br := openGatewayStream(t, r, in.ServedName, 20)

	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) < 2 {
		t.Fatalf("the demo has %d models, want two", len(models.Models))
	}
	var queued apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances",
		fmt.Sprintf(`{"model":%q,"replace":%q}`, models.Models[1].ID, in.ID), http.StatusAccepted, &queued)
	if queued.State != apitypes.InstanceQueued {
		t.Fatalf("the answer is %s, want queued", queued.State)
	}

	// The reply runs to its end: the last data line is [DONE], and no event
	// of an error comes before it.
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read the reply: %v", err)
		}
		if strings.Contains(line, `"error"`) {
			t.Fatalf("the reply was cut: %s", line)
		}
		if strings.Contains(line, "[DONE]") {
			break
		}
	}

	var got apitypes.Instance
	gatewaytest.EventuallyWithin(t, 60*time.Second, "the replacement is ready or failed", func() bool {
		got = fleetInstance(a, queued.ID)
		return got.State == apitypes.InstanceReady || got.State == apitypes.InstanceFailed
	})
	if got.State != apitypes.InstanceReady {
		t.Fatalf("the replacement did not get ready: state %s failure %+v", got.State, got.Failure)
	}
	if got.Replaces == nil || got.Replaces.Unload != apitypes.ReplaceUnloadDone {
		t.Fatalf("replaces = %+v, want the unload done", got.Replaces)
	}
}

// TestDemoReplaceWaitsForAWorkbenchChat: a reply of the workbench chat holds a
// replacement as a gateway reply does. The unload waits until the reply ends,
// then the new model loads. The demo serving turns load on demand off, so the
// wait does not depend on it.
func TestDemoReplaceWaitsForAWorkbenchChat(t *testing.T) {
	_, a, in := demoServingPorts(t, 10, 4)

	// The reply of the workbench: a streamed chat to the control API, as the Chat page sends it.
	body := fmt.Sprintf(`{"model":%q,"stream":true,"max_tokens":20,"messages":[{"role":"user","content":"hello"}]}`, in.ServedName)
	req, err := http.NewRequest(http.MethodPost, a.base+"/api/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Origin", a.base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := a.http.Do(req)
	if err != nil {
		t.Fatalf("open the workbench reply: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("workbench reply: status %d, want 200", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read the workbench reply: %v", err)
		}
		if strings.HasPrefix(line, "data: ") {
			break
		}
	}

	var models apitypes.ModelsResponse
	a.json(http.MethodGet, "/api/v1/models", "", http.StatusOK, &models)
	if len(models.Models) < 2 {
		t.Fatalf("the demo has %d models, want two", len(models.Models))
	}
	var queued apitypes.Instance
	a.json(http.MethodPost, "/api/v1/fleet/instances",
		fmt.Sprintf(`{"model":%q,"replace":%q}`, models.Models[1].ID, in.ID), http.StatusAccepted, &queued)
	if queued.State != apitypes.InstanceQueued {
		t.Fatalf("the answer is %s, want queued", queued.State)
	}

	// While the reply runs, the unload has not started.
	if got := fleetInstance(a, queued.ID); got.Replaces == nil || got.Replaces.Unload != apitypes.ReplaceUnloadNotStarted {
		t.Fatalf("while the reply runs: replaces = %+v, want the unload not started", got.Replaces)
	}

	// The reply ends whole: no error comes before its last data line.
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read the reply to its end: %v", err)
		}
		if strings.Contains(line, `"error"`) {
			t.Fatalf("the workbench reply was cut: %s", line)
		}
		if strings.Contains(line, "[DONE]") {
			break
		}
	}

	var got apitypes.Instance
	gatewaytest.EventuallyWithin(t, 60*time.Second, "the replacement is ready or failed", func() bool {
		got = fleetInstance(a, queued.ID)
		return got.State == apitypes.InstanceReady || got.State == apitypes.InstanceFailed
	})
	if got.State != apitypes.InstanceReady {
		t.Fatalf("the replacement did not get ready: state %s failure %+v", got.State, got.Failure)
	}
}
