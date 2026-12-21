package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// chatRoute is the path of the chat route of the admin API.
const chatRoute = "/api/v1/chat/completions"

// ChatStream posts a streamed chat to the control route and returns the body
// of a 2xx answer, open, for the caller to read and close. An error answer is
// a *Error: the admin API shape first, then the OpenAI shape, whose
// error.code (or error.type when code is null) becomes Code.
//
// The stream has no size limit and no timeout of its own. Only ctx ends it.
func (c *Client) ChatStream(ctx context.Context, req apitypes.ChatRequest) (io.ReadCloser, error) {
	resp, err := c.send(ctx, http.MethodPost, chatRoute, req, "text/event-stream", true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		return nil, chatError(resp)
	}
	return resp.Body, nil
}

// chatError turns an error answer of the chat route into a *Error. It reads
// the admin shape first, then the OpenAI shape.
func chatError(resp *http.Response) error {
	e := &Error{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	if err != nil {
		return e
	}
	var admin apitypes.ErrorBody
	if json.Unmarshal(data, &admin) == nil && admin.Error.Code != "" {
		e.Code = admin.Error.Code
		e.Message = admin.Error.Message
		e.Detail = admin.Error.Detail
		return e
	}
	var openai apitypes.ChatFaultBody
	if json.Unmarshal(data, &openai) == nil {
		switch {
		case openai.Error.Code != nil && *openai.Error.Code != "":
			e.Code = *openai.Error.Code
		case openai.Error.Type != "":
			e.Code = openai.Error.Type
		}
		if openai.Error.Message != "" {
			e.Message = openai.Error.Message
		}
	}
	return e
}
