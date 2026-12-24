package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/bambash/spork/internal/httpguard"
	"github.com/bambash/spork/internal/modelname"
)

// kind says how the gateway answers a path of the allow-list.
type kind int

const (
	// kindProxy passes the request to an engine.
	kindProxy kind = iota
	// kindModels answers from the list of targets and, with a Demand, the models of the fleet.
	kindModels
	// kindHealth answers that the gateway runs.
	kindHealth
)

// entry is one line of the allow-list.
type entry struct {
	method string
	kind   kind
}

// allowed is the allow-list: the paths of the engine contract, each with
// the one method that it takes. Every other request is answered by the
// gateway itself and reaches no engine.
var allowed = map[string]entry{
	"/v1/chat/completions":      {http.MethodPost, kindProxy},
	"/v1/completions":           {http.MethodPost, kindProxy},
	"/v1/responses":             {http.MethodPost, kindProxy},
	"/v1/embeddings":            {http.MethodPost, kindProxy},
	"/v1/messages":              {http.MethodPost, kindProxy},
	"/v1/messages/count_tokens": {http.MethodPost, kindProxy},
	"/v1/models":                {http.MethodGet, kindModels},
	"/health":                   {http.MethodGet, kindHealth},
}

// call is the record of one request, for the log. An observer of the
// gateway, such as the request log, reads it too.
type call struct {
	// start is when the gateway received the request.
	start    time.Time
	instance string
	code     string
	// failed is the status of an error that took the place of the reply after a
	// load on demand, or 0. A stream has sent the status 200 by then, so the log
	// and the observer read the status here.
	failed int
	listed bool
	// keyID and keyName name the API key of a request that passed the key
	// check of the public listener. Both are empty for a request without a
	// key. They never hold the value of the key.
	keyID   string
	keyName string
	// scope is the scope of that key, or empty.
	scope Scope
}

// recorder keeps the status and the size of an answer for the log.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

// WriteHeader keeps the first final status.
func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

// Write counts the bytes. A write without a status is a 200.
func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap gives the real writer to http.ResponseController, which flushes a
// stream and sets deadlines.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// serve answers one request. The public handler runs the checks of a
// loopback listener first.
func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, public bool) {
	start := g.clock.Now()
	tp := g.tapFor(w)
	rec := &recorder{ResponseWriter: tp.writerOr(w)}
	c := &call{start: start}
	finished := false
	defer func() {
		status := rec.status
		if status == 0 {
			status = http.StatusOK
			if !finished {
				// The proxy aborts the connection of a caller when the
				// engine fails in the middle of a reply.
				status = http.StatusBadGateway
			}
		}
		if c.failed != 0 {
			status = c.failed
		}
		// A stream sends 200 before the engine fails in it. The log and the
		// observer get a failure (D1585).
		if c.code == codeEngineError && status < http.StatusInternalServerError {
			status = http.StatusInternalServerError
		}
		// forward panics when a reply breaks off after its head. The client saw
		// the status of the head; the log and the observer get the failure. A
		// caller that went away, and a cut by the stop of Spork, are not a
		// failure of the engine.
		if !finished && c.code == "" && r.Context().Err() == nil {
			status, c.code = http.StatusBadGateway, codeReplyAborted
		}
		g.logRequest(r, c, status, g.clock.Now().Sub(start), rec.bytes)
		g.observe(r, c, tp, status, start)
	}()
	// The time limit of a body starts with the request. A request with no
	// body gets none: net/http then reads ahead in the background, and a
	// deadline there would cancel the request.
	if r.ContentLength != 0 {
		_ = http.NewResponseController(rec).SetReadDeadline(time.Now().Add(g.bodyGrace))
	}
	g.handle(rec, r, c, public)
	finished = true
}

// logRequest writes the one log line of a request. It holds no header, no
// query and no body. The path is logged only when the allow-list has it, so
// a caller cannot fill the log with a path of its own.
func (g *Gateway) logRequest(r *http.Request, c *call, status int, took time.Duration, out int64) {
	shown := "-"
	if c.listed {
		shown = r.URL.Path
	}
	level := slog.LevelInfo
	switch {
	case status >= 500 && status != http.StatusServiceUnavailable:
		level = slog.LevelWarn
	case !c.listed, c.code == codeForbiddenHost, c.code == codeForbiddenOrigin:
		// Any page in the browser can send these without end.
		level = slog.LevelDebug
	}
	attrs := []slog.Attr{
		slog.String("method", r.Method),
		slog.String("path", shown),
		slog.String("instance", c.instance),
		slog.Int("status", status),
		slog.Duration("duration", took),
		slog.Int64("bytes_out", out),
	}
	if c.code != "" {
		attrs = append(attrs, slog.String("code", c.code))
	}
	if c.keyID != "" {
		attrs = append(attrs, slog.String("key", c.keyID))
	}
	g.log.LogAttrs(r.Context(), level, "gateway request", attrs...)
}

