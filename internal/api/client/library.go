package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// ModelDeletePreview returns what a delete of the model removes, and the token
// that the delete needs. The daemon removes nothing for it.
func (c *Client) ModelDeletePreview(ctx context.Context, id string) (apitypes.ModelDeletePreview, error) {
	if id == "" {
		return apitypes.ModelDeletePreview{}, errors.New("preview the delete of a model: the ID is empty")
	}
	var out apitypes.ModelDeletePreview
	err := c.Do(ctx, http.MethodPost, modelDeletePath(id)+"/preview", nil, &out)
	return out, err
}

// DeleteModel deletes the files of the model for good. The request holds the
// token of the preview. The daemon tries a held file again, so the answer can
// take long: the caller sets the limit. When ctx ends first, the delete can
// still finish.
func (c *Client) DeleteModel(ctx context.Context, id string, req apitypes.ModelDeleteRequest) (apitypes.ModelDeleteResult, error) {
	if id == "" {
		return apitypes.ModelDeleteResult{}, errors.New("delete a model: the ID is empty")
	}
	var out apitypes.ModelDeleteResult
	err := c.Do(ctx, http.MethodPost, modelDeletePath(id), req, &out)
	return out, err
}

// modelDeletePath is the path of the delete of a model, with the ID escaped.
func modelDeletePath(id string) string {
	return "/api/v1/library/" + url.PathEscape(id) + "/delete"
}
