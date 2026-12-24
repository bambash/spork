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
	t           *testing.T
	first, last int
	held        []*portHold
}

// release lets the programs of the test listen on the ports of the range. On
// Linux the test still keeps the ports from everyone else until it ends
// (D1644).
func (p *portRange) release() {
	p.t.Helper()
	for _, h := range p.held {
		if err := h.share(); err != nil {
			p.t.Errorf("release the port %d: %v", h.port, err)
		}
	}
}

// free gives the ports back to the system.
func (p *portRange) free() {
	for _, h := range p.held {
		h.free()
	}
	p.held = nil
}

// holdPortRange holds n ports in a row. It asks the system for a port, and
// tries again when a port after it is taken. The test gives the ports back
// when it ends.
//
// Windows gives the ports of port 0 in rising order, so the ports after a free
// port are the ones that the next listeners get. A test that starts a daemon
// holds the range until the daemon listens. The system has then gone past the
// range.
func holdPortRange(t *testing.T, n int) *portRange {
	t.Helper()
	for range 50 {
		one, err := holdPortNumber(0)
		if err != nil {
			t.Fatalf("hold a port: %v", err)
		}
		p := &portRange{t: t, first: one.port, last: one.port + n - 1, held: []*portHold{one}}
		for port := p.first + 1; port <= p.last && port <= 65535; port++ {
			h, err := holdPortNumber(port)
			if err != nil {
				break
			}
			p.held = append(p.held, h)
		}
		if len(p.held) == n {
			t.Cleanup(p.free)
			return p
		}
		p.free()
	}
	t.Fatal("no range of free ports was found")
	return nil
}

// freePortRange returns the first port of n ports in a row that the programs
// of the test can listen on. On Linux the system gives them to nobody else
// until the test ends. On other systems, another listener can take one.
func freePortRange(t *testing.T, n int) int {
	t.Helper()
	p := holdPortRange(t, n)
	p.release()
	return p.first
}

// TestAPortRangeIsHeldUntilItsRelease: nobody can listen on a held port, and
// the programs of the test can listen on each port after the release.
func TestAPortRangeIsHeldUntilItsRelease(t *testing.T) {
	p := holdPortRange(t, 3)
	listen := func(port int) (net.Listener, error) {
		return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	}
	for port := p.first; port <= p.last; port++ {
		if ln, err := listen(port); err == nil {
			_ = ln.Close()
			t.Errorf("the held port %d took a listener", port)
		}
	}
	p.release()
	for port := p.first; port <= p.last; port++ {
		ln, err := listen(port)
		if err != nil {
			// Where the hold does not keep a released port, another program
			// can take it (D1672).
			if !holdKeepsReleasedPort && addressInUse(err) {
				t.Logf("the released port %d was taken by another program: %v", port, err)
				continue
			}
			t.Errorf("the released port %d takes no listener: %v", port, err)
			continue
		}
		// A second listener fails, so the port check of the fleet still
		// sees a port that an engine has.
		if second, err := listen(port); err == nil {
			_ = second.Close()
			t.Errorf("the port %d took two listeners", port)
		}
		_ = ln.Close()
	}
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
