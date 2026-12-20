package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// waitTime is the longest wait for something that must happen. A test that
// passes never waits that long.
const waitTime = 10 * time.Second

// waitFor waits until done reports true.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitTime)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// served is a harness behind a real HTTP server on a port that the system
// chooses. The tests of the event stream need one, because they read the
// stream while its handler still runs.
type served struct {
	*harness
	url    string
	client *http.Client
}

// newServed builds a harness and starts its server. The setup function runs
// before the server starts, so it can replace the settings of the event
// stream without a data race.
func newServed(t *testing.T, setup func(h *harness)) *served {
	t.Helper()
	ts := httptest.NewUnstartedServer(nil)
	// The test server waits for every handler when it closes, and an event
	// stream runs until the API server closes. The cleanups of the harness
	// close the API server, and they run before this one.
	t.Cleanup(ts.Close)
	port := ts.Listener.Addr().(*net.TCPAddr).Port
	h := newHarness(t, func(o *Options) { o.ControlPort = port })
	if setup != nil {
		setup(h)
	}
	ts.Config.Handler = h.srv.Handler()
	ts.Start()

	transport := &http.Transport{}
	t.Cleanup(transport.CloseIdleConnections)
	return &served{harness: h, url: ts.URL, client: &http.Client{Transport: transport}}
}

// asWorkbench makes a request look like one of the workbench of this
// server: a browser adds these headers to a request of a page of the server.
func (s *served) asWorkbench(r *http.Request) {
	r.Header.Set("Origin", "http://"+s.host)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
}

// get sends a GET request over the listener of the server and returns the
// answer with its body. The answer must not be a stream.
func (s *served) get(path string, changes ...func(*http.Request)) (*http.Response, string) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitTime)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	for _, change := range changes {
		change(req)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("GET %s: read the answer: %v", path, err)
	}
	return resp, string(body)
}

// wantNoStream checks that no event stream runs on the server and that
// nothing reads the hub.
func (s *served) wantNoStream() {
	s.t.Helper()
	if got := s.srv.streams.Load(); got != 0 {
		s.t.Errorf("%d event streams run on the server, want 0", got)
	}
	if got := s.hub.Subscribers(); got != 0 {
		s.t.Errorf("the hub has %d subscribers, want 0", got)
	}
}

// frame is one block of an event stream: an event with its data, or a
// comment.
type frame struct {
	event   string
	data    string
	comment string
	// bad holds a line that the event stream of Spork never sends.
	bad string
}

// add reads one line of a frame.
func (f *frame) add(line string) {
	switch {
	case strings.HasPrefix(line, ": ") && f.comment == "":
		f.comment = line[len(": "):]
	case strings.HasPrefix(line, "event: ") && f.event == "":
		f.event = line[len("event: "):]
	case strings.HasPrefix(line, "data: ") && f.data == "":
		f.data = line[len("data: "):]
	default:
		f.bad = line
	}
}

// envelope reads the data of an event with the given topic.
func (f frame) envelope(t *testing.T, topic string) apitypes.EventEnvelope {
	t.Helper()
	if f.bad != "" {
		t.Fatalf("the stream holds the line %q, which is not a part of an event", f.bad)
	}
	if f.event != topic {
		t.Fatalf("the stream sent %+v, want an event with the topic %q", f, topic)
	}
	var env apitypes.EventEnvelope
	if err := json.Unmarshal([]byte(f.data), &env); err != nil {
		t.Fatalf("the data of the event is not an envelope: %v; data: %s", err, f.data)
	}
	if env.Topic != topic {
		t.Errorf("the envelope names the topic %q, and the event line names %q", env.Topic, topic)
	}
	return env
}

// stream is one open event stream, as a client reads it.
type stream struct {
	t      *testing.T
	resp   *http.Response
	cancel context.CancelFunc
	frames chan frame
}

// open starts an event stream with the given query, which is empty or
// starts with a question mark. Without a change function the request
// carries the admin token.
func (s *served) open(query string, changes ...func(*http.Request)) *stream {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/api/v1/events"+query, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	if len(changes) == 0 {
		changes = []func(*http.Request){withBearer(s.token)}
	}
	for _, change := range changes {
		change(req)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("open the event stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		s.t.Fatalf("open the event stream: status = %d, want 200", resp.StatusCode)
	}
	st := &stream{t: s.t, resp: resp, cancel: cancel, frames: make(chan frame, 64)}
	go st.read(ctx)
	return st
}

// read hands the frames of the stream to the test until the stream ends.
func (st *stream) read(ctx context.Context) {
	defer close(st.frames)
	defer st.resp.Body.Close()
	scanner := bufio.NewScanner(st.resp.Body)
	scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)
	var f frame
	for scanner.Scan() {
		line := scanner.Text()
		if line != "" {
			f.add(line)
			continue
		}
		select {
		case st.frames <- f:
			f = frame{}
		case <-ctx.Done():
			return
		}
	}
}

