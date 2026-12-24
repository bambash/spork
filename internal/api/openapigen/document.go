package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api"
	"github.com/bambash/spork/internal/api/apitypes"
)

// infoDescription is info.description. It says what the description promises
// and what it does not.
const infoDescription = "The control API of Spork. The API can change in any release. " +
	"A request that this description does not cover gets these codes: " +
	"405 method_not_allowed for a route with another method, " +
	"404 not_found for a path with no route, " +
	"and 408, 413 or 415 on a route without a body. " +
	"The server refuses a request field that the description does not name."

// localOnlySentence is added to the description of a route that refuses a
// session of another machine over plain HTTP. It states the rule of
// requireLocal in the api package.
const localOnlySentence = "A session that uses plain HTTP from another machine cannot call this route. " +
	"The admin token, a session of this machine, and a session over HTTPS can."

// commonNames names the response component of each common status.
var commonNames = map[int]string{
	http.StatusUnauthorized:        "Unauthorized",
	http.StatusForbidden:           "Refused",
	http.StatusInternalServerError: "InternalError",
	http.StatusServiceUnavailable:  "StateUnreadable",
}

// pathParam matches one {name} of a route pattern.
var pathParam = regexp.MustCompile(`\{([^}]*)\}`)

// build returns the OpenAPI description of the control API, as JSON. The wire
// types are read by reflection, and their comments are read from typesDir.
func build(typesDir string) ([]byte, error) {
	notes, err := readComments(typesDir)
	if err != nil {
		return nil, err
	}
	b := newBuilder(reflect.TypeFor[apitypes.ErrorBody]().PkgPath(), notes)
	doc, err := b.document(api.Operations(), api.EventTypes())
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode the description: %w", err)
	}
	return buf.Bytes(), nil
}

// document returns the whole description. The error body and the event
// schema are components of their own, so they are made here even when no
// route reaches them directly.
func (b *builder) document(ops []api.Operation, events map[string]any) (map[string]any, error) {
	paths := map[string]map[string]any{}
	for _, op := range ops {
		item, ok := paths[op.Path]
		if !ok {
			item = map[string]any{}
			paths[op.Path] = item
		}
		o, err := b.operation(op)
		if err != nil {
			return nil, fmt.Errorf("describe %s %s: %w", op.Method, op.Path, err)
		}
		item[strings.ToLower(op.Method)] = o
	}
	if _, err := b.typeOf(reflect.TypeFor[apitypes.ErrorBody]()); err != nil {
		return nil, fmt.Errorf("describe the error body: %w", err)
	}
	event, err := b.serverEvent(events)
	if err != nil {
		return nil, err
	}
	b.schemas["ServerEvent"] = event
	b.schemas["GatewayError"] = gatewayError()
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "Spork control API",
			"version":     "v1",
			"description": infoDescription,
		},
		"paths": paths,
		"components": map[string]any{
			"schemas":         b.schemas,
			"responses":       commonResponses(),
			"securitySchemes": securitySchemes(),
		},
	}, nil
}

// operation returns the description of one route.
func (b *builder) operation(op api.Operation) (map[string]any, error) {
	out := map[string]any{"operationId": op.ID, "summary": op.Summary}
	description := op.Note
	if op.LocalOnly {
		description = strings.TrimSpace(description + " " + localOnlySentence)
	}
	if description != "" {
		out["description"] = description
	}
	params, err := pathParameters(op.Path)
	if err != nil {
		return nil, err
	}
	for _, q := range op.Query {
		params = append(params, queryParameter(q))
	}
	if len(params) > 0 {
		out["parameters"] = params
	}
	if op.Body != nil {
		schema, err := b.typeOf(reflect.TypeOf(op.Body))
		if err != nil {
			return nil, err
		}
		out["requestBody"] = map[string]any{"required": !op.BodyOptional, "content": jsonContent(schema)}
	}
	responses := map[string]any{}
	for status, want := range op.Answers {
		r, err := b.answer(status, want, op.Stream)
		if err != nil {
			return nil, err
		}
		responses[strconv.Itoa(status)] = r
	}
	for status, codes := range op.Errors {
		key := strconv.Itoa(status)
		if _, dup := responses[key]; dup {
			return nil, fmt.Errorf("the status %d is both an answer and an error", status)
		}
		if op.GatewayErrors {
			responses[key] = gatewayErrorResponse(status, codes)
			continue
		}
		responses[key] = errorResponse(status, codes)
	}
	if op.GatewayErrors {
		responses["default"] = map[string]any{
			"description": "An error of the gateway or of an engine, in the shape of the OpenAI API.",
			"content":     jsonContent(map[string]any{"$ref": "#/components/schemas/GatewayError"}),
		}
		// A stream that fails ends with an error event, which is not a chunk.
		if ok, _ := responses["200"].(map[string]any); ok != nil && op.Stream != nil {
			if content, _ := ok["content"].(map[string]any); content != nil {
				if sse, _ := content["text/event-stream"].(map[string]any); sse != nil {
					sse["x-spork-event-schema"] = map[string]any{"anyOf": []any{
						sse["x-spork-event-schema"],
						map[string]any{"$ref": "#/components/schemas/GatewayError"},
					}}
				}
			}
		}
	}
	out["responses"] = responses
	out["security"] = securityOf(op.Access)
	if op.LocalOnly {
		out["x-spork-local-only"] = true
	}
	if len(op.Needs) > 0 {
		out["x-spork-features"] = op.Needs
	}
	return out, nil
}

