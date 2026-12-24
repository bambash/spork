package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/bambash/spork/internal/engine"
)

// engineRefusedMessage is the message of an error event for a request that the
// engine refused with no text that the gateway can read.
const engineRefusedMessage = "The engine refused this request and gave no reason."

// responsesError is the error object of the Responses API. Its failure fields
// are those of a failed load, as in the other APIs.
type responsesError struct {
	Type    string  `json:"type"`
	Code    *string `json:"code"`
	Message string  `json:"message"`
	Param   *string `json:"param"`
	failureFields
}

// responsesErrorEvent is the error event of the Responses API. The fields at
// the root are the documented form. Client libraries also read the nested
// object, and some raise an error only for that one, so the event holds both
// (D1696).
type responsesErrorEvent struct {
	Type           string         `json:"type"`
	SequenceNumber int64          `json:"sequence_number"`
	Code           *string        `json:"code"`
	Message        string         `json:"message"`
	Param          *string        `json:"param"`
	Error          responsesError `json:"error"`
}

// responsesFailedEvent is the response.failed event of the Responses API. Its
// response holds only what the gateway knows: it has no ID, no time, no model
// and no output, because the gateway invents none of them (D1696).
type responsesFailedEvent struct {
	Type           string               `json:"type"`
	SequenceNumber int64                `json:"sequence_number"`
	Response       failedResponseObject `json:"response"`
}

type failedResponseObject struct {
	Object string              `json:"object"`
	Status string              `json:"status"`
	Error  failedResponseError `json:"error"`
}

type failedResponseError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// events returns the two events that end a failed stream: error, and then
// response.failed. sequence is the number of the first one. The caller writes
// them in one call.
func (e responsesError) events(sequence int64) string {
	// Every field is a text, a number or null, so this does not fail.
	first, _ := json.Marshal(responsesErrorEvent{
		Type: "error", SequenceNumber: sequence,
		Code: e.Code, Message: e.Message, Param: e.Param, Error: e,
	})
	second, _ := json.Marshal(responsesFailedEvent{
		Type: "response.failed", SequenceNumber: sequence + 1,
		Response: failedResponseObject{
			Object: "response", Status: "failed",
			Error: failedResponseError{Code: e.failedCode(), Message: e.Message},
		},
	})
	return "event: error\ndata: " + string(first) + "\n\n" +
		"event: response.failed\ndata: " + string(second) + "\n\n"
}

// failedCode returns the code for response.failed. The API has a closed list
// for it, and the list has no code for a refused request. Basalt also sends
// server_error when it refuses a request in a stream.
func (e responsesError) failedCode() string {
	if e.Code != nil {
		switch *e.Code {
		case "rate_limit_exceeded", "invalid_prompt":
			return *e.Code
		}
	}
	return codeServerError
}

// responsesProblem returns the error object for a problem of the gateway. The
// code of the gateway is not in the list of the Responses API, so a failure
// gets server_error and a refusal gets none. The log and the usage record keep
// the code of the gateway.
func responsesProblem(p problem, extra failureFields) responsesError {
	e := responsesError{Type: openAIType(p.status), Message: p.message, failureFields: extra}
	if p.status >= http.StatusInternalServerError {
		e.Code = textPointer(codeServerError)
	}
	return e
}

// responsesEngineError returns the error object for the JSON error body of an
// engine. A code of the engine stays (D1585-2). The code engine_error is the
// one that the gateway added, so it does not count as a code of the engine.
func responsesEngineError(status int, data []byte) responsesError {
	var body, object map[string]json.RawMessage
	// A body or an error of another shape leaves its map empty.
	_ = json.Unmarshal(data, &body)
	_ = json.Unmarshal(body["error"], &object)

	e := responsesError{Type: textOf(object["type"]), Message: textOf(object["message"])}
	if e.Type == "" {
		e.Type = openAIType(status)
	}
	// Some engines send the error as a text, or the message at the root.
	for _, raw := range []json.RawMessage{body["error"], body["message"]} {
		if e.Message == "" {
			e.Message = textOf(raw)
		}
	}
	failed := status >= http.StatusInternalServerError
	refused := engine.RefusesRequest(e.Message)
	if e.Message == "" {
		e.Message = engineRefusedMessage
		if failed {
			e.Message = engineErrorMessage
		}
	}
	if param := textOf(object["param"]); param != "" {
		e.Param = &param
	}
	switch code := textOf(object["code"]); {
	case code != "" && code != codeEngineError:
		e.Code = &code
	case failed && !refused:
		e.Code = textPointer(codeServerError)
	}
	return e
}

// textOf returns the text of a JSON value, or "" when it is no text.
func textOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func textPointer(s string) *string { return &s }

// nextSequence returns the sequence number that follows the last one in the
// whole events, or next when they hold none. A text of a reply cannot match
// the key, because its quotes are escaped.
func nextSequence(events []byte, next int64) int64 {
	i := bytes.LastIndex(events, []byte(`"sequence_number"`))
	if i < 0 {
		return next
	}
	line, _, _ := bytes.Cut(events[bytes.LastIndexByte(events[:i], '\n')+1:], []byte("\n"))
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return next
	}
	var e struct {
		SequenceNumber *int64 `json:"sequence_number"`
	}
	if json.Unmarshal(data, &e) != nil || e.SequenceNumber == nil {
		return next
	}
	return *e.SequenceNumber + 1
}