// refuse answers with a problem and notes its code for the log.
func refuse(w http.ResponseWriter, r *http.Request, c *call, p problem) {
	c.code = p.code
	writeProblem(w, r, p)
}

func (g *Gateway) handle(w http.ResponseWriter, r *http.Request, c *call, public bool) {
	if public {
		if !g.checkHeaders(w, r, c) {
			return
		}
	}

	// The allow-list matches the exact path. A path that cleaning would
	// change, or that carries an escaped slash, is not on the list: the
	// engine could read it as another path.
	p := r.URL.Path
	ent, ok := allowed[p]
	if !ok || r.URL.RawPath != "" || path.Clean(p) != p || r.Method == http.MethodOptions {
		refuse(w, r, c, problem{http.StatusNotFound, codeNotFound,
			"The gateway has no such route. It serves the OpenAI and Anthropic APIs, such as /v1/chat/completions and /v1/messages."})
		return
	}
	c.listed = true
	if r.Method != ent.method {
		w.Header().Set("Allow", ent.method)
		refuse(w, r, c, problem{http.StatusMethodNotAllowed, codeMethodNotAllowed,
			"This route does not take the method " + r.Method + ". Use " + ent.method + "."})
		return
	}

	if public && !g.checkKey(w, r, c, ent) {
		return
	}

	// A gateway that stops takes no new request for a model. The model list
	// and the health route still answer.
	if ent.kind == kindProxy && g.demand != nil && g.demand.isStopping() {
		refuse(w, r, c, gatewayStopping)
		return
	}
	switch ent.kind {
	case kindHealth:
		g.serveHealth(w)
	case kindModels:
		g.serveModels(w, r)
	default:
		g.serveProxy(w, r, c, p)
	}
}

// checkHeaders makes the checks of the public listener. It answers and
// returns false when one fails.
func (g *Gateway) checkHeaders(w http.ResponseWriter, r *http.Request, c *call) bool {
	if headerLines(r.Header) > maxHeaders {
		refuse(w, r, c, tooManyHeaders)
		return false
	}
	h := g.held.Load()
	var hosts, origins []string
	if h != nil {
		hosts, origins = h.hosts, h.origins
	}
	// A page can make its own name resolve to a loopback address. The
	// browser still sends the name of the page as the host.
	if !httpguard.AllowedHost(r.Host, hosts) {
		refuse(w, r, c, problem{http.StatusForbidden, codeForbiddenHost, hostMessage(h)})
		return false
	}
	// The gateway answers no preflight, so a browser sends no request that
	// needs one.
	if r.Method == http.MethodOptions {
		refuse(w, r, c, problem{http.StatusNotFound, codeNotFound, "The gateway answers no OPTIONS requests."})
		return false
	}
	// A program sends no Origin header. A page always does.
	if origin := r.Header.Get("Origin"); origin != "" && !httpguard.AllowedOrigin(origin, origins) {
		refuse(w, r, c, refusedOrigin)
		return false
	}
	if httpguard.CrossOriginFetch(r.Header.Get("Sec-Fetch-Site")) {
		refuse(w, r, c, refusedOrigin)
		return false
	}
	// A form of another site can send no JSON without a preflight.
	if r.Method == http.MethodPost && !httpguard.JSONContentType(r.Header.Get("Content-Type")) {
		refuse(w, r, c, problem{http.StatusUnsupportedMediaType, codeUnsupportedContent,
			"The gateway takes JSON only. Send the body with the content type application/json."})
		return false
	}
	return true
}

var refusedOrigin = problem{http.StatusForbidden, codeForbiddenOrigin,
	"The gateway takes no requests from web pages. Call it from a program on this machine, such as an SDK or curl."}

func (g *Gateway) serveHealth(w http.ResponseWriter) {
	writeJSON(w, map[string]any{"status": "ok", "instances": len(g.targets.Targets())})
}