// pathParameters returns the parameter of each {name} in a path. A wildcard
// {name...} has no rule.
func pathParameters(path string) ([]any, error) {
	var out []any
	for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
		name := m[1]
		if strings.HasSuffix(name, "...") {
			return nil, fmt.Errorf("the path %s has the wildcard {%s}, which has no rule", path, name)
		}
		out = append(out, map[string]any{
			"name":     name,
			"in":       "path",
			"required": true,
			"schema":   map[string]any{"type": "string"},
		})
	}
	return out, nil
}

// queryParameter returns the description of one query parameter.
func queryParameter(q api.Parameter) map[string]any {
	out := map[string]any{
		"name":     q.Name,
		"in":       "query",
		"required": q.Required,
		"schema":   map[string]any{"type": q.Type},
	}
	if q.Description != "" {
		out["description"] = q.Description
	}
	return out
}

// jsonContent is the content of a JSON body with the schema.
func jsonContent(schema map[string]any) map[string]any {
	return map[string]any{"application/json": map[string]any{"schema": schema}}
}

// answer returns the response of a success status. A stream answers with
// text/event-stream on status 200, and with one JSON object too when the
// stream says so.
func (b *builder) answer(status int, want any, stream *api.Stream) (map[string]any, error) {
	out := map[string]any{"description": http.StatusText(status)}
	content := map[string]any{}
	switch {
	case stream != nil && status == http.StatusOK:
		event, err := b.eventSchema(stream)
		if err != nil {
			return nil, err
		}
		content["text/event-stream"] = map[string]any{
			"schema":               map[string]any{"type": "string"},
			"x-spork-event-schema": event,
		}
		if stream.AlsoJSON {
			content["application/json"] = map[string]any{"schema": map[string]any{"type": "object"}}
		}
	case want != nil:
		schema, err := b.typeOf(reflect.TypeOf(want))
		if err != nil {
			return nil, err
		}
		content["application/json"] = map[string]any{"schema": schema}
	}
	if len(content) > 0 {
		out["content"] = content
	}
	return out, nil
}

// eventSchema returns the schema of one event of a stream. A stream with no
// event type has the events of the whole stream.
func (b *builder) eventSchema(s *api.Stream) (map[string]any, error) {
	if s.Event == nil {
		return map[string]any{"$ref": "#/components/schemas/ServerEvent"}, nil
	}
	return b.typeOf(reflect.TypeOf(s.Event))
}

// serverEvent returns the schema of one event of the event stream. It has one
// variant for each topic, and the variant sets the topic and the type of data.
func (b *builder) serverEvent(events map[string]any) (map[string]any, error) {
	envelope, err := b.typeOf(reflect.TypeFor[apitypes.EventEnvelope]())
	if err != nil {
		return nil, err
	}
	variants := []any{}
	for _, topic := range slices.Sorted(maps.Keys(events)) {
		data, err := b.typeOf(reflect.TypeOf(events[topic]))
		if err != nil {
			return nil, fmt.Errorf("the topic %s: %w", topic, err)
		}
		variants = append(variants, map[string]any{"allOf": []any{
			envelope,
			map[string]any{
				"type":       "object",
				"properties": map[string]any{"topic": map[string]any{"const": topic}, "data": data},
				"required":   []string{"topic", "data"},
			},
		}})
	}
	return map[string]any{
		"description": "One event of the stream. Its topic says what its data holds.",
		"oneOf":       variants,
	}, nil
}

