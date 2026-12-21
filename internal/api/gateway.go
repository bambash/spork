package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/gateway"
)

// gatewayKeysFeature is the name of the API keys in Meta.Features.
const gatewayKeysFeature = "gateway_keys"

// GatewayKeys is what the API asks of the API keys of the gateway. The
// daemon implements it.
type GatewayKeys interface {
	// ListKeys returns the keys, oldest first. It never returns a value.
	ListKeys(ctx context.Context) ([]apitypes.GatewayKey, error)
	// CreateKey makes a key and returns it with its value, which no other
	// answer holds. A bad name or scope is a *gateway.Error with the code
	// key_name_invalid or key_scope_invalid.
	CreateKey(ctx context.Context, req apitypes.GatewayKeyCreateRequest) (apitypes.GatewayKeyCreated, error)
	// RevokeKey removes a key and returns it. An unknown ID is a
	// *gateway.Error with the code key_not_found. The last key while the
	// gateway host is one that other machines reach is one with the code
	// key_last_on_lan.
	RevokeKey(ctx context.Context, id string) (apitypes.GatewayKey, error)
}

func (s *Server) handleGatewayKeys(w http.ResponseWriter, r *http.Request) {
	service := s.services.GatewayKeys
	if service == nil {
		writeNotAvailable(w, gatewayKeysFeature)
		return
	}
	keys, err := service.ListKeys(r.Context())
	if err != nil {
		writeKeysError(w, err, "Spork could not read the API keys.")
		return
	}
	if keys == nil {
		keys = []apitypes.GatewayKey{}
	}
	WriteJSON(w, http.StatusOK, apitypes.GatewayKeyList{Keys: keys})
}

// handleGatewayKeyCreate makes a key. Its answer is the one place where the
// value of the key appears.
func (s *Server) handleGatewayKeyCreate(w http.ResponseWriter, r *http.Request) {
	// A key of the gateway lets a program connect, so only this machine makes one.
	if !requireLocal(w, r, "create an API key of the gateway") {
		return
	}
	service := s.services.GatewayKeys
	if service == nil {
		writeNotAvailable(w, gatewayKeysFeature)
		return
	}
	var in apitypes.GatewayKeyCreateRequest
	if !DecodeJSON(w, r, &in) {
		return
	}
	out, err := service.CreateKey(r.Context(), in)
	if err != nil {
		writeKeysError(w, err, "Spork could not create the API key.")
		return
	}
	WriteJSON(w, http.StatusCreated, out)
}

func (s *Server) handleGatewayKeyRevoke(w http.ResponseWriter, r *http.Request) {
	id, ok := PathValue(w, r, "id")
	if !ok {
		return
	}
	// A key of the gateway lets a program connect, so only this machine revokes one.
	if !requireLocal(w, r, "revoke an API key of the gateway") {
		return
	}
	service := s.services.GatewayKeys
	if service == nil {
		writeNotAvailable(w, gatewayKeysFeature)
		return
	}
	out, err := service.RevokeKey(r.Context(), id)
	if err != nil {
		writeKeysError(w, err, "Spork could not revoke the API key.")
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// writeKeysError answers for an error of the API keys. A value that the
// caller can correct names its field in the detail.
func writeKeysError(w http.ResponseWriter, err error, failure string) {
	var ge *gateway.Error
	if errors.As(err, &ge) {
		switch ge.Code {
		case gateway.CodeKeyNameInvalid:
			WriteErrorDetail(w, http.StatusBadRequest, string(ge.Code), ge.Message, map[string]any{"field": apitypes.GatewayKeyFieldName})
			return
		case gateway.CodeKeyScopeInvalid:
			WriteErrorDetail(w, http.StatusBadRequest, string(ge.Code), ge.Message, map[string]any{"field": apitypes.GatewayKeyFieldScope})
			return
		case gateway.CodeKeyNotFound:
			WriteError(w, http.StatusNotFound, string(ge.Code), ge.Message)
			return
		case gateway.CodeKeyLastOnLAN:
			WriteError(w, http.StatusConflict, string(ge.Code), ge.Message)
			return
		}
	}
	writeFailure(w, err, failure)
}
