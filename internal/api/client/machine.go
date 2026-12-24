package client

import (
	"context"
	"net/http"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Vitals returns the last sample of the vitals. The sample is nil before the
// first one.
func (c *Client) Vitals(ctx context.Context) (apitypes.VitalsResponse, error) {
	var out apitypes.VitalsResponse
	err := c.Do(ctx, http.MethodGet, "/api/v1/vitals", nil, &out)
	return out, err
}

// Machine returns the profile of this machine. The daemon can run the NVIDIA
// tool for it, so the answer can take some seconds.
func (c *Client) Machine(ctx context.Context) (apitypes.MachineProfile, error) {
	var out apitypes.MachineProfile
	err := c.Do(ctx, http.MethodGet, "/api/v1/machine", nil, &out)
	return out, err
}