// errorResponse returns the response of an error status. The codes of a
// common status that are the codes of its common response refer to it.
func errorResponse(status int, codes []string) map[string]any {
	if ref, ok := commonRef(status, codes); ok {
		return map[string]any{"$ref": ref}
	}
	return map[string]any{
		"description": http.StatusText(status),
		"content":     jsonContent(errorSchema(codes)),
	}
}

// commonRef returns the reference to the common response of a status, when
// the codes of the route are the codes of that response.
func commonRef(status int, codes []string) (string, bool) {
	name, ok := commonNames[status]
	if !ok {
		return "", false
	}
	want := api.CommonErrors()[status]
	slices.Sort(want)
	got := slices.Clone(codes)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		return "", false
	}
	return "#/components/responses/" + name, true
}

// gatewayErrorResponse returns the response of an error status of a route
// that the gateway answers too. The body is either the body of this API with
// one of the codes, or the body of the gateway.
func gatewayErrorResponse(status int, codes []string) map[string]any {
	return map[string]any{
		"description": http.StatusText(status),
		"content": jsonContent(map[string]any{"anyOf": []any{
			errorSchema(codes),
			map[string]any{"$ref": "#/components/schemas/GatewayError"},
		}}),
	}
}

// gatewayError is the body of an error that the gateway or an engine sends in
// the shape of the OpenAI API. An engine passes its own refusal on unchanged,
// so only the message is required. Other fields can be there.
func gatewayError() map[string]any {
	return map[string]any{
		"type": "object",
		"description": "An error in the shape of the OpenAI API, from the gateway or from an engine. " +
			"Other fields can be there: the gateway sends param, and for a failed load failure_class, " +
			"failure_code and failed_at. An engine can send its own type and code, or none.",
		"required": []string{"error"},
		"properties": map[string]any{
			"error": map[string]any{
				"type":        "object",
				"description": "The error.",
				"required":    []string{"message"},
				"properties": map[string]any{
					"message": map[string]any{"type": "string", "description": "The text for people."},
				},
			},
		},
	}
}

// errorSchema is the schema of an error body whose code is one of codes.
func errorSchema(codes []string) map[string]any {
	return map[string]any{"allOf": []any{
		map[string]any{"$ref": "#/components/schemas/ErrorBody"},
		map[string]any{
			"type": "object",
			"properties": map[string]any{
				"error": map[string]any{
					"type":       "object",
					"properties": map[string]any{"code": map[string]any{"enum": codes}},
				},
			},
		},
	}}
}

// commonResponses returns the responses that the common statuses share.
func commonResponses() map[string]any {
	common := api.CommonErrors()
	descriptions := map[string]string{
		"Unauthorized":    "The request has no valid credential, or the route takes the admin token only.",
		"Refused":         "The Host header, the origin or the transport of the request is refused.",
		"InternalError":   "The daemon failed while it worked on the request. Its log has the cause.",
		"StateUnreadable": "A file of the home folder exists and cannot be read. Nothing was changed.",
	}
	out := map[string]any{}
	for status, name := range commonNames {
		codes := common[status]
		slices.Sort(codes)
		out[name] = map[string]any{
			"description": descriptions[name],
			"content":     jsonContent(errorSchema(codes)),
		}
	}
	return out
}

// securitySchemes returns the two bearer schemes of the API.
func securitySchemes() map[string]any {
	return map[string]any{
		"adminToken": map[string]any{
			"type":        "http",
			"scheme":      "bearer",
			"description": "The admin token of the daemon. It is a secret: keep it out of logs and addresses.",
		},
		"session": map[string]any{
			"type":        "http",
			"scheme":      "bearer",
			"description": "The credential of a workbench session, made by a sign-in. It belongs to one run of the daemon and is not a fixed token.",
		},
	}
}

// securityOf returns the security requirement of an access name.
func securityOf(access string) []any {
	switch access {
	case "open":
		return []any{}
	case "session":
		return []any{
			map[string]any{"session": []any{}},
			map[string]any{"adminToken": []any{}},
		}
	case "admin":
		return []any{map[string]any{"adminToken": []any{}}}
	default:
		panic("openapigen: the access " + access + " has no security requirement")
	}
}
