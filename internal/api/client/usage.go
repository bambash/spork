package client

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// UsageHistory returns the totals of each model in each hour from the hour of
// from up to to, and the totals of each key over that span. A nil list in the
// answer is an empty list here.
func (c *Client) UsageHistory(ctx context.Context, from, to time.Time) (apitypes.UsageHistoryResponse, error) {
	query := url.Values{}
	query.Set(apitypes.UsageFromParameter, from.UTC().Format(time.RFC3339Nano))
	query.Set(apitypes.UsageToParameter, to.UTC().Format(time.RFC3339Nano))
	var out apitypes.UsageHistoryResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/usage/history?"+query.Encode(), nil, &out); err != nil {
		return apitypes.UsageHistoryResponse{}, err
	}
	if out.Hours == nil {
		out.Hours = []apitypes.UsageHour{}
	}
	if out.Keys == nil {
		out.Keys = []apitypes.UsageKeyTotals{}
	}
	return out, nil
}

// UsageRequests returns the request log, newest first. A nil list in the
// answer is an empty list here.
func (c *Client) UsageRequests(ctx context.Context) (apitypes.UsageRequestsResponse, error) {
	var out apitypes.UsageRequestsResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/usage/requests", nil, &out); err != nil {
		return apitypes.UsageRequestsResponse{}, err
	}
	if out.Requests == nil {
		out.Requests = []apitypes.UsageRequest{}
	}
	return out, nil
}

// GatewayKeys returns the API keys of the gateway, oldest first. No entry
// holds the value of a key.
func (c *Client) GatewayKeys(ctx context.Context) ([]apitypes.GatewayKey, error) {
	var out apitypes.GatewayKeyList
	if err := c.Do(ctx, http.MethodGet, "/api/v1/gateway/keys", nil, &out); err != nil {
		return nil, err
	}
	if out.Keys == nil {
		out.Keys = []apitypes.GatewayKey{}
	}
	return out.Keys, nil
}
