package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// GatewaySettings returns the settings of the gateway and the addresses that it
// listens on now.
func (c *Client) GatewaySettings(ctx context.Context) (apitypes.GatewaySettings, error) {
	var out apitypes.GatewaySettings
	err := c.Do(ctx, http.MethodGet, "/api/v1/settings/gateway", nil, &out)
	return out, err
}

// CreateGatewayKey makes an API key of the gateway. The answer is the only one
// that holds the value of the key: never print or log it.
func (c *Client) CreateGatewayKey(ctx context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error) {
	var out apitypes.GatewayKeyCreated
	err := c.Do(ctx, http.MethodPost, "/api/v1/gateway/keys", req, &out)
	return out, err
}

// RevokeGatewayKey revokes the API key with the ID. It does not read the entry
// in the answer, so an answer that cannot be read is not a failed revoke.
func (c *Client) RevokeGatewayKey(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("revoke an API key: the ID is empty")
	}
	return c.Do(ctx, http.MethodDelete, "/api/v1/gateway/keys/"+url.PathEscape(id), nil, nil)
}