// next returns the next frame. It fails the test when the stream ends or
// stays silent.
func (st *stream) next() frame {
	st.t.Helper()
	select {
	case f, ok := <-st.frames:
		if !ok {
			st.t.Fatal("the stream ended, want another frame")
		}
		return f
	case <-time.After(waitTime):
		st.t.Fatal("the stream sent nothing")
	}
	return frame{}
}

// nextEvent returns the envelope of the next frame, which must be an event
// with the given topic.
func (st *stream) nextEvent(topic string) apitypes.EventEnvelope {
	st.t.Helper()
	return st.next().envelope(st.t, topic)
}

// wantEnd checks that the server ends the stream without another frame.
func (st *stream) wantEnd() {
	st.t.Helper()
	select {
	case f, ok := <-st.frames:
		if ok {
			st.t.Fatalf("the stream sent %+v, want its end", f)
		}
	case <-time.After(waitTime):
		st.t.Fatal("the stream did not end")
	}
}

// close drops the connection, as a browser does when its tab closes.
func (st *stream) close() {
	st.t.Helper()
	st.cancel()
	deadline := time.After(waitTime)
	for {
		select {
		case _, ok := <-st.frames:
			if !ok {
				return
			}
		case <-deadline:
			st.t.Fatal("the reader of the stream did not stop")
		}
	}
}

// tickers hands every event stream of a server its own ticker, which the
// test moves by hand. The streams get their tickers in the order in which
// they start.
type tickers struct {
	mu    sync.Mutex
	ticks []chan time.Time
}

// install replaces the ticker of the server. It runs before the server
// starts.
func (k *tickers) install(h *harness) {
	h.srv.newTicker = func(time.Duration) (<-chan time.Time, func()) {
		c := make(chan time.Time)
		k.mu.Lock()
		k.ticks = append(k.ticks, c)
		k.mu.Unlock()
		return c, func() {}
	}
}

// tick lets the heartbeat of the stream number n come, counted from zero.
func (k *tickers) tick(t *testing.T, n int) {
	t.Helper()
	k.mu.Lock()
	c := k.ticks[n]
	k.mu.Unlock()
	select {
	case c <- time.Time{}:
	case <-time.After(waitTime):
		t.Fatalf("the stream %d does not take the tick", n)
	}
}

// wantHeartbeat checks that the next frame of the stream is a heartbeat.
func (st *stream) wantHeartbeat() {
	st.t.Helper()
	if f := st.next(); f.comment != "heartbeat" || f.event != "" || f.data != "" || f.bad != "" {
		st.t.Fatalf("the frame is %+v, want the heartbeat comment", f)
	}
}

func TestEventStreamDefaults(t *testing.T) {
	h := newHarness(t)
	if h.srv.heartbeat != 15*time.Second {
		t.Errorf("heartbeat = %v, want 15s", h.srv.heartbeat)
	}
	if h.srv.eventBuffer != 256 {
		t.Errorf("event buffer = %d, want 256", h.srv.eventBuffer)
	}
}

func TestEventStreamStartsWithHello(t *testing.T) {
	s := newServed(t, nil)
	st := s.open("")

	// The stream is an answer of the API: it carries the full set of
	// security headers, and its own Cache-Control.
	wantAPIHeaders(t, st.resp.Header)
	wantHeaders(t, st.resp.Header, map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-store, no-transform",
		"X-Accel-Buffering": "no",
	})
	wantNoCORS(t, st.resp.Header)
	wantNoCookie(t, st.resp.Header)

	f := st.next()
	// The whole frame, as a reader of the stream sees it.
	if f.event != "hello" || f.comment != "" || f.bad != "" {
		t.Fatalf("the first frame is %+v, want the hello event", f)
	}
	if want := `{"topic":"hello","time":"2031-03-04T05:06:07Z","data":{"version":"1.2.3"}}`; f.data != want {
		t.Errorf("data = %s, want %s", f.data, want)
	}
	hello := f.envelope(t, "hello")
	if !hello.Time.Equal(s.clock.Now()) {
		t.Errorf("time = %v, want the time of the server %v", hello.Time, s.clock.Now())
	}
}