func (g *Gateway) serveModels(w http.ResponseWriter, r *http.Request) {
	created := g.clock.Now().Unix()
	targets := g.targets.Targets()
	var data []map[string]any
	if g.demand != nil {
		data = g.demand.list(r.Context(), targets, created)
	} else {
		data = loadedEntries(targets, created)
	}
	sort.Slice(data, func(i, j int) bool { return data[i]["id"].(string) < data[j]["id"].(string) })
	writeJSON(w, map[string]any{"object": "list", "data": data})
}

// loadedEntries returns an entry of the model list for each loaded model,
// under its served name.
func loadedEntries(targets []Target, created int64) []map[string]any {
	seen := map[string]bool{}
	data := []map[string]any{}
	for _, t := range targets {
		if len(t.Names) == 0 || seen[t.Names[0]] {
			continue
		}
		seen[t.Names[0]] = true
		data = append(data, map[string]any{"id": t.Names[0], "object": "model", "created": created, "owned_by": "spork"})
	}
	return data
}

func writeJSON(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(append(body, '\n'))
}

// forwardReady forwards the request to a ready target and counts it while the
// request runs. It returns false, and forwards nothing, when a swap is about
// to stop the target.
func (g *Gateway) forwardReady(w http.ResponseWriter, r *http.Request, c *call, route string, body *heldBody, t Target) bool {
	if !g.demand.acquire(t.InstanceID) {
		return false
	}
	defer g.demand.release(t.InstanceID)
	c.instance = t.InstanceID
	g.forward(w, r, c, route, body, t)
	return true
}

// tryReady forwards the request to the ready target t. It returns true when
// the request is answered: forwarded, or refused because the gateway stops or
// a replacement holds t. It returns false, and answers nothing, when a swap
// is about to stop t.
func (g *Gateway) tryReady(w http.ResponseWriter, r *http.Request, c *call, route string, body *heldBody, t Target) bool {
	if g.forwardReady(w, r, c, route, body, t) {
		return true
	}
	if g.demand.isStopping() {
		refuse(w, r, c, gatewayStopping)
		return true
	}
	// A replacement holds this instance: it takes no request while its
	// replies end. The request is refused here, not sent to a load.
	if g.demand.isHeld(t.InstanceID) {
		refuse(w, r, c, swapping)
		return true
	}
	return false
}

