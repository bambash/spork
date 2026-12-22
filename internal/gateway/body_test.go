package gateway_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// sharedRig is a rig with one fake engine. Its body limit is 64 KiB and its
// budget for all bodies is 96 KiB, so two large bodies do not fit together.
func sharedRig(t *testing.T) *rig {
	t.Helper()
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	return newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}, func(o *gateway.Options) {
		o.BodyLimit = 64 << 10
		o.BufferLimit = 96 << 10
	})
}

// padded is a chat request of the model with a prompt of n bytes.
func padded(model string, n int) string {
	return chatPrefix(model) + strings.Repeat("a", n) + chatSuffix
}

const chatSuffix = `"}]}`

func chatPrefix(model string) string {
	return `{"model":"` + model + `","messages":[{"role":"user","content":"`
}

// postOnce sends a body and returns the status. It does not fail the test, so
// a poll can retry it.
func postOnce(base, path, body string) (int, error) {
	resp, err := client.Post(base+path, "application/json", strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

// TestTheGatewayRefusesABodyOverTheSharedLimit holds 64 KiB of one body, and
// sends a second body that needs more than the rest of the budget. The second
// gets 503 at once, with Retry-After, in the shape of its API. Once the first
// connection closes, its bytes come back and a whole body passes.
func TestTheGatewayRefusesABodyOverTheSharedLimit(t *testing.T) {
	r := sharedRig(t)
	first := dial(t, r.port)
	// The first body declares 64 KiB and sends 60 KiB. Its chunks hold 64 KiB
	// of the budget while the gateway waits for the rest.
	head := requestHeadAt("/v1/chat/completions", r.port, 64<<10)
	if _, err := io.WriteString(first, head+strings.Repeat("a", 60<<10)); err != nil {
		t.Fatal(err)
	}
	gatewaytest.Eventually(t, "the first body holds its chunks", func() bool {
		return gateway.HeldBytes(r.gw) >= 60<<10
	})

	// The second body sends 32 KiB and declares 40 KiB. With 32 KiB left, the
	// gateway refuses it after it has read what it was sent, so no byte is
	// left unread when it closes the connection.
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		conn := dial(t, r.port)
		if _, err := io.WriteString(conn, requestHeadAt(path, r.port, 40<<10)+strings.Repeat("a", 32<<10)); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("%s: read the answer: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s: status = %d, want 503: %s", path, resp.StatusCode, body)
		}
		if got := resp.Header.Get("Retry-After"); got != "10" {
			t.Errorf("%s: Retry-After = %q, want 10", path, got)
		}
		if !resp.Close {
			t.Errorf("%s: the answer does not close the connection", path)
		}
		if path == "/v1/messages" {
			if _, typ := anthropicError(t, string(body)); typ != "overloaded_error" {
				t.Errorf("error type = %q, want overloaded_error", typ)
			}
		} else if _, _, code := openAIError(t, string(body)); code != "gateway_busy" {
			t.Errorf("error code = %q, want gateway_busy", code)
		}
	}

	// A small request needs one small chunk, and it still passes.
	if resp, _ := r.send(http.MethodPost, "/v1/chat/completions", padded(model, 10)); resp.StatusCode != http.StatusOK {
		t.Fatalf("a small request: status = %d, want 200", resp.StatusCode)
	}

	// The first connection leaves. Its chunks go back, and a whole body of
	// 60 KiB passes.
	_ = first.Close()
	gatewaytest.Eventually(t, "a whole body passes once the first one leaves", func() bool {
		status, err := postOnce(r.base, "/v1/chat/completions", padded(model, 60<<10))
		return err == nil && status == http.StatusOK
	})
	gatewaytest.Eventually(t, "the budget is back at zero", func() bool {
		return gateway.HeldBytes(r.gw) == 0
	})
}

