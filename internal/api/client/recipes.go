package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/modelname"
)

// SaveRecipe saves the launch settings as the recipe of the model with the
// name. A recipe with that name is replaced. The answer is the settings of the
// model after the save.
func (c *Client) SaveRecipe(ctx context.Context, model, name string, options map[string]any) (apitypes.ModelSettingsResponse, error) {
	if model == "" {
		return apitypes.ModelSettingsResponse{}, errors.New("save a recipe: the model ID is empty")
	}
	if err := modelname.CheckRecipe(name); err != nil {
		return apitypes.ModelSettingsResponse{}, fmt.Errorf("save a recipe: %w", err)
	}
	var out apitypes.ModelSettingsResponse
	err := c.Do(ctx, http.MethodPut, recipePath(model, name), apitypes.RecipeRequest{Options: options}, &out)
	return out, err
}

// DeleteRecipe deletes the recipe of the model with the name. The answer is
// the settings of the model after the delete.
func (c *Client) DeleteRecipe(ctx context.Context, model, name string) (apitypes.ModelSettingsResponse, error) {
	if model == "" {
		return apitypes.ModelSettingsResponse{}, errors.New("delete a recipe: the model ID is empty")
	}
	if err := modelname.CheckRecipe(name); err != nil {
		return apitypes.ModelSettingsResponse{}, fmt.Errorf("delete a recipe: %w", err)
	}
	var out apitypes.ModelSettingsResponse
	err := c.Do(ctx, http.MethodDelete, recipePath(model, name), nil, &out)
	return out, err
}

// recipePath is the path of one recipe of a model. The model ID and the name
// are escaped, so that a slash in either one stays in its segment.
func recipePath(model, name string) string {
	return "/api/v1/models/" + url.PathEscape(model) + "/recipes/" + url.PathEscape(name)
}
