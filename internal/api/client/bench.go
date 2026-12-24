package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// BenchList returns the benchmark that the daemon holds, if any, and the saved
// ones, newest first. A nil list in the answer is an empty list here.
func (c *Client) BenchList(ctx context.Context) (apitypes.BenchListResponse, error) {
	var out apitypes.BenchListResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/bench", nil, &out); err != nil {
		return apitypes.BenchListResponse{}, err
	}
	if out.Results == nil {
		out.Results = []apitypes.BenchSummary{}
	}
	return out, nil
}

// StartBench starts a benchmark of the loaded model. The answer is the run in
// the state running. The daemon loads no model for it.
func (c *Client) StartBench(ctx context.Context) (apitypes.BenchRun, error) {
	var out apitypes.BenchRun
	err := c.Do(ctx, http.MethodPost, "/api/v1/bench", nil, &out)
	return out, err
}

// BenchByID returns the benchmark with the ID.
func (c *Client) BenchByID(ctx context.Context, id string) (apitypes.BenchRun, error) {
	if id == "" {
		return apitypes.BenchRun{}, errors.New("read a benchmark: the ID is empty")
	}
	var out apitypes.BenchRun
	err := c.Do(ctx, http.MethodGet, "/api/v1/bench/"+url.PathEscape(id), nil, &out)
	return out, err
}

// CancelBench cancels the benchmark with the ID. The answer comes once the run
// has ended, with the state that it ended in.
func (c *Client) CancelBench(ctx context.Context, id string) (apitypes.BenchRun, error) {
	if id == "" {
		return apitypes.BenchRun{}, errors.New("cancel a benchmark: the ID is empty")
	}
	var out apitypes.BenchRun
	err := c.Do(ctx, http.MethodPost, "/api/v1/bench/"+url.PathEscape(id)+"/cancel", nil, &out)
	return out, err
}

// BenchReport returns a device report of the saved runs that the request
// names. An empty list of runs gives a report of the machine alone. The daemon
// can probe an engine folder and run Doctor for it, so the answer can take some
// seconds.
func (c *Client) BenchReport(ctx context.Context, req apitypes.BenchReportRequest) (apitypes.BenchReport, error) {
	var out apitypes.BenchReport
	err := c.Do(ctx, http.MethodPost, "/api/v1/bench/report", req, &out)
	return out, err
}
