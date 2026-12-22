package gateway_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/gateway"
	"github.com/bambash/spork/internal/gateway/gatewaytest"
)

// slowGrace is the body grace of the tests of a slow body. It is short, so a
// test that waits for the gateway to give up is quick.
const slowGrace = 200 * time.Millisecond

// graceRig is a rig with one fake engine and the short body grace.
func graceRig(t *testing.T, change ...func(*gateway.Options)) (*rig, *gatewaytest.Engine) {
	t.Helper()
	e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
	e.Clock.Free()
	opts := append([]func(*gateway.Options){func(o *gateway.Options) { o.BodyGrace = slowGrace }}, change...)
	return newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}, opts...), e
}

// requestHead is the head of a chat request with a body of length bytes.
func requestHead(port, length int) string {
	return "POST /v1/chat/completions HTTP/1.1\r\n" +
		"Host: 127.0.0.1:" + strconv.Itoa(port) + "\r\n" +
		"Content-Type: application/json\r\n" +
		"Content-Length: " + strconv.Itoa(length) + "\r\n\r\n"
}

// dial opens a raw connection to the rig. It gives up after five seconds, so
// a test that waits for an answer that never comes fails.
func dial(t *testing.T, port int) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	return conn
}

// A body that stops in the middle is ended with 408 and the code
// request_timeout. The connection closes, and the engine sees no request.
// A client that dribbles one byte each 20 milliseconds gets the same answer:
// its size does not give it more time than the grace.
func TestASlowBodyIsEnded(t *testing.T) {
	tests := []struct {
		name  string
		dribs bool
	}{
		{"a body that stops", false},
		{"a body that dribbles", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, e := graceRig(t)
			conn := dial(t, r.port)
			if _, err := io.WriteString(conn, requestHead(r.port, 100)+"0123456789"); err != nil {
				t.Fatal(err)
			}
			if tt.dribs {
				go func() {
					for range 100 {
						if _, err := conn.Write([]byte{'x'}); err != nil {
							return
						}
						time.Sleep(20 * time.Millisecond)
					}
				}()
			}
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusRequestTimeout {
				t.Fatalf("status = %d: %s", resp.StatusCode, body)
			}
			if !resp.Close {
				t.Errorf("the answer does not close the connection")
			}
			if _, _, code := openAIError(t, string(body)); code != "request_timeout" {
				t.Errorf("error code = %q, want request_timeout", code)
			}
			if n := len(e.Requests()); n != 0 {
				t.Errorf("the engine saw %d requests of a body that never ended", n)
			}
		})
	}
}

// A request that needs a key and sends none is refused before its body is
// read. A body that then stops still ends: the client gets 401 and the
// connection closes.
func TestASlowBodyOfARefusedRequestIsEnded(t *testing.T) {
	keys := gateway.NewKeys(gateway.KeysOptions{Dir: t.TempDir()})
	if _, _, err := keys.Create("slow-body", gateway.ScopeInference); err != nil {
		t.Fatal(err)
	}
	r, e := graceRig(t, keyed(keys))
	conn := dial(t, r.port)
	if _, err := io.WriteString(conn, requestHead(r.port, 100)+"0123456789"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("the connection did not end within five seconds: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if n := len(e.Requests()); n != 0 {
		t.Errorf("the engine saw %d requests", n)
	}
}

// A reply can take longer than the body grace. The body arrives in time, and
// the engine waits four graces before the last event. The reply arrives
// whole, both for a body with a length and for a chunked body. A read deadline
// that is not cleared after the body would end the reply.
func TestAReplyMayTakeLongerThanTheBodyGrace(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(4 * slowGrace)
		_, _ = io.WriteString(w, "data: last\n\n")
	}))
	t.Cleanup(slow.Close)
	r := newRig(t, []gateway.Target{{
		InstanceID: "inst-1", ModelID: model, Names: []string{model},
		Endpoint: engine.Endpoint{BaseURL: slow.URL, Key: engine.NewSecret(gatewaytest.Key)},
	}}, func(o *gateway.Options) { o.BodyGrace = slowGrace })

	body := chatBody(model, true, 4)
	tests := []struct {
		name    string
		chunked bool
	}{{"a body with a length", false}, {"a chunked body", true}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, r.base+"/v1/chat/completions", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Body = io.NopCloser(strings.NewReader(body))
			if !tt.chunked {
				req.ContentLength = int64(len(body))
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read the reply: %v", err)
			}
			if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), "data: last") {
				t.Fatalf("status %d, reply %q: the reply was cut", resp.StatusCode, data)
			}
		})
	}
}

// The body grace must not be negative.
func TestNewRefusesBadOptions(t *testing.T) {
	if _, err := gateway.New(gateway.Options{Targets: &staticTargets{}, BodyGrace: -time.Second}); err == nil {
		t.Error("New accepted a negative body grace")
	}
	if _, err := gateway.New(gateway.Options{Targets: &staticTargets{}}); err != nil {
		t.Errorf("New refused the default body grace: %v", err)
	}
}
