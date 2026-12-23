package fake

import (
	"context"
	"net/http"
)

// faultText is the error that the fake engine reports for a failure inside a
// request. A real engine reports the same words.
const faultText = "an illegal memory access was encountered"

// The lines of the log that tell of a failure inside a request. The adapter
// reads them.
const (
	faultLine   = "fake engine: a request failed: " + faultText
	endedLine   = "fake engine: the engine ended, the next request starts it again: " + faultText
	restartLine = "fake engine: starting the engine again"
	runningLine = "fake engine: the engine runs again"
)

// faultDetail is the error object of a failure inside a request. It has no
// code, as Basalt writes it.
type faultDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// faultBody is the error of the OpenAI API for a failure inside a request.
type faultBody struct {
	Error faultDetail `json:"error"`
}

// anthropicFault is the error of the Messages API for a failure inside a
// request.
type anthropicFault struct {
	Type  string      `json:"type"`
	Error faultDetail `json:"error"`
}

// revive starts the engine again after a failure, and waits for its load. A
// request that comes while the engine is stopped or loads again waits here.
// It returns the error of ctx when the request ends first.
func (s *Server) revive(ctx context.Context) error {
	now := s.cfg.Clock.Now()
	s.mu.Lock()
	first := s.broken
	if first {
		s.broken, s.back = false, now.Add(s.load)
	}
	wait := s.back.Sub(now)
	s.mu.Unlock()
	if first {
		s.cfg.Print(restartLine)
	}
	if wait > 0 {
		if err := s.cfg.Clock.Sleep(ctx, wait); err != nil {
			return err
		}
	}
	if first {
		s.cfg.Print(runningLine)
	}
	return nil
}

// fails counts a request for text, and reports whether this one fails. Every
// second request fails, the first one included. A failing request stops the
// engine behind the server.
func (s *Server) fails() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	if s.asked%2 == 1 {
		s.broken = true
		return true
	}
	return false
}

// failRequest ends a request with the error of the engine, as Basalt writes
// it. The two log lines come first, then the error. A stream takes the error
// as an event. started says that the stream is open already, so the head of
// the reply is not written again.
func (s *Server) failRequest(w http.ResponseWriter, style apiStyle, stream, started bool) {
	s.cfg.Print(faultLine)
	s.cfg.Print(endedLine)
	if !stream {
		if style == styleAnthropic {
			writeJSON(w, http.StatusInternalServerError, anthropicFault{
				Type: "error", Error: faultDetail{Type: "api_error", Message: faultText},
			})
			return
		}
		writeJSON(w, http.StatusInternalServerError, faultBody{
			Error: faultDetail{Type: "server_error", Message: faultText},
		})
		return
	}
	events := &eventStream{w: w, flush: http.NewResponseController(w)}
	if !started {
		events = startEventStream(w)
	}
	if style == styleAnthropic {
		_ = events.send("error", anthropicFault{
			Type: "error", Error: faultDetail{Type: "api_error", Message: faultText},
		})
		return
	}
	_ = events.send("", faultBody{Error: faultDetail{Type: "server_error", Message: faultText}})
	_ = events.raw("[DONE]")
}