func TestEventStreamDeliversByTopic(t *testing.T) {
	type modelEvent struct {
		Model  string `json:"model"`
		Loaded bool   `json:"loaded"`
	}

	s := newServed(t, nil)
	some := s.open("?topics=models,downloads")
	all := s.open("")
	some.nextEvent("hello")
	all.nextEvent("hello")
	if got := s.hub.Subscribers(); got != 2 {
		t.Fatalf("the hub has %d subscribers, want 2", got)
	}

	s.hub.Publish("engines", map[string]string{"engine": "fake-engine"})
	published := s.clock.Now()
	s.hub.Publish("models", modelEvent{Model: "tiny-model", Loaded: true})
	s.clock.Advance(3 * time.Second)
	s.hub.Publish("models.detail", "a topic that only starts like models")
	s.hub.Publish("downloads", map[string]int{"done_bytes": 1024})

	// The stream with the two topics gets no event of another topic: the
	// event of the engines would come first.
	env := some.nextEvent("models")
	if want := map[string]any{"model": "tiny-model", "loaded": true}; !reflect.DeepEqual(env.Data, want) {
		t.Errorf("data = %v, want %v", env.Data, want)
	}
	if !env.Time.Equal(published) {
		t.Errorf("time = %v, want the time of the publish %v", env.Time, published)
	}
	env = some.nextEvent("downloads")
	if want := map[string]any{"done_bytes": float64(1024)}; !reflect.DeepEqual(env.Data, want) {
		t.Errorf("data = %v, want %v", env.Data, want)
	}
	if want := published.Add(3 * time.Second); !env.Time.Equal(want) {
		t.Errorf("time = %v, want %v", env.Time, want)
	}

	// The stream without topics gets every event, in the order of the
	// publishes.
	for _, topic := range []string{"engines", "models", "models.detail", "downloads"} {
		all.nextEvent(topic)
	}
}

