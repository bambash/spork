package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Catalog returns the catalog of the models that Spork knows, as the daemon
// has it now.
func (c *Client) Catalog(ctx context.Context) (apitypes.Catalog, error) {
	var out apitypes.Catalog
	if err := c.Do(ctx, http.MethodGet, "/api/v1/catalog", nil, &out); err != nil {
		return apitypes.Catalog{}, err
	}
	if out.Families == nil {
		out.Families = []apitypes.CatalogFamily{}
	}
	return out, nil
}

// CatalogFit returns one fit label for each variant of the catalog that has a
// download source and memory facts. The daemon loads nothing for it. A nil
// list in the answer is an empty list here.
func (c *Client) CatalogFit(ctx context.Context) (apitypes.FitListResponse, error) {
	var out apitypes.FitListResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/catalog/fit", nil, &out); err != nil {
		return apitypes.FitListResponse{}, err
	}
	if out.Models == nil {
		out.Models = []apitypes.FitListEntry{}
	}
	return out, nil
}

// LibraryStorage returns the space that the models of each model folder take
// on the disk, and the free space of each folder. The daemon changes nothing.
// A nil list of folders in the answer is an empty list here.
func (c *Client) LibraryStorage(ctx context.Context) (apitypes.LibraryStorage, error) {
	var out apitypes.LibraryStorage
	if err := c.Do(ctx, http.MethodGet, "/api/v1/library/storage", nil, &out); err != nil {
		return apitypes.LibraryStorage{}, err
	}
	if out.Folders == nil {
		out.Folders = []apitypes.StorageFolder{}
	}
	return out, nil
}

// HubRepo asks the daemon for one repo of the Hub at one revision: a branch,
// a tag or a commit. An empty revision means main. The daemon asks the Hub,
// which can take a while. An empty repo is an error before any request.
func (c *Client) HubRepo(ctx context.Context, repo, revision string) (apitypes.HubRepo, error) {
	if repo == "" {
		return apitypes.HubRepo{}, errors.New("read a repo of the Hub: the ID is empty")
	}
	q := url.Values{}
	q.Set(apitypes.HubRepoParameter, repo)
	if revision != "" {
		q.Set(apitypes.HubRevisionParameter, revision)
	}
	var out apitypes.HubRepo
	if err := c.Do(ctx, http.MethodGet, "/api/v1/hub/repo?"+q.Encode(), nil, &out); err != nil {
		return apitypes.HubRepo{}, err
	}
	if out.Choices == nil {
		out.Choices = []apitypes.HubChoice{}
	}
	return out, nil
}

// HubDownloads returns the downloads, in the order the daemon has them. A nil
// list in the answer is an empty list here.
func (c *Client) HubDownloads(ctx context.Context) ([]apitypes.HubDownload, error) {
	var resp apitypes.HubDownloadList
	if err := c.Do(ctx, http.MethodGet, "/api/v1/hub/downloads", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Downloads == nil {
		return []apitypes.HubDownload{}, nil
	}
	return resp.Downloads, nil
}

// AddHubDownload asks the daemon for a download of one choice of a repo. The
// answer is the new download. An empty repo is an error before any request.
func (c *Client) AddHubDownload(ctx context.Context, req apitypes.HubDownloadRequest) (apitypes.HubDownload, error) {
	if req.Repo == "" {
		return apitypes.HubDownload{}, errors.New("add a download: the repo is empty")
	}
	var job apitypes.HubDownload
	err := c.Do(ctx, http.MethodPost, "/api/v1/hub/downloads", req, &job)
	return job, err
}

// PauseHubDownload pauses a download. The ID is escaped in the path.
func (c *Client) PauseHubDownload(ctx context.Context, id string) (apitypes.HubDownload, error) {
	return c.hubAction(ctx, id, "pause")
}

// ResumeHubDownload resumes a paused download. The ID is escaped in the path.
func (c *Client) ResumeHubDownload(ctx context.Context, id string) (apitypes.HubDownload, error) {
	return c.hubAction(ctx, id, "resume")
}

// RetryHubDownload starts a failed or cancelled download again, from the files
// that arrived. The ID is escaped in the path.
func (c *Client) RetryHubDownload(ctx context.Context, id string) (apitypes.HubDownload, error) {
	return c.hubAction(ctx, id, "retry")
}

// CancelHubDownload cancels a download. Without removeFiles the files that
// arrived stay, and a retry goes on from them. With it the daemon removes the
// folder of the download too.
func (c *Client) CancelHubDownload(ctx context.Context, id string, removeFiles bool) (apitypes.HubDownload, error) {
	if id == "" {
		return apitypes.HubDownload{}, errors.New("cancel a download: the ID is empty")
	}
	var job apitypes.HubDownload
	req := apitypes.HubDownloadCancelRequest{RemoveFiles: removeFiles}
	err := c.Do(ctx, http.MethodPost, hubDownloadPath(id, "cancel"), req, &job)
	return job, err
}

// hubAction posts one action with no body to a download. The answer is the
// download as the daemon has it now.
func (c *Client) hubAction(ctx context.Context, id, action string) (apitypes.HubDownload, error) {
	if id == "" {
		return apitypes.HubDownload{}, errors.New(action + " a download: the ID is empty")
	}
	var job apitypes.HubDownload
	err := c.Do(ctx, http.MethodPost, hubDownloadPath(id, action), nil, &job)
	return job, err
}

// hubDownloadPath is the path of an action on a download, with the ID escaped.
func hubDownloadPath(id, action string) string {
	return "/api/v1/hub/downloads/" + url.PathEscape(id) + "/" + action
}