// serveProxy reads the body, picks the target and forwards the request.
// With load on demand, a request that names a servable model that is not
// loaded loads it first, when the engine of the model loads on demand. A
// request for a model of another engine only waits for a load of the model
// that runs already; without one it gets its answer at once.
func (g *Gateway) serveProxy(w http.ResponseWriter, r *http.Request, c *call, route string) {
	body, p := g.readBody(w, r)
	if p != nil {
		refuse(w, r, c, *p)
		return
	}
	// The chunks go back to the budget when the request ends, whatever
	// the end: a refusal, a reply, a client that leaves, or a panic.
	defer func() { _ = body.Close() }()
	facts, err := scanBody(body.chunks)
	if err != nil {
		refuse(w, r, c, modelProblem(err))
		return
	}
	name, named := facts.model, facts.named
	t, p := g.pick(name, named)
	retiring := false
	if p == nil {
		if g.demand == nil {
			c.instance = t.InstanceID
			g.forward(w, r, c, route, body, t)
			return
		}
		if named {
			if conflict := g.demand.aliasConflict(r.Context(), name, t, c.scope); conflict != nil {
				refuse(w, r, c, *conflict)
				return
			}
		}
		if g.tryReady(w, r, c, route, body, t) {
			return
		}
		// A swap is about to stop this instance.
		p, retiring = &swapping, true
	}
	if g.demand == nil || !named {
		refuse(w, r, c, *p)
		return
	}
	m, recipe, found, lp := g.demand.lookup(r.Context(), name, c.scope)
	// While a swap drains the loaded twin, the name answers as it does on
	// main: 503 model_busy, which a retry gets past.
	if lp != nil && !retiring {
		refuse(w, r, c, *lp)
		return
	}
	if !found {
		refuse(w, r, c, *p)
		return
	}
	// A draft is refused before the load checks, the scope check, a failed
	// load record and any swap, so a request for it stops and starts nothing.
	// The answer is the same with load on demand off: no load makes a draft
	// answer alone.
	if m.Draft {
		refuse(w, r, c, draftRefusal)
		return
	}
	// A model that the request cannot reach gets the answer of the plain name.
	reachable := g.reachable(m)
	if !reachable {
		recipe = ""
	}

	// The engine knows only the served name, so a request that used a short
	// name or a recipe carries the served name. A model with no served name
	// is named by its ID when a recipe was sent. From here the model is named
	// by its ID, which each target holds.
	served := m.Name
	if served == "" && recipe != "" {
		served = m.ID
	}
	sendAs(body, facts, served, m.ID)
	want := Want{ModelID: m.ID, Recipe: recipe}
	// A loaded model answers a name that takes it as it is loaded, or that
	// names its recipe. This holds with load on demand off, and for an engine
	// that does not load on demand.
	if !retiring {
		if t, ok := g.ready(want); ok {
			if g.tryReady(w, r, c, route, body, t) {
				return
			}
			// A swap is about to stop this instance. A request for a
			// retiring model gets model_busy, as the docs promise.
			p, retiring = &swapping, true
		}
	}
	// A recipe is answered for a model that the request can reach. A model that
	// the request cannot reach gets the answer of the plain name: the recipe
	// takes no part, so no load is started with it. Nothing loads or stops here.
	if recipe != "" {
		if modelname.CheckRecipe(recipe) != nil {
			refuse(w, r, c, recipeNotFound)
			return
		}
		known, err := g.demand.fleet.HasRecipe(m.ID, recipe)
		switch {
		case err != nil:
			refuse(w, r, c, unreadLoad)
			return
		case !known:
			refuse(w, r, c, recipeNotFound)
			return
		}
	}

	if !g.demand.enabled {
		refuse(w, r, c, *p)
		return
	}
	// A model of an engine that does not load on demand is never loaded
	// here. This check comes before the scope, the record of a failed load
	// and any drain, so such a request starts, stops, drains and waits for
	// nothing, unless a load of the model runs already.
	loading := ""
	if !g.demand.onDemand(m) {
		if retiring {
			refuse(w, r, c, *p)
			return
		}
		if loading = g.demand.fleet.Loading(want); loading == "" {
			// The load can have become ready between the first pick and this check.
			if t, ok := g.ready(want); ok && g.forwardReady(w, r, c, route, body, t) {
				return
			}
			if g.demand.isStopping() {
				refuse(w, r, c, gatewayStopping)
				return
			}
			refuse(w, r, c, g.demand.notOnDemand())
			return
		}
	}
	if c.scope == ScopeInference {
		if retiring {
			refuse(w, r, c, swapping)
			return
		}
		refuse(w, r, c, refusedLoadScope)
		return
	}
	if loading != "" {
		g.serveLoad(w, r, c, route, body, want, facts.stream, func(ctx context.Context) error {
			return g.demand.awaitReady(ctx, want, loading)
		})
		return
	}
	// A load that the fleet does not try gets its answer at once, also for
	// a stream: nothing waits.
	if failed := g.demand.refusal(r.Context(), want); failed != nil {
		endFailedLoad(w, r, c, false, failed)
		return
	}
	g.serveLoad(w, r, c, route, body, want, facts.stream, func(ctx context.Context) error {
		return g.demand.await(ctx, want)
	})
}

// reachable reports whether a request can reach the model: the model is loaded,
// a load of it runs while load on demand is on, or load on demand can load it.
// Load on demand can load a model when it is on, the engine of the model loads
// on demand, and the engine copy can load the model.
func (g *Gateway) reachable(m Model) bool {
	if _, ok := g.ready(Want{ModelID: m.ID}); ok {
		return true
	}
	if !g.demand.enabled {
		return false
	}
	if g.demand.fleet.Loading(Want{ModelID: m.ID}) != "" {
		return true
	}
	return g.demand.onDemand(m) && !m.Unsupported
}

// ready returns the ready target that want asks for: the model, and the
// recipe when the request names one. A request without a recipe takes the
// model with any recipe.
func (g *Gateway) ready(want Want) (Target, bool) {
	for _, t := range g.targets.Targets() {
		if want.metBy(t.ModelID, t.Recipe) {
			return t, true
		}
	}
	return Target{}, false
}

// bodyTooSlow answers a body that did not arrive within its time limit.
var bodyTooSlow = problem{http.StatusRequestTimeout, codeRequestTimeout,
	"The request body arrived too slowly, so Spork stopped reading it. Send the request again."}