func TestEventStreamTopicsParameter(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{"no parameter means every topic", "", []string{"a", "b", "c", "end"}},
		{"an empty parameter means every topic", "?topics=", []string{"a", "b", "c", "end"}},
		{"only commas mean every topic", "?topics=,,", []string{"a", "b", "c", "end"}},
		{"a list with commas", "?topics=a,c,end", []string{"a", "c", "end"}},
		{"the parameter twice", "?topics=b&topics=end", []string{"b", "end"}},
		{"spaces around a name", "?topics=%20a%20,%20end", []string{"a", "end"}},
		{"a name twice", "?topics=a,a,end,a", []string{"a", "end"}},
		{"a topic that nothing publishes", "?topics=end,nothing", []string{"end"}},
		{"the topics of the stream itself", "?topics=hello,lagged,end", []string{"end"}},
	}
	s := newServed(t, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := s.open(tt.query)
			defer st.close()
			st.nextEvent("hello")
			for _, topic := range []string{"a", "b", "c", "end"} {
				s.hub.Publish(topic, nil)
			}
			var got []string
			for len(got) == 0 || got[len(got)-1] != "end" {
				f := st.next()
				f.envelope(t, f.event)
				got = append(got, f.event)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("the stream sent the topics %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseTopics(t *testing.T) {
	long := strings.Repeat("a", maxTopic)
	tests := []struct {
		name    string
		values  []string
		want    []string
		wantBad string
	}{
		{"nothing", nil, nil, ""},
		{"one name", []string{"models"}, []string{"models"}, ""},
		{"every character that a name can have", []string{"a-z_0.9"}, []string{"a-z_0.9"}, ""},
		{"the longest name", []string{long}, []string{long}, ""},
		{"a name that is too long, cut in the answer", []string{long + "b"}, nil, long},
		{"a capital letter", []string{"models,Downloads"}, nil, "Downloads"},
		{"a space in a name", []string{"my models"}, nil, "my models"},
		{"a line break, which would start a new field of the stream", []string{"models\nevent: hello"}, nil, "models\nevent: hello"},
		{"a wildcard", []string{"models.*"}, nil, "models.*"},
		{"a letter that is not ASCII", []string{"modèles"}, nil, "modèles"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, bad := parseTopics(tt.values)
			if !reflect.DeepEqual(got, tt.want) || bad != tt.wantBad {
				t.Errorf("parseTopics(%q) = %q, %q; want %q, %q", tt.values, got, bad, tt.want, tt.wantBad)
			}
		})
	}
}

func TestEventStreamRefusesATopicNameThatIsNone(t *testing.T) {
	h := newHarness(t)
	for _, query := range []string{"?topics=Models", "?topics=models,my%20models", "?topics=models%0Aevent:%20hello", "?topics=*"} {
		rec := h.serve(request(http.MethodGet, "/api/v1/events"+query, withBearer(h.token)))
		info := wantError(t, rec, http.StatusBadRequest, apitypes.CodeInvalidRequest)
		if _, ok := info.Detail["topic"].(string); !ok {
			t.Errorf("%s: detail = %v, want the name that is wrong", query, info.Detail)
		}
	}
	if got := h.hub.Subscribers(); got != 0 {
		t.Errorf("the hub has %d subscribers after refused requests, want 0", got)
	}
}

// A HEAD request has no body to stream into. It must not start a stream
// that never ends.
func TestEventStreamRefusesHead(t *testing.T) {
	h := newHarness(t)
	rec := h.serve(request(http.MethodHead, "/api/v1/events", withBearer(h.token)))
	wantError(t, rec, http.StatusMethodNotAllowed, apitypes.CodeMethodNotAllowed)
	if got := rec.Header().Get("Allow"); got != http.MethodGet {
		t.Errorf("Allow = %q, want GET", got)
	}
	if got := h.hub.Subscribers(); got != 0 {
		t.Errorf("the hub has %d subscribers, want 0", got)
	}
}

// The event stream is a route of the API like the others: the sign-in stands
// in front of it.
func TestEventStreamNeedsASignIn(t *testing.T) {
	s := newServed(t, nil)
	sessionToken, ended := s.signIn(), s.signIn()
	if rec := s.serve(logout(ended, "", withHost(s.host))); rec.Code != http.StatusNoContent {
		t.Fatalf("sign out: status = %d, want 204", rec.Code)
	}

	refused := map[string][]func(*http.Request){
		"no sign-in":                    nil,
		"a wrong token":                 {withBearer(swapCase(sessionToken))},
		"a session that has ended":      {withBearer(ended)},
		"the session token in a cookie": {withCookie(&http.Cookie{Name: "spork_session", Value: sessionToken})},
		"the token in the address":      {func(r *http.Request) { r.URL.RawQuery = "token=" + sessionToken }},
	}
	for name, changes := range refused {
		t.Run(name, func(t *testing.T) {
			resp, body := s.get("/api/v1/events", append(changes, s.asWorkbench)...)
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(body, `"code":"unauthorized"`) {
				t.Errorf("status = %d, body = %s; want 401 with the code unauthorized", resp.StatusCode, body)
			}
		})
	}
	s.wantNoStream()

	// The workbench reads the stream with fetch, which can send the session
	// token in a header.
	st := s.open("", withBearer(sessionToken), s.asWorkbench)
	st.nextEvent("hello")
	// A program reads it with the admin token.
	s.open("").nextEvent("hello")
}

// A page of another origin must not read the events of the daemon. A
// browser lets every page open a connection to the loopback address, from
// another site and from another program on another loopback port. Such a
// page has no token. The checks on the origin refuse it even with one.
func TestEventStreamOpenedFromAnotherOriginIsRefused(t *testing.T) {
	s := newServed(t, nil)
	sessionToken := s.signIn()
	port, err := strconv.Atoi(s.host[strings.LastIndex(s.host, ":")+1:])
	if err != nil {
		t.Fatal(err)
	}
	otherPort := strconv.Itoa(port%65535 + 1)

	origins := []struct {
		name      string
		origin    string
		fetchSite string
	}{
		{"a page of another site", "https://attacker.example", "cross-site"},
		{"a page of another site in a browser without fetch metadata", "https://attacker.example", ""},
		{"a page of another site that hides its origin", "", "cross-site"},
		{"a sandboxed frame of another site", "null", "cross-site"},
		{"a page that names itself like this server", "http://127.0.0.1." + "attacker.example:" + strconv.Itoa(port), "cross-site"},
		{"another loopback port", "http://127.0.0.1:" + otherPort, "same-site"},
		{"another loopback port in a browser without fetch metadata", "http://127.0.0.1:" + otherPort, ""},
		{"another loopback port under localhost", "http://localhost:" + otherPort, "same-site"},
		{"another loopback port under the IPv6 address", "http://[::1]:" + otherPort, "same-site"},
		{"another loopback port that hides its origin", "", "same-site"},
		{"the port of a development server", "http://localhost:5173", "same-site"},
		// Another program can answer under these names with the port of the
		// server, so a page under them is a page of another origin.
		{"a page under localhost with the port of this server", "http://localhost:" + strconv.Itoa(port), "cross-site"},
		{"a page under localhost in a browser without fetch metadata", "http://localhost:" + strconv.Itoa(port), ""},
		{"a page under the IPv6 loopback address with the port of this server", "http://[::1]:" + strconv.Itoa(port), ""},
	}
	credentials := map[string][]func(*http.Request){
		"without a token":      nil,
		"with a session token": {withBearer(sessionToken)},
		"with the admin token": {withBearer(s.token)},
	}
	for _, tt := range origins {
		for who, credential := range credentials {
			t.Run(tt.name+" "+who, func(t *testing.T) {
				changes := append([]func(*http.Request){}, credential...)
				if tt.origin != "" {
					changes = append(changes, withHeader("Origin", tt.origin))
				}
				if tt.fetchSite != "" {
					changes = append(changes, withHeader("Sec-Fetch-Site", tt.fetchSite))
				}
				for _, query := range []string{"", "?topics=models"} {
					resp, body := s.get("/api/v1/events"+query, changes...)
					if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"code":"forbidden_origin"`) {
						t.Fatalf("status = %d, body = %s; want 403 with the code forbidden_origin", resp.StatusCode, body)
					}
					if strings.Contains(body, "event:") || strings.Contains(body, "hello") {
						t.Errorf("the refused answer holds a part of a stream: %s", body)
					}
					wantNoCORS(t, resp.Header)
					wantAPIHeaders(t, resp.Header)
				}
			})
		}
	}
	s.wantNoStream()

	// An event that comes now reaches nobody.
	s.hub.Publish("models", "nobody may read this")

	// The workbench of this server opens the stream.
	st := s.open("", withBearer(sessionToken), s.asWorkbench)
	st.nextEvent("hello")
}

// DNS rebinding gives a page of another site the origin of this server in
// the eyes of the browser. The Host header still names the page, so the
// stream stays closed. It stays closed under localhost and under the IPv6
// loopback address as well, where another program can serve the page.
func TestEventStreamOpenedUnderAForeignHostIsRefused(t *testing.T) {
	s := newServed(t, nil)
	sessionToken := s.signIn()
	port := s.host[strings.LastIndex(s.host, ":")+1:]
	for _, host := range []string{"attacker.example:" + port, "attacker.example", "localhost.attacker.example", "localhost:" + port, "[::1]:" + port} {
		for _, token := range []string{"", sessionToken, s.token} {
			changes := []func(*http.Request){withHost(host), withHeader("Origin", "http://"+host), withHeader("Sec-Fetch-Site", "same-origin")}
			if token != "" {
				changes = append(changes, withBearer(token))
			}
			resp, body := s.get("/api/v1/events", changes...)
			if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `"code":"forbidden_host"`) {
				t.Errorf("host %s: status = %d, body = %s; want 403 with the code forbidden_host", host, resp.StatusCode, body)
			}
		}
	}
	s.wantNoStream()
}

// A workbench that has signed out must not go on reading the events. Every
// way in which a session ends also ends its stream before the next event:
// an event that is published after the end never reaches the stream. No
// heartbeat comes in this test, so the stream does not wait for one.
func TestEventPublishedAfterTheEndOfASessionDoesNotReachItsStream(t *testing.T) {
	ways := map[string]func(t *testing.T, s *served, sessionToken string){
		"the workbench signs out": func(t *testing.T, s *served, sessionToken string) {
			if rec := s.serve(logout(sessionToken, "", withHost(s.host))); rec.Code != http.StatusNoContent {
				t.Fatalf("sign out: status = %d, want 204", rec.Code)
			}
		},
		"the admin token ends every session": func(t *testing.T, s *served, _ string) {
			if rec := s.serve(logout(s.token, `{"all":true}`, withHost(s.host))); rec.Code != http.StatusNoContent {
				t.Fatalf("end every session: status = %d, want 204", rec.Code)
			}
		},
		"the 17th sign-in pushes the session out": func(_ *testing.T, s *served, _ string) {
			for range maxSessions {
				s.clock.Advance(time.Minute)
				s.signIn()
			}
		},
		"the time of the session runs out": func(_ *testing.T, s *served, _ string) {
			s.clock.Advance(sessionIdleLife)
		},
	}
	for name, end := range ways {
		t.Run(name, func(t *testing.T) {
			// The test moves no ticker, so no stream gets a heartbeat.
			var k tickers
			s := newServed(t, k.install)
			sessionToken := s.signIn()
			ended := s.open("", withBearer(sessionToken), s.asWorkbench)
			admin := s.open("")
			for _, st := range []*stream{ended, admin} {
				st.nextEvent("hello")
			}
			// While the session is alive, its stream carries the events.
			s.hub.Publish("models", "before the end")
			for _, st := range []*stream{ended, admin} {
				if env := st.nextEvent("models"); env.Data != "before the end" {
					t.Fatalf("the stream sent %v, want the event before the end", env.Data)
				}
			}

			end(t, s, sessionToken)
			s.hub.Publish("models", "after the end")

			// The stream ends, and the event is not in it.
			ended.wantEnd()
			// The stream of the admin token has no session that can end.
			if env := admin.nextEvent("models"); env.Data != "after the end" {
				t.Errorf("the stream of the admin token sent %v, want the event after the end", env.Data)
			}
			waitFor(t, "the stream of the session to leave the server", func() bool { return s.srv.streams.Load() == 1 })
			if got := s.hub.Subscribers(); got != 1 {
				t.Errorf("the hub has %d subscribers, want the stream of the admin token", got)
			}
		})
	}
}

// An event that waited in the queue of a stream when its session ended is
// not written either.
func TestEventThatWaitedWhenTheSessionEndedDoesNotReachItsStream(t *testing.T) {
	var k tickers
	s := newServed(t, k.install)
	sessionToken := s.signIn()
	ended := s.open("", withBearer(sessionToken), s.asWorkbench)
	other := s.open("", withBearer(s.signIn()), s.asWorkbench)
	for _, st := range []*stream{ended, other} {
		st.nextEvent("hello")
	}

	// The session list is held while the event is published. So the stream
	// takes the event from its queue and then waits for the list, and the
	// session ends before the stream gets its answer.
	list := s.srv.auth.sessions
	list.mu.Lock()
	s.hub.Publish("models", "published while the session was alive")
	list.list = slices.DeleteFunc(list.list, func(entry sessionEntry) bool { return entry.id == sessionID(publicID(sessionToken)) })
	list.mu.Unlock()

	ended.wantEnd()
	// The stream of the other session goes on.
	other.nextEvent("models")
	waitFor(t, "the stream of the session to leave the server", func() bool { return s.srv.streams.Load() == 1 })
}

// A stream that gets no event ends at its next heartbeat after its session
// ended, and the other streams go on.
func TestEventStreamEndsWhenItsSessionEnds(t *testing.T) {
	var k tickers
	s := newServed(t, k.install)
	first, second := s.signIn(), s.signIn()

	signedOut := s.open("", withBearer(first), s.asWorkbench)
	other := s.open("", withBearer(second), s.asWorkbench)
	admin := s.open("")
	for _, st := range []*stream{signedOut, other, admin} {
		st.nextEvent("hello")
	}

	// A heartbeat of a session that is alive is a heartbeat.
	for n, st := range []*stream{signedOut, other, admin} {
		k.tick(t, n)
		st.wantHeartbeat()
	}

	if rec := s.serve(logout(first, "", withHost(s.host))); rec.Code != http.StatusNoContent {
		t.Fatalf("sign out: status = %d, want 204", rec.Code)
	}
	k.tick(t, 0)
	signedOut.wantEnd()
	k.tick(t, 1)
	other.wantHeartbeat()
	k.tick(t, 2)
	admin.wantHeartbeat()

	// The admin token ends every session. Its own stream goes on.
	if rec := s.serve(logout(s.token, `{"all":true}`, withHost(s.host))); rec.Code != http.StatusNoContent {
		t.Fatalf("end every session: status = %d, want 204", rec.Code)
	}
	k.tick(t, 1)
	other.wantEnd()
	k.tick(t, 2)
	admin.wantHeartbeat()

	waitFor(t, "the two streams to leave the server", func() bool { return s.srv.streams.Load() == 1 })
	if got := s.hub.Subscribers(); got != 1 {
		t.Errorf("the hub has %d subscribers, want the stream of the admin token", got)
	}
}

// A session that another sign-in pushed out, and a session whose time ran
// out, end a stream that gets no event in the same way.
func TestEventStreamEndsWhenItsSessionIsPushedOutOrRunsOut(t *testing.T) {
	var k tickers
	s := newServed(t, k.install)

	pushedOut := s.open("", withBearer(s.signIn()), s.asWorkbench)
	pushedOut.nextEvent("hello")
	for range maxSessions {
		s.clock.Advance(time.Minute)
		s.signIn()
	}
	k.tick(t, 0)
	pushedOut.wantEnd()

	ranOut := s.open("", withBearer(s.signIn()), s.asWorkbench)
	ranOut.nextEvent("hello")
	s.clock.Advance(sessionIdleLife - time.Second)
	k.tick(t, 1)
	ranOut.wantHeartbeat()
	s.clock.Advance(time.Second)
	k.tick(t, 1)
	ranOut.wantEnd()

	waitFor(t, "the streams to leave the server", func() bool { return s.srv.streams.Load() == 0 })
}

func TestEventStreamHeartbeat(t *testing.T) {
	ticks := make(chan time.Time)
	intervals := make(chan time.Duration, 1)
	stopped := make(chan struct{})
	s := newServed(t, func(h *harness) {
		h.srv.newTicker = func(d time.Duration) (<-chan time.Time, func()) {
			intervals <- d
			return ticks, func() { close(stopped) }
		}
	})
	st := s.open("")
	st.nextEvent("hello")
	if d := <-intervals; d != 15*time.Second {
		t.Errorf("the stream asks for a tick every %v, want 15s", d)
	}

	for range 3 {
		select {
		case ticks <- s.clock.Now():
		case <-time.After(waitTime):
			t.Fatal("the stream does not take the tick")
		}
		// A heartbeat is a comment. A reader of the stream hands it to
		// nobody, and the connection stays in use.
		st.wantHeartbeat()
	}

	// The stream still carries events.
	s.hub.Publish("models", "after the heartbeats")
	st.nextEvent("models")

	st.close()
	select {
	case <-stopped:
	case <-time.After(waitTime):
		t.Error("the stream did not stop its ticker when it ended")
	}
}

func TestEventStreamHeartbeatWithTheSystemTicker(t *testing.T) {
	s := newServed(t, func(h *harness) { h.srv.heartbeat = 10 * time.Millisecond })
	st := s.open("")
	st.nextEvent("hello")
	for range 2 {
		st.wantHeartbeat()
	}
}

// slowClient is the writer of a client that reads only when the test takes
// a frame. Until then the write waits, as a write to a full connection does.
type slowClient struct {
	ctx    context.Context
	header http.Header
	// started counts the writes that have begun.
	started atomic.Int64
	frames  chan string
}

func (c *slowClient) Header() http.Header { return c.header }
func (c *slowClient) WriteHeader(int)     {}
func (c *slowClient) Flush()              {}

func (c *slowClient) Write(b []byte) (int, error) {
	c.started.Add(1)
	select {
	case c.frames <- string(b):
		return len(b), nil
	case <-c.ctx.Done():
		return 0, c.ctx.Err()
	}
}

// take reads one frame, which lets one write of the stream go on.
func (c *slowClient) take(t *testing.T) frame {
	t.Helper()
	select {
	case raw := <-c.frames:
		body, ok := strings.CutSuffix(raw, "\n\n")
		if !ok {
			t.Fatalf("the frame %q does not end with an empty line", raw)
		}
		var f frame
		for line := range strings.SplitSeq(body, "\n") {
			f.add(line)
		}
		return f
	case <-time.After(waitTime):
		t.Fatal("the stream wrote nothing")
	}
	return frame{}
}

// A client that reads too slowly must not hold up the services that
// publish. Its queue drops the oldest events, and the stream tells it how
// many it lost.
func TestEventStreamSlowClientLags(t *testing.T) {
	h := newHarness(t)
	h.srv.eventBuffer = 4

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := &slowClient{ctx: ctx, header: make(http.Header), frames: make(chan string)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.srv.Handler().ServeHTTP(client, request(http.MethodGet, "/api/v1/events", withBearer(h.token)).WithContext(ctx))
	}()

	publish := func(from, to int) {
		for n := from; n <= to; n++ {
			h.hub.Publish("numbers", n)
		}
	}
	wantNumber := func(want int) {
		t.Helper()
		env := client.take(t).envelope(t, "numbers")
		if got, ok := env.Data.(float64); !ok || int(got) != want {
			t.Fatalf("the stream sent the event %v, want the event %d", env.Data, want)
		}
	}
	wantLagged := func(want float64) {
		t.Helper()
		env := client.take(t).envelope(t, "lagged")
		if got := env.Data.(map[string]any)["dropped"]; got != want {
			t.Fatalf("the lagged event reports %v lost events, want %v", got, want)
		}
		if !env.Time.Equal(h.clock.Now()) {
			t.Errorf("the lagged event has the time %v, want the time of the server", env.Time)
		}
	}
	// stuck waits until the stream waits in its write number n.
	stuck := func(n int64) {
		t.Helper()
		waitFor(t, "the stream to write", func() bool { return client.started.Load() == n })
	}

	client.take(t).envelope(t, "hello")

	// The stream is stuck in the write of event 1. Ten more events come.
	// The queue holds four, so the six oldest are lost. No publish waits:
	// the test would stop here if one did.
	publish(1, 1)
	stuck(2)
	publish(2, 11)

	wantNumber(1)
	wantLagged(6)
	for n := 8; n <= 11; n++ {
		wantNumber(n)
	}

	// The client has caught up, so the stream reports no loss.
	publish(12, 12)
	wantNumber(12)

	// A second loss is reported by itself, not added to the first one.
	publish(13, 13)
	stuck(9)
	publish(14, 19)
	wantNumber(13)
	wantLagged(2)
	for n := 16; n <= 19; n++ {
		wantNumber(n)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(waitTime):
		t.Fatal("the stream did not end when the client went away")
	}
	if got := h.hub.Subscribers(); got != 0 {
		t.Errorf("the hub has %d subscribers after the stream ended, want 0", got)
	}
}

func TestEventStreamEndsWhenTheClientGoesAway(t *testing.T) {
	s := newServed(t, nil)
	s.wantNoStream()
	st := s.open("?topics=models")
	st.nextEvent("hello")
	if got := s.hub.Subscribers(); got != 1 {
		t.Fatalf("the hub has %d subscribers, want 1", got)
	}
	if got := s.srv.streams.Load(); got != 1 {
		t.Fatalf("%d event streams run on the server, want 1", got)
	}

	st.close()

	// The count of the server goes down last, after the stream has left the
	// hub.
	waitFor(t, "the handler of the stream to end", func() bool { return s.srv.streams.Load() == 0 })
	s.wantNoStream()
	// A publish with nobody left does not wait and does not fail.
	s.hub.Publish("models", "nobody listens")
}

func TestEventStreamEndsWhenTheServerCloses(t *testing.T) {
	s := newServed(t, nil)
	first, second := s.open(""), s.open("?topics=models")
	first.nextEvent("hello")
	second.nextEvent("hello")

	s.srv.Close()

	first.wantEnd()
	second.wantEnd()
	waitFor(t, "the handlers of the streams to end", func() bool { return s.srv.streams.Load() == 0 })
	s.wantNoStream()

	// A stream that starts during the shutdown is refused, so the shutdown
	// does not wait for it.
	rec := s.serve(request(http.MethodGet, "/api/v1/events", withHost(s.host), withBearer(s.token)))
	wantError(t, rec, http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	s.wantNoStream()
}

func TestEventStreamEndsWhenTheHubCloses(t *testing.T) {
	s := newServed(t, nil)
	st := s.open("")
	st.nextEvent("hello")

	s.hub.Close()
	st.wantEnd()

	// A stream on a closed hub says hello and ends.
	late := s.open("")
	late.nextEvent("hello")
	late.wantEnd()
	waitFor(t, "the handlers of the streams to end", func() bool { return s.srv.streams.Load() == 0 })
}

// One event that cannot go over the stream must not end the stream for the
// events of every other service.
func TestEventStreamSkipsAnEventThatItCannotSend(t *testing.T) {
	s := newServed(t, nil)
	st := s.open("")
	st.nextEvent("hello")

	s.hub.Publish("models", make(chan int))
	s.hub.Publish("Not A Topic", 1)
	s.hub.Publish("models\nevent: hello", 2)
	s.hub.Publish("hello", 3)
	s.hub.Publish("lagged", 4)
	s.hub.Publish("", 5)
	s.hub.Publish("models", "the next event")

	env := st.nextEvent("models")
	if env.Data != "the next event" {
		t.Errorf("data = %v, want the event after the bad ones", env.Data)
	}

	log := s.logs.String()
	if got := strings.Count(log, "cannot be written as JSON"); got != 1 {
		t.Errorf("the log warns %d times about an event without JSON, want 1: %s", got, log)
	}
	if got := strings.Count(log, "a topic that the event stream cannot carry"); got != 5 {
		t.Errorf("the log warns %d times about a topic, want 5: %s", got, log)
	}
}

// brokenClient is the writer of a client whose connection breaks after some
// writes.
type brokenClient struct {
	header http.Header
	// left is the number of writes that still work.
	left atomic.Int64
}

func (c *brokenClient) Header() http.Header { return c.header }
func (c *brokenClient) WriteHeader(int)     {}
func (c *brokenClient) Flush()              {}

func (c *brokenClient) Write(b []byte) (int, error) {
	if c.left.Add(-1) < 0 {
		return 0, errors.New("the connection is broken")
	}
	return len(b), nil
}

func TestEventStreamEndsWhenAWriteFails(t *testing.T) {
	for _, writes := range []int64{0, 1, 2} {
		h := newHarness(t)
		client := &brokenClient{header: make(http.Header)}
		client.left.Store(writes)
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.srv.Handler().ServeHTTP(client, request(http.MethodGet, "/api/v1/events", withBearer(h.token)))
		}()

		// The hello event is the first write. Each event after it is one
		// more.
		for range writes {
			waitFor(t, "the stream to subscribe", func() bool {
				select {
				case <-done:
					return true
				default:
					return h.hub.Subscribers() == 1
				}
			})
			h.hub.Publish("models", "an event")
		}
		select {
		case <-done:
		case <-time.After(waitTime):
			t.Fatalf("the stream did not end after %d writes that work", writes)
		}
		if got := h.hub.Subscribers(); got != 0 {
			t.Errorf("the hub has %d subscribers after the stream ended, want 0", got)
		}
	}
}

// A stream needs a writer that can flush. Behind a writer that cannot, the
// stream ends at once. It must not wait for events that it cannot send.
func TestEventStreamEndsBehindAWriterThatCannotFlush(t *testing.T) {
	h := newHarness(t)
	rec := httptest.NewRecorder()
	// The struct has the three methods of a ResponseWriter and no Flush.
	w := struct{ http.ResponseWriter }{rec}
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.srv.Handler().ServeHTTP(w, request(http.MethodGet, "/api/v1/events", withBearer(h.token)))
	}()
	select {
	case <-done:
	case <-time.After(waitTime):
		t.Fatal("the stream waits behind a writer that cannot flush")
	}
	if got := h.hub.Subscribers(); got != 0 {
		t.Errorf("the hub has %d subscribers, want 0", got)
	}
}

func TestValidTopic(t *testing.T) {
	tests := map[string]bool{
		"models":                        true,
		"models.loaded":                 true,
		"engine-updates":                true,
		"doctor_checks":                 true,
		"v2":                            true,
		strings.Repeat("a", maxTopic):   true,
		"":                              false,
		strings.Repeat("a", maxTopic+1): false,
		"Models":                        false,
		"my models":                     false,
		"models\n":                      false,
		"models\r":                      false,
		"models:loaded":                 false,
		"models/loaded":                 false,
		"modèles":                       false,
		"models\x00":                    false,
	}
	for name, want := range tests {
		if got := validTopic(name); got != want {
			t.Errorf("validTopic(%q) = %v, want %v", name, got, want)
		}
	}
	for _, reserved := range []string{"hello", "lagged"} {
		if streamable(reserved) {
			t.Errorf("streamable(%q) = true, want false: the stream sends this topic itself", reserved)
		}
	}
	if !streamable("models") {
		t.Error(`streamable("models") = false, want true`)
	}
}