// TestALongReplyHoldsNoBody starts a stream whose engine reads the whole
// body and then keeps the reply open. The body of a second request, which
// needs most of the budget, passes while the first reply runs: the stream
// holds no prompt.
func TestALongReplyHoldsNoBody(t *testing.T) {
	read := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	releaseOnce := func() { once.Do(func() { close(release) }) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if !bytes.Contains(data, []byte("HOLD")) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		read <- struct{}{}
		<-release
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	// The release runs before the server closes, so a failing test does not
	// wait for the reply.
	t.Cleanup(srv.Close)
	t.Cleanup(releaseOnce)

	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1",
		ModelID:    "org/" + model,
		Names:      []string{model},
		Endpoint:   engine.Endpoint{BaseURL: srv.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}}, func(o *gateway.Options) {
		o.BodyLimit = 64 << 10
		o.BufferLimit = 96 << 10
	})

	type answer struct {
		resp *http.Response
		err  error
	}
	held := make(chan answer, 1)
	go func() {
		hold := `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"HOLD` +
			strings.Repeat("a", 60<<10) + chatSuffix
		resp, err := client.Post(r.base+"/v1/chat/completions", "application/json", strings.NewReader(hold))
		held <- answer{resp, err}
	}()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine did not read the first body")
	}

	// The first body is read, so its 64 KiB is back. A second body of the same
	// size passes at once.
	if status, err := postOnce(r.base, "/v1/chat/completions", padded(model, 60<<10)); err != nil || status != http.StatusOK {
		t.Fatalf("the second body while the first reply runs: status %d, err %v", status, err)
	}
	releaseOnce()
	a := <-held
	if a.err != nil {
		t.Fatalf("the first request: %v", a.err)
	}
	_, _ = io.Copy(io.Discard, a.resp.Body)
	_ = a.resp.Body.Close()
	gatewaytest.Eventually(t, "the budget is back at zero", func() bool {
		return gateway.HeldBytes(r.gw) == 0
	})
}

// TestASmallRequestPassesWhileLargeBodiesFillTheBudget holds two large bodies
// that fill all but the reserve of the budget. A small request still passes,
// and a third large body is refused at once. The bodies hold 3.5 MiB: two
// chunk boundaries, 2 MiB and 1.5 MiB, that the bytes sent reach.
func TestASmallRequestPassesWhileLargeBodiesFillTheBudget(t *testing.T) {
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}, func(o *gateway.Options) {
		o.BodyLimit = 2 << 20
		o.BufferLimit = 4 << 20
	})
	const large = 3584 << 10

	first := dial(t, r.port)
	if _, err := io.WriteString(first, requestHeadAt("/v1/chat/completions", r.port, 2<<20)+strings.Repeat("a", 2<<20-1)); err != nil {
		t.Fatal(err)
	}
	second := dial(t, r.port)
	if _, err := io.WriteString(second, requestHeadAt("/v1/chat/completions", r.port, 2<<20)+strings.Repeat("a", 1536<<10-1)); err != nil {
		t.Fatal(err)
	}
	gatewaytest.Eventually(t, "the two large bodies hold the budget up to the reserve", func() bool {
		return gateway.HeldBytes(r.gw) == large
	})

	if resp, _ := r.send(http.MethodPost, "/v1/chat/completions", padded(model, 10)); resp.StatusCode != http.StatusOK {
		t.Fatalf("a small request: status = %d, want 200", resp.StatusCode)
	}

	third := dial(t, r.port)
	if _, err := io.WriteString(third, requestHeadAt("/v1/chat/completions", r.port, 2<<20)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(third), nil)
	if err != nil {
		t.Fatalf("a third large body: read the answer: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("a third large body: status = %d, want 503: %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Retry-After"); got != "10" {
		t.Errorf("Retry-After = %q, want 10", got)
	}
	if _, _, code := openAIError(t, string(body)); code != "gateway_busy" {
		t.Errorf("error code = %q, want gateway_busy", code)
	}
}

