package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// FitList returns one fit label for each model of the library. The daemon
// loads nothing for it. A nil list in the answer is an empty list here.
func (c *Client) FitList(ctx context.Context) (apitypes.FitListResponse, error) {
	var out apitypes.FitListResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/models/fit", nil, &out); err != nil {
		return apitypes.FitListResponse{}, err
	}
	if out.Models == nil {
		out.Models = []apitypes.FitListEntry{}
	}
	return out, nil
}

// Fit returns the verdict of one load of a model with the launch settings.
// No options mean the settings of a start with no settings. The request
// changes nothing on the daemon.
func (c *Client) Fit(ctx context.Context, model string, options map[string]any) (apitypes.FitAnswer, error) {
	if model == "" {
		return apitypes.FitAnswer{}, errors.New("check the fit of a model: the ID is empty")
	}
	var out apitypes.FitAnswer
	err := c.Do(ctx, http.MethodPost, "/api/v1/models/"+url.PathEscape(model)+"/fit", apitypes.FitRequest{Options: options}, &out)
	return out, err
}

// ModelSettings returns the launch settings of a model: the saved ones, what
// a start with no settings sends, and the recipes.
func (c *Client) ModelSettings(ctx context.Context, model string) (apitypes.ModelSettingsResponse, error) {
	if model == "" {
		return apitypes.ModelSettingsResponse{}, errors.New("read the settings of a model: the ID is empty")
	}
	var out apitypes.ModelSettingsResponse
	err := c.Do(ctx, http.MethodGet, "/api/v1/models/"+url.PathEscape(model)+"/settings", nil, &out)
	return out, err
}
