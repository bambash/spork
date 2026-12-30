package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// usageFeature is the name of the usage recorder in Meta.Features.
const usageFeature = "usage"

// defaultUsageSpan is the span of the history route when the query names
// no start: the last 30 days.
const defaultUsageSpan = 30 * 24 * time.Hour

// Usage is what the API asks of the usage recorder. *usage.Recorder has
// these methods.
type Usage interface {
	// Requests returns the request log, newest first.
	Requests() apitypes.UsageRequestsResponse
	// History returns the totals of each model in each hour from from up to
	// to, and the totals of each key over that span.
	History(from, to time.Time) (apitypes.UsageHistoryResponse, error)
	// Clear removes the request log and the usage history.
	Clear() error
}

// handleUsageRequests answers with the request log.
func (s *Server) handleUsageRequests(w http.ResponseWriter, r *http.Request) {
	service := s.services.Usage
	if service == nil {
		writeNotAvailable(w, usageFeature)
		return
	}
	WriteJSON(w, http.StatusOK, service.Requests())
}

// handleUsageHistory answers with the hourly totals of a span. The query
// parameters from and to are times in RFC 3339. Without to the span ends
// now, and without from it starts 30 days before its end.
func (s *Server) handleUsageHistory(w http.ResponseWriter, r *http.Request) {
	service := s.services.Usage
	if service == nil {
		writeNotAvailable(w, usageFeature)
		return
	}
	to, ok := timeParameter(w, r, apitypes.UsageToParameter, s.now())
	if !ok {
		return
	}
	from, ok := timeParameter(w, r, apitypes.UsageFromParameter, to.Add(-defaultUsageSpan))
	if !ok {
		return
	}
	if !from.Before(to) {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The parameter \"from\" must be a time before \"to\".",
			map[string]any{"parameter": apitypes.UsageFromParameter})
		return
	}
	history, err := service.History(from, to)
	if err != nil {
		writeFailure(w, err, "Spork could not read the usage history.")
		return
	}
	WriteJSON(w, http.StatusOK, history)
}

// handleUsageClear removes the request log and the usage history.
func (s *Server) handleUsageClear(w http.ResponseWriter, r *http.Request) {
	service := s.services.Usage
	if service == nil {
		writeNotAvailable(w, usageFeature)
		return
	}
	if err := service.Clear(); err != nil {
		var kept interface {
			error
			KeptFiles() []string
		}
		if errors.As(err, &kept) {
			noteError(w, err)
			files := kept.KeptFiles()
			WriteErrorDetail(w, http.StatusServiceUnavailable, apitypes.CodeUsageNotCleared,
				notClearedMessage(files), map[string]any{"files": files})
			return
		}
		writeFailure(w, err, "Spork could not clear the usage history.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// notClearedMessage is the message of a clear that left files of the usage
// history. It names the first file, and the number of files when there are
// more than one. With no file, the folder of the history could not be listed:
// the message says that the request log is empty and that every day stays.
func notClearedMessage(files []string) string {
	if len(files) == 0 {
		return "Spork emptied the request log. It could not read the folder of the usage history in its home folder," +
			" so it deleted no day of the history." +
			" Another program may hold the folder, or your account may not have the right to read it." +
			" Close that program, or check the access rights, and clear the usage again."
	}
	const start = "Spork emptied the request log and deleted each day of the usage history that it could."
	if len(files) == 1 {
		return start + " It could not delete the file " + files[0] + " in its home folder." +
			" Another program may hold the file, or your account may not have the right to delete it." +
			" Close that program, or check the access rights, and clear the usage again."
	}
	return fmt.Sprintf("%s It could not delete %d files in its home folder, such as %s.", start, len(files), files[0]) +
		" Another program may hold the files, or your account may not have the right to delete them." +
		" Close that program, or check the access rights, and clear the usage again."
}

// timeParameter reads a query parameter that holds a time in RFC 3339. It
// returns def when the parameter is left out. It answers 400 and returns
// false when the value is not such a time.
func timeParameter(w http.ResponseWriter, r *http.Request, name string, def time.Time) (time.Time, bool) {
	value := r.URL.Query().Get(name)
	if value == "" {
		return def, true
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The parameter \""+name+"\" takes a time in RFC 3339, such as 2031-03-04T05:00:00Z.",
			map[string]any{"parameter": name})
		return time.Time{}, false
	}
	return parsed, true
}
