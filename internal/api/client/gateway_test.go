package client_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// TestGatewaySettings checks the path, the empty body and the answer.
func TestGatewaySettings(t *testing.T) {
	var got apitypes.GatewaySettings
	sent, err := sentBy(t, http.StatusOK,
		`{"host":"127.0.0.1","port":7775,"lan":true,"client_urls":["http://127.0.0.1:7775/v1"]}`,
		func(ctx context.Context, c *client.Client) error {
			var err error
			got, err = c.GatewaySettings(ctx)
			return err
		})
	if err != nil {
		t.Fatalf("GatewaySettings: %v", err)
	}
	wantOneRequest(t, sent, http.MethodGet, "/api/v1/settings/gateway", "")
	if !got.LAN || len(got.ClientURLs) != 1 {
		t.Errorf("settings = %+v", got)
	}
}

// TestCreateGatewayKey checks the path, the body and the answer that holds the
// value of the key.
func TestCreateGatewayKey(t *testing.T) {
	var got apitypes.GatewayKeyCreated
	sent, err := sentBy(t, http.StatusCreated,
		`{"key":{"id":"k-1","name":"Example launch"},"value":"example-value"}`,
		func(ctx context.Context, c *client.Client) error {
			var err error
			got, err = c.CreateGatewayKey(ctx, apitypes.GatewayKeyCreateRequest{
				Name:  "Example launch",
				Scope: apitypes.GatewayScopeInferenceModels,
			})
			return err
		})
	if err != nil {
		t.Fatalf("CreateGatewayKey: %v", err)
	}
	wantOneRequest(t, sent, http.MethodPost, "/api/v1/gateway/keys",
		`{"name":"Example launch","scope":"inference+models"}`)
	if got.Key.ID != "k-1" || got.Value != "example-value" {
		t.Errorf("created = %+v", got)
	}
}

// TestRevokeGatewayKey uses an answer that is not JSON. The revoke must not
// read the answer, so it gives no error.
func TestRevokeGatewayKey(t *testing.T) {
	sent, err := sentBy(t, http.StatusOK, `not JSON`,
		func(ctx context.Context, c *client.Client) error {
			return c.RevokeGatewayKey(ctx, "k/1")
		})
	if err != nil {
		t.Fatalf("RevokeGatewayKey: %v", err)
	}
	wantOneRequest(t, sent, http.MethodDelete, "/api/v1/gateway/keys/k%2F1", "")
}

// TestRevokeGatewayKeyKeepsTheRefusal checks that a refusal keeps its status
// and its code.
func TestRevokeGatewayKeyKeepsTheRefusal(t *testing.T) {
	_, err := sentBy(t, http.StatusConflict,
		`{"error":{"code":"key_last_on_lan","message":"Example message."}}`,
		func(ctx context.Context, c *client.Client) error {
			return c.RevokeGatewayKey(ctx, "k-1")
		})
	var ce *client.Error
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a *client.Error", err)
	}
	if ce.Status != http.StatusConflict || ce.Code != "key_last_on_lan" {
		t.Errorf("error = %d %s, want 409 key_last_on_lan", ce.Status, ce.Code)
	}
}

// TestRevokeGatewayKeyRefusesAnEmptyID: an empty ID sends no request.
func TestRevokeGatewayKeyRefusesAnEmptyID(t *testing.T) {
	sent, err := sentBy(t, http.StatusOK, `{}`,
		func(ctx context.Context, c *client.Client) error {
			return c.RevokeGatewayKey(ctx, "")
		})
	if err == nil {
		t.Error("RevokeGatewayKey with an empty ID gave no error")
	}
	if len(sent) != 0 {
		t.Errorf("requests = %d, want none", len(sent))
	}
}
