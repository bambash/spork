package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
)

//go:generate go run ./openapigen -types apitypes -out openapi.json -routes ../../web/src/api/routes.gen.ts

// operation is what the description says about a route beyond routes.go.
type operation struct {
	// id is the operation ID: the handler name without "handle", with a small
	// first letter. Clients use it, so it stays when a handler is renamed.
	id      string
	summary string
	// note is more text for people. It can be empty.
	note string
	// body is a zero value of the request type, or nil without a body.
	body         any
	bodyOptional bool
	query        []Parameter
	// answers maps a success status to a zero value of its type. nil means
	// that the answer has no body.
	answers map[int]any
	// needs names the features without which the route answers not_available.
	needs     []string
	localOnly bool
	// rawPath marks a route that takes any text as its path parameter.
	rawPath bool
	// errors holds the codes of the route itself, by status. The common
	// codes are derived.
	errors map[int][]string
	stream *Stream
	// gatewayErrors says that the gateway answers the errors of the route, in
	// the shape of the OpenAI API as well as in the shape of this API. The
	// description allows both shapes on every error status.
	gatewayErrors bool
	// bodyByGateway says that the gateway reads the body, not the control
	// API. The control API then gives no code of its own for a bad body.
	bodyByGateway bool
}

// Parameter is one query parameter.
type Parameter struct {
	Name, Description string
	// Type is string, boolean or integer.
	Type     string
	Required bool
}

// Stream says that a success answer is a stream of server-sent events.
type Stream struct {
	// Event is a zero value of the type of one event, or nil for the events
	// of EventTypes.
	Event any
	// AlsoJSON says that the same status can carry one JSON object.
	AlsoJSON bool
}

// Operation is a route with its record.
type Operation struct {
	Method, Path, ID, Summary, Note string
	// Access is open, session or admin.
	Access       string
	LocalOnly    bool
	Needs        []string
	Query        []Parameter
	Body         any
	BodyOptional bool
	Answers      map[int]any
	Stream       *Stream
	// Errors holds every code that the route can answer, by status, sorted.
	Errors map[int][]string
	// GatewayErrors says that the errors of the route may be in the shape of
	// the OpenAI API, as well as in the shape of this API.
	GatewayErrors bool
}

// records holds the record of each route, by pattern. Each operations_*.go
// file adds its routes to operationRecords.
var records = operationRecords()

// operationRecords merges the records of the operations_*.go files. A pattern
// that two files hold is a mistake in the source, and it stops the package.
func operationRecords() map[string]operation {
	out := map[string]operation{}
	for _, part := range []map[string]operation{
		daemonOperations, authOperations, machineOperations, settingsOperations,
		modelOperations, fleetOperations, engineOperations, hubOperations, prepOperations,
		libraryOperations, integrationOperations, doctorOperations, benchOperations,
		notificationOperations, chatOperations,
	} {
		for pattern, rec := range part {
			if _, dup := out[pattern]; dup {
				panic("api: the route " + pattern + " has two records")
			}
			out[pattern] = rec
		}
	}
	return out
}

// requireRecords panics when a route has no record. It is a mistake in the
// source, and every test that builds a server finds it. A panic at start is
// right here: a route that the description does not name is a bug, not a
// condition to work around at run time.
func requireRecords(routes map[string]access) {
	for pattern := range routes {
		if _, ok := records[pattern]; !ok {
			panic("api: the route " + pattern + " has no record in operations_*.go")
		}
	}
}

// registeredRoutes returns the access of every route of routes.go, by
// pattern.
func registeredRoutes() map[string]access {
	s := &Server{mux: http.NewServeMux(), access: map[string]access{}}
	s.routes() // It only stores method values, so the empty server is enough.
	return s.access
}

// Operations returns every route, sorted by path and then method. Each route
// has a record: routes panics without one.
func Operations() []Operation {
	var out []Operation
	for pattern, who := range registeredRoutes() {
		if rec, ok := records[pattern]; ok {
			out = append(out, join(pattern, who, rec))
		}
	}
	slices.SortFunc(out, func(a, b Operation) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
	})
	return out
}

