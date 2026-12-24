package apitypes

import "time"

// The scopes of an API key of the gateway.
const (
	// GatewayScopeInference reaches the routes that send a request to a
	// loaded model.
	GatewayScopeInference = "inference"
	// GatewayScopeInferenceModels also reaches the model list and the load
	// of a model on demand.
	GatewayScopeInferenceModels = "inference+models"
)

// GatewayKey is one API key of the gateway. It never holds the value of
// the key.
type GatewayKey struct {
	// ID names the key in the routes and in the log.
	ID string `json:"id"`
	// Name says where the key is used. The user chooses it.
	Name string `json:"name"`
	// Scope is GatewayScopeInference or GatewayScopeInferenceModels.
	Scope string `json:"scope"`
	// CreatedAt is when the key was created.
	CreatedAt time.Time `json:"created_at"`
	// LastUsedAt is the last request with the key, to the minute, or null
	// for a key that no request has used.
	LastUsedAt *time.Time `json:"last_used_at" tstype:"string /* RFC 3339 */ | null,required"`
}

// GatewayKeyList is the answer of GET /api/v1/gateway/keys, oldest first.
type GatewayKeyList struct {
	Keys []GatewayKey `json:"keys"`
}

// GatewayKeyCreateRequest is the body of POST /api/v1/gateway/keys.
type GatewayKeyCreateRequest struct {
	// Name has 1 to 64 characters and no control character.
	Name string `json:"name"`
	// Scope is GatewayScopeInference or GatewayScopeInferenceModels. Empty
	// means GatewayScopeInference.
	Scope string `json:"scope" openapi:"optional"`
}

// GatewayKeyCreated is the answer of POST /api/v1/gateway/keys. It is the
// only answer that holds the value of a key: Spork keeps a hash.
type GatewayKeyCreated struct {
	Key GatewayKey `json:"key"`
	// Value is the key, for the Authorization or the x-api-key header.
	Value string `json:"value"`
}

// The values of the detail "field" of an error of POST
// /api/v1/gateway/keys.
const (
	GatewayKeyFieldName  = "name"
	GatewayKeyFieldScope = "scope"
)
