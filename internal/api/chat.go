package api

import (
	"net/http"
)

// chatPath is the path of the chat route inside the gateway.
const chatPath = "/v1/chat/completions"

// chatRoutePath is the path of the chat route of the control API. The body
// of a request to it is limited by the gateway, not by checkBody.
const chatRoutePath = "/api/v1/chat/completions"

// handleChat passes a chat completion of the workbench to the gateway, so
// the workbench needs neither the gateway port nor a key. The control
// checks have run: the caller has a session, and the Host, Origin and
// content type are right. The gateway limits the body.
//
// The answer is the answer of the gateway, a stream included, in the shape of
// the OpenAI API: a chat client reads that shape, not the error shape of this
// API. The gateway removes the credentials of the request. They are removed
// here too, so that no change of the gateway can send the token of the
// workbench to an engine.
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	chat := s.services.Chat
	if chat == nil {
		writeNotAvailable(w, "chat")
		return
	}
	out := r.Clone(r.Context())
	out.URL.Path, out.URL.RawPath = chatPath, ""
	out.RequestURI = ""
	out.Header.Del("Authorization")
	out.Header.Del("Cookie")
	chat.ServeHTTP(w, out)
}
