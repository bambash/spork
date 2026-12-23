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

// portRange is a range of ports that a test holds. The system gives a held
// port to nobody.
type portRange struct {
	first, last int
	held        []net.Listener
}

// release frees the ports of the range for the engines.
func (p *portRange) release() {
	for _, ln := range p.held {
		_ = ln.Close()
	}
	p.held = nil
}

// holdPortRange holds n ports in a row. It asks the system for a port, and
// tries again when a port after it is taken.
//
// Windows gives the ports of port 0 in rising order, so the ports after a free
// port are the ones that the next listeners get. A test that starts a daemon
// holds the range until the daemon listens. The system has then gone past the
// range.
func holdPortRange(t *testing.T, n int) *portRange {
	t.Helper()
	for range 50 {
		first := freePort(t)
		p := &portRange{first: first, last: first + n - 1}
		for port := p.first; port <= p.last; port++ {
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err != nil {
				break
			}
			p.held = append(p.held, ln)
		}
		if len(p.held) == n {
			t.Cleanup(p.release)
			return p
		}
		p.release()
	}
	t.Fatal("no range of free ports was found")
	return nil
}

// freePortRange returns the first port of n ports in a row that are all free
// now. Another listener can take one of them at once.
func freePortRange(t *testing.T, n int) int {
	t.Helper()
	p := holdPortRange(t, n)
	p.release()
	return p.first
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
