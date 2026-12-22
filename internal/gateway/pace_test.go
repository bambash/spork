package gateway_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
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
	return requestHeadAt("/v1/chat/completions", port, length)
}

// requestHeadAt is the head of a request with a JSON body of length bytes to path.
func requestHeadAt(path string, port, length int) string {
	return "POST " + path + " HTTP/1.1\r\n" +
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
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("the connection did not end within five seconds: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	// After the answer the connection is closed: the next read gets EOF.
	if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
		t.Errorf("after the answer the connection gave %v, want EOF", err)
	}
	if n := len(e.Requests()); n != 0 {
		t.Errorf("the engine saw %d requests", n)
	}
}

// A body that stops after many bytes is ended by the idle limit. The grace is
// a minute here, so only the idle limit can end the body in the test's time.
// Both routes answer 408 and close the connection, and the engine sees nothing.
func TestABodyThatStopsAfterManyBytesIsEnded(t *testing.T) {
	for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
		t.Run(path, func(t *testing.T) {
			e := gatewaytest.NewEngine(t, model, gatewaytest.Key)
			e.Clock.Free()
			r := newRig(t, []gateway.Target{targetOf("inst-1", model, e, gatewaytest.Key)}, func(o *gateway.Options) {
				o.BodyGrace = time.Minute
				o.BodyIdle = slowGrace
			})
			conn := dial(t, r.port)
			if _, err := io.WriteString(conn, requestHeadAt(path, r.port, 64<<10)+strings.Repeat("a", 32<<10)); err != nil {
				t.Fatal(err)
			}
			br := bufio.NewReader(conn)
			resp, err := http.ReadResponse(br, nil)
			if err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusRequestTimeout {
				t.Fatalf("status = %d, want 408: %s", resp.StatusCode, body)
			}
			if path == "/v1/chat/completions" {
				if _, _, code := openAIError(t, string(body)); code != "request_timeout" {
					t.Errorf("error code = %q, want request_timeout", code)
				}
			} else if _, typ := anthropicError(t, string(body)); typ != "invalid_request_error" {
				t.Errorf("error type = %q, want invalid_request_error", typ)
			}
			if _, err := br.ReadByte(); !errors.Is(err, io.EOF) {
				t.Errorf("after the answer the connection gave %v, want EOF", err)
			}
			if n := len(e.Requests()); n != 0 {
				t.Errorf("the engine saw %d requests of a body that never ended", n)
			}
			gatewaytest.Eventually(t, "the budget is back at zero", func() bool {
				return gateway.HeldBytes(r.gw) == 0
			})
		})
	}
}

// A slow body that is refused by its route ends in the Anthropic shape too.
func TestASlowBodyIsEndedInTheAnthropicShape(t *testing.T) {
	r, e := graceRig(t)
	conn := dial(t, r.port)
	if _, err := io.WriteString(conn, requestHeadAt("/v1/messages", r.port, 100)+"0123456789"); err != nil {
		t.Fatal(err)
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
	var shape struct {
		Type  string `json:"type"`
		Error struct {
			Type string `json:"type"`
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &shape); err != nil {
		t.Fatalf("the answer is not JSON: %v: %s", err, body)
	}
	if shape.Type != "error" || shape.Error.Type == "" || shape.Error.Code != "request_timeout" {
		t.Errorf("the answer = %s, want the Anthropic error shape with the code request_timeout", body)
	}
	if n := len(e.Requests()); n != 0 {
		t.Errorf("the engine saw %d requests", n)
	}
}

// A request with a body that is answered leaves its connection open for the
// next request. The test dials once, so both requests use the same connection.
func TestASecondRequestOnTheConnectionIsAnswered(t *testing.T) {
	r, e := graceRig(t)
	conn := dial(t, r.port)
	br := bufio.NewReader(conn)
	body := chatBody(model, false, 4)
	for i := range 2 {
		if _, err := io.WriteString(conn, requestHead(r.port, len(body))+body); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatalf("request %d: read the answer: %v", i+1, err)
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d: status = %d: %s", i+1, resp.StatusCode, data)
		}
	}
	if n := len(e.Requests()); n != 2 {
		t.Errorf("the engine saw %d requests, want 2", n)
	}
}

// A reply can take longer than the body grace. The body arrives in time, and
// the engine holds its last event until the test releases it. The test waits
// one whole grace after the first event, so the grace has passed when the
// reply continues. The reply arrives whole, both for a body with a length and
// for a chunked body. A read deadline that is not cleared after the body would
// end the reply.
func TestAReplyMayTakeLongerThanTheBodyGrace(t *testing.T) {
	const grace = time.Second
	body := chatBody(model, true, 4)
	tests := []struct {
		name    string
		chunked bool
	}{{"a body with a length", false}, {"a chunked body", true}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, "data: first\n\n")
				w.(http.Flusher).Flush()
				<-release
				_, _ = io.WriteString(w, "data: last\n\n")
			}))
			t.Cleanup(slow.Close)
			// Registered after slow.Close, so it runs first and frees the handler.
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			r := newRig(t, []gateway.Target{{
				InstanceID: "inst-1", ModelID: model, Names: []string{model},
				Endpoint: engine.Endpoint{BaseURL: slow.URL, Key: engine.NewSecret(gatewaytest.Key)},
			}}, func(o *gateway.Options) { o.BodyGrace = grace })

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
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			br := bufio.NewReader(resp.Body)
			if first := readEvent(t, br); !strings.Contains(first, "data: first") {
				t.Fatalf("first event = %q", first)
			}
			// The one real wait of this test: the grace passes while the reply is held.
			time.Sleep(grace)
			close(release)
			data, err := io.ReadAll(br)
			if err != nil {
				t.Fatalf("read the reply: %v", err)
			}
			if !strings.Contains(string(data), "data: last") {
				t.Fatalf("the reply was cut before its last event: %q", data)
			}
		})
	}
}

// The body grace must not be negative.
func TestNewRefusesBadOptions(t *testing.T) {
	if _, err := gateway.New(gateway.Options{Targets: &staticTargets{}, BodyGrace: -time.Second}); err == nil {
		t.Error("New accepted a negative body grace")
	}
	if _, err := gateway.New(gateway.Options{Targets: &staticTargets{}, BodyIdle: -time.Second}); err == nil {
		t.Error("New accepted a negative body idle time")
	}
	if _, err := gateway.New(gateway.Options{Targets: &staticTargets{}}); err != nil {
		t.Errorf("New refused the default body grace: %v", err)
	}
}