// EventTypes maps each topic of the event stream to a zero value of its
// data type.
func EventTypes() map[string]any {
	return map[string]any{
		apitypes.TopicHello:                 apitypes.EventHello{},
		apitypes.TopicLagged:                apitypes.EventLagged{},
		apitypes.TopicFleetInstance:         apitypes.Instance{},
		apitypes.TopicFleetPolicy:           apitypes.FleetPolicy{},
		apitypes.TopicVitals:                apitypes.Vitals{},
		apitypes.TopicHubDownload:           apitypes.HubDownload{},
		apitypes.TopicHubDownloadFinished:   apitypes.HubDownload{},
		apitypes.TopicNotification:          apitypes.NotificationChange{},
		apitypes.TopicChats:                 apitypes.ConversationChange{},
		apitypes.TopicPrepJob:               apitypes.PrepJob{},
		apitypes.TopicPrepJobFinished:       apitypes.PrepJob{},
		apitypes.TopicEngineInstall:         apitypes.EngineInstall{},
		apitypes.TopicEngineInstallFinished: apitypes.EngineInstall{},
	}
}

// CommonErrors returns the codes that the middleware gives, by status. The
// 401 and 503 rows belong to the routes that check a credential; join leaves
// them out of an open route.
func CommonErrors() map[int][]string {
	return map[int][]string{
		http.StatusUnauthorized: {apitypes.CodeUnauthorized},
		http.StatusForbidden: {
			apitypes.CodeForbiddenHost, apitypes.CodeForbiddenOrigin, apitypes.CodeHTTPSRequired,
		},
		http.StatusInternalServerError: {apitypes.CodeInternalError},
		http.StatusServiceUnavailable:  {apitypes.CodeStateUnreadable},
	}
}

// join makes the Operation of a route from its pattern, its access and its
// record. It adds the codes that follow from the access and the record.
func join(pattern string, who access, rec operation) Operation {
	method, path, _ := strings.Cut(pattern, " ")
	errs := map[int][]string{}
	add := func(status int, codes ...string) {
		errs[status] = append(errs[status], codes...)
	}
	for status, codes := range CommonErrors() {
		if who == open && (status == http.StatusUnauthorized || status == http.StatusServiceUnavailable) {
			continue
		}
		add(status, codes...)
	}
	if rec.body != nil {
		// The content type is checked for every body. The gateway reads the
		// body of a chat route, so the codes of reading it are its own.
		add(http.StatusUnsupportedMediaType, apitypes.CodeUnsupportedMediaType)
		if !rec.bodyByGateway {
			add(http.StatusBadRequest, apitypes.CodeInvalidJSON)
			add(http.StatusRequestTimeout, apitypes.CodeRequestTimeout)
			add(http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge)
		}
	}
	if len(rec.needs) > 0 {
		add(http.StatusServiceUnavailable, apitypes.CodeNotAvailable)
	}
	if rec.localOnly {
		add(http.StatusForbidden, apitypes.CodeLocalSessionRequired)
	}
	if strings.Contains(path, "{") && !rec.rawPath {
		add(http.StatusBadRequest, apitypes.CodeInvalidRequest)
	}
	for status, codes := range rec.errors {
		add(status, codes...)
	}
	for status, codes := range errs {
		slices.Sort(codes)
		errs[status] = slices.Compact(codes)
	}
	return Operation{
		Method:        method,
		Path:          path,
		ID:            rec.id,
		Summary:       rec.summary,
		Note:          rec.note,
		Access:        accessName(who),
		LocalOnly:     rec.localOnly,
		Needs:         rec.needs,
		Query:         rec.query,
		Body:          rec.body,
		BodyOptional:  rec.bodyOptional,
		Answers:       rec.answers,
		Stream:        rec.stream,
		Errors:        errs,
		GatewayErrors: rec.gatewayErrors,
	}
}

// accessName is the word of the description for an access.
func accessName(who access) string {
	switch who {
	case open:
		return "open"
	case tokenOnly:
		return "admin"
	case session:
		return "session"
	default:
		panic("api: an access has no name in the description")
	}
}