// readBody reads the body into chunks that the budget of the gateway charges.
// A body of one byte more than the limit is too large, and the gateway
// reads no further than that. A chunk is charged when it is made, and the
// budget refuses it when the other bodies hold the rest: then the request
// gets gatewayBusy and waits for nothing. A body larger than smallBody can
// use the budget less its reserve, so a few large bodies leave room for small
// ones. The body has a total time limit that grows with its bytes, and an
// idle limit between two bytes (see pacedBody). Once the whole body is read,
// the deadline is cleared, so that it cannot end the reply that runs after
// the body. Every problem closes the chunks that were read.
func (g *Gateway) readBody(w http.ResponseWriter, r *http.Request) (*heldBody, *problem) {
	tooLarge := &problem{http.StatusRequestEntityTooLarge, codeBodyTooLarge,
		"The request body is larger than the limit of " + strconv.FormatInt(g.limit, 10) +
			" bytes. Send a shorter prompt or fewer images."}
	if r.ContentLength > g.limit {
		return nil, tooLarge
	}
	rc := http.NewResponseController(w)
	paced := &pacedBody{r: r.Body, rc: rc, now: time.Now, start: time.Now(), grace: g.bodyGrace, idle: g.bodyIdle}
	b := &heldBody{budget: &g.buffers}
	for {
		// The chunks grow with the body, so a short body needs no large
		// chunk. The last chunk asks for one byte more than the limit, so a
		// body over the limit shows itself.
		size := min(max(b.size, firstChunk), largestChunk, g.limit+1-b.size)
		if r.ContentLength >= 0 {
			size = max(1, min(size, r.ContentLength-b.size+1))
		}
		// A body with no length counts as small only up to smallBody. The chunk
		// that starts before the border ends one byte past it at most, so the
		// small bytes stay within smallBody plus one byte.
		if r.ContentLength < 0 && b.size <= smallBody {
			size = min(size, smallBody+1-b.size)
		}
		// A body that declares more than smallBody is large from its first
		// chunk. A body with no length counts as small until it passes smallBody.
		small := b.size <= smallBody && r.ContentLength <= smallBody
		if !g.buffers.take(size, small) {
			_ = b.Close()
			return nil, &gatewayBusy
		}
		chunk := make([]byte, size)
		n, err := fill(paced, chunk)
		if n == 0 {
			g.buffers.give(size)
		} else {
			b.chunks = append(b.chunks, chunk[:n])
			b.size += int64(n)
		}
		if err != nil && !errors.Is(err, io.EOF) {
			_ = b.Close()
			if errors.Is(err, os.ErrDeadlineExceeded) {
				return nil, &bodyTooSlow
			}
			return nil, &problem{http.StatusBadRequest, codeInvalidRequest, "Spork could not read the request body."}
		}
		if b.size > g.limit {
			_ = b.Close()
			return nil, tooLarge
		}
		if err != nil {
			break
		}
	}
	_ = rc.SetReadDeadline(time.Time{})
	return b, nil
}

// fill reads into p until p is full or a read fails. Unlike io.ReadFull, it
// returns io.EOF as it is: the end of a body is not an error here.
func fill(r io.Reader, p []byte) (int, error) {
	n := 0
	for n < len(p) {
		m, err := r.Read(p[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// pick finds the target for a request. named says whether the body has a
// model field.
func (g *Gateway) pick(name string, named bool) (Target, *problem) {
	targets := g.targets.Targets()
	if len(targets) == 0 {
		return Target{}, &problem{http.StatusServiceUnavailable, codeNoModelRunning,
			"No model is loaded. Load one in the Spork workbench or with the spork command, then send the request again."}
	}
	if !named {
		if len(targets) == 1 {
			return targets[0], nil
		}
		return Target{}, &problem{http.StatusBadRequest, codeInvalidRequest,
			"More than one model is loaded, so the request must name one in the model field. GET /v1/models lists the names."}
	}
	for _, t := range targets {
		if slices.Contains(t.Names, name) {
			return t, nil
		}
	}
	return Target{}, &problem{http.StatusNotFound, codeModelNotFound,
		"No loaded model has the name in the model field. GET /v1/models lists the names, or load the model first."}
}

var (
	errNotJSONObject = errors.New("the request body is not a JSON object")
	errModelNotText  = errors.New("the model field is not a text")
)

// modelProblem is the answer for a body that scanBody cannot read.
func modelProblem(err error) problem {
	message := "The request body must be a JSON object."
	if errors.Is(err, errTooDeep) {
		message = "The request body nests deeper than " + strconv.Itoa(maxDepth) + " levels."
	}
	if errors.Is(err, errModelNotText) {
		message = "The model field must be a text."
	}
	return problem{http.StatusBadRequest, codeInvalidRequest, message}
}

// maxDepth is how deep a body may nest, the top-level object included. A
// body of nested arrays costs the scan a call for each level, so the scan
// stops at the limit and the stack stays small.
const maxDepth = 128

var errTooDeep = errors.New("the request body nests too deep")