// TestNewRefusesBadBufferLimit checks the limit of the budget against the body
// limit: it may not be negative, and its part for large bodies, the limit less
// one eighth, must be larger than the body limit.
func TestNewRefusesBadBufferLimit(t *testing.T) {
	for _, tt := range []struct {
		name    string
		limit   int64
		body    int64
		wantErr bool
	}{
		{"negative", -1, 0, true},
		{"equal to the body limit", 64 << 10, 64 << 10, true},
		{"smaller than the body limit", 32 << 10, 64 << 10, true},
		{"larger than the body limit only with its reserve", 70 << 10, 64 << 10, true},
		{"larger than the body limit", 96 << 10, 64 << 10, false},
		{"the default", 0, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := gateway.New(gateway.Options{Targets: &staticTargets{}, BufferLimit: tt.limit, BodyLimit: tt.body})
			if (err != nil) != tt.wantErr {
				t.Fatalf("New error = %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}

// slowRig is a rig with one fake engine and the short body grace, for a body
// that stops.
func slowRig(t *testing.T) *rig {
	t.Helper()
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	return newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}, func(o *gateway.Options) {
		o.BodyLimit = 64 << 10
		o.BufferLimit = 96 << 10
		o.BodyGrace = slowGrace
	})
}

// refusedRig is a rig whose one target listens nowhere: its port was open and
// is closed, so the engine refuses every connection.
func refusedRig(t *testing.T) *rig {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return newRig(t, []gateway.Target{{
		InstanceID: "inst-1",
		ModelID:    "org/" + model,
		Names:      []string{model},
		Endpoint:   engine.Endpoint{BaseURL: "http://127.0.0.1:" + strconv.Itoa(port), Key: engine.NewSecret(gatewaytest.Key)},
	}})
}

// TestTheBudgetIsBackAtZeroAfterEachEnd ends a request in each way that
// reads a body, and checks that the budget holds nothing once the request is
// over. The wait is the harness wait, not a sleep.
func TestTheBudgetIsBackAtZeroAfterEachEnd(t *testing.T) {
	tests := []struct {
		name string
		rig  func(t *testing.T) *rig
		run  func(t *testing.T, r *rig)
	}{
		{"a chunked body over the limit is 413", sharedRig, func(t *testing.T, r *rig) {
			conn := dial(t, r.port)
			head := "POST /v1/chat/completions HTTP/1.1\r\nHost: 127.0.0.1:" + strconv.Itoa(r.port) +
				"\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n"
			// One chunk of one byte more than the limit. The gateway stops
			// reading at the limit, so nothing is left unread.
			size := 64<<10 + 1
			if _, err := io.WriteString(conn, head+strconv.FormatInt(int64(size), 16)+"\r\n"+strings.Repeat("a", size)); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want 413", resp.StatusCode)
			}
		}},
		{"a body that stops is 408", slowRig, func(t *testing.T, r *rig) {
			conn := dial(t, r.port)
			if _, err := io.WriteString(conn, requestHead(r.port, 100)+"0123456789"); err != nil {
				t.Fatal(err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusRequestTimeout {
				t.Fatalf("status = %d, want 408", resp.StatusCode)
			}
		}},
		{"a client that leaves during the body", sharedRig, func(t *testing.T, r *rig) {
			conn := dial(t, r.port)
			if _, err := io.WriteString(conn, requestHeadAt("/v1/chat/completions", r.port, 60<<10)+strings.Repeat("a", 4<<10)); err != nil {
				t.Fatal(err)
			}
			gatewaytest.Eventually(t, "the body holds its first chunk", func() bool {
				return gateway.HeldBytes(r.gw) > 0
			})
			_ = conn.Close()
		}},
		{"an engine that refuses the connection is 502", refusedRig, func(t *testing.T, r *rig) {
			if resp, _ := r.send(http.MethodPost, "/v1/chat/completions", padded(model, 10)); resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", resp.StatusCode)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.rig(t)
			tt.run(t, r)
			gatewaytest.Eventually(t, "the budget is back at zero", func() bool {
				return gateway.HeldBytes(r.gw) == 0
			})
		})
	}
}

// TestTheBudgetIsBackAtZeroAfterAWait ends a request while it waits for a load,
// and checks that its body is given back while the load is still held. The
// gate stays closed, so the load never ends on its own.
func TestTheBudgetIsBackAtZeroAfterAWait(t *testing.T) {
	tests := []struct {
		name string
		// replacing says that the wait is for a replacement: alpha runs and
		// its instance is held, so the request waits for beta.
		replacing bool
		// end ends the wait, and returns the status of the answer, 0 when
		// the client left.
		end    func(f *fakeFleet, cancel context.CancelFunc)
		status int
	}{
		{"a client that leaves during a load wait", false,
			func(_ *fakeFleet, cancel context.CancelFunc) { cancel() }, 0},
		{"a client that leaves during a replacement", true,
			func(_ *fakeFleet, cancel context.CancelFunc) { cancel() }, 0},
		{"a replacement that is canceled", true,
			func(f *fakeFleet, _ context.CancelFunc) {
				f.change(func(f *fakeFleet) { f.loading = nil })
			}, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gate := make(chan struct{})
			t.Cleanup(func() { close(gate) })
			f := newFakeFleet(t, modelAlpha, modelBeta)
			f.change(func(f *fakeFleet) { f.gate = gate })
			f.freeAll()
			if tt.replacing {
				f.run(modelAlpha.ID, "inst-alpha")
				f.startLoad(modelBeta.ID, "inst-beta")
			}
			r, d := demandRig(t, f, func(o *gateway.DemandOptions) { o.LoadWait = time.Minute })
			if tt.replacing {
				t.Cleanup(d.Hold("inst-alpha"))
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			answer := make(chan int, 1)
			go func() {
				status, _, _, _ := postJSON(ctx, r.base+"/v1/chat/completions", chatBody("beta-3b", false, 4))
				answer <- status
			}()
			gatewaytest.Eventually(t, "the request waits for the load", func() bool {
				return gateway.Waiting(d) == 1 && gateway.HeldBytes(r.gw) > 0
			})

			tt.end(f, cancel)
			gatewaytest.Eventually(t, "the budget is back at zero while the load is held", func() bool {
				return gateway.HeldBytes(r.gw) == 0
			})
			select {
			case status := <-answer:
				if status != tt.status {
					t.Errorf("status = %d, want %d", status, tt.status)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the request did not end after its wait ended")
			}
		})
	}
}
