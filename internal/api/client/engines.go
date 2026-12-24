package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/bambash/spork/internal/api/apitypes"
)

// engineRoute returns the path of an engine, with its ID escaped. what names
// the call in the error of an empty ID, and no request is sent for it.
func engineRoute(what, engine string) (string, error) {
	if engine == "" {
		return "", fmt.Errorf("%s: the engine ID is empty", what)
	}
	return "/api/v1/engines/" + url.PathEscape(engine), nil
}

// Engines returns the engines that the daemon knows, with their copies. A nil
// list in the answer is an empty list here.
func (c *Client) Engines(ctx context.Context) ([]apitypes.Engine, error) {
	var resp apitypes.EnginesResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/engines", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Engines == nil {
		return []apitypes.Engine{}, nil
	}
	return resp.Engines, nil
}

// EngineReleases returns the releases of an engine that the daemon can
// install. Without refresh the daemon answers from its cache and sends no
// request to the publisher. With refresh it asks the publisher. A nil list of
// releases in the answer is an empty list here.
func (c *Client) EngineReleases(ctx context.Context, engine string, refresh bool) (apitypes.EngineReleases, error) {
	route, err := engineRoute("read the releases of an engine", engine)
	if err != nil {
		return apitypes.EngineReleases{}, err
	}
	path := route + "/releases"
	if refresh {
		path += "?refresh=true"
	}
	var out apitypes.EngineReleases
	if err := c.Do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return apitypes.EngineReleases{}, err
	}
	if out.Releases == nil {
		out.Releases = []apitypes.EngineRelease{}
	}
	return out, nil
}

// EngineInstalls returns the install jobs of an engine that the daemon still
// lists, the newest first. A nil list in the answer is an empty list here.
func (c *Client) EngineInstalls(ctx context.Context, engine string) ([]apitypes.EngineInstall, error) {
	route, err := engineRoute("read the installs of an engine", engine)
	if err != nil {
		return nil, err
	}
	var resp apitypes.EngineInstallList
	if err := c.Do(ctx, http.MethodGet, route+"/installs", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Installs == nil {
		return []apitypes.EngineInstall{}, nil
	}
	return resp.Installs, nil
}

// InstallEngine asks the daemon to start an install of a release of an engine.
// The answer is the job as the daemon started it. A refusal is a *Error.
func (c *Client) InstallEngine(ctx context.Context, engine string, req apitypes.EngineInstallRequest) (apitypes.EngineInstall, error) {
	route, err := engineRoute("start an install", engine)
	if err != nil {
		return apitypes.EngineInstall{}, err
	}
	var job apitypes.EngineInstall
	err = c.Do(ctx, http.MethodPost, route+"/installs", req, &job)
	return job, err
}

// CancelEngineInstall asks the daemon to cancel a running install job of an
// engine. The answer is the job as the daemon has it now.
func (c *Client) CancelEngineInstall(ctx context.Context, engine, job string) (apitypes.EngineInstall, error) {
	route, err := engineRoute("cancel an install", engine)
	if err != nil {
		return apitypes.EngineInstall{}, err
	}
	if job == "" {
		return apitypes.EngineInstall{}, errors.New("cancel an install of an engine: the job ID is empty")
	}
	var out apitypes.EngineInstall
	err = c.Do(ctx, http.MethodDelete, route+"/installs/"+url.PathEscape(job), nil, &out)
	return out, err
}

// SetDefaultEngineCopy makes a copy the default copy of an engine. A copy that
// cannot run is refused.
func (c *Client) SetDefaultEngineCopy(ctx context.Context, engine, copyID string) error {
	route, err := engineRoute("set the default copy of an engine", engine)
	if err != nil {
		return err
	}
	if copyID == "" {
		return errors.New("set the default copy of an engine: the copy ID is empty")
	}
	return c.Do(ctx, http.MethodPost, route+"/default", apitypes.EngineDefaultRequest{ID: copyID}, nil)
}

// CheckEngineCopy probes a copy of an engine again and returns the result. The
// probe can take up to 30 seconds.
func (c *Client) CheckEngineCopy(ctx context.Context, engine, copyID string) (apitypes.EngineInstallation, error) {
	route, err := engineRoute("check a copy of an engine", engine)
	if err != nil {
		return apitypes.EngineInstallation{}, err
	}
	if copyID == "" {
		return apitypes.EngineInstallation{}, errors.New("check a copy of an engine: the copy ID is empty")
	}
	var out apitypes.EngineInstallation
	err = c.Do(ctx, http.MethodPost, route+"/installations/"+url.PathEscape(copyID)+"/check", nil, &out)
	return out, err
}

// RemoveEngineCopy takes a copy of an engine out of Spork. The daemon deletes
// the folder only of a copy that Spork installed.
func (c *Client) RemoveEngineCopy(ctx context.Context, engine, copyID string) error {
	route, err := engineRoute("remove a copy of an engine", engine)
	if err != nil {
		return err
	}
	if copyID == "" {
		return errors.New("remove a copy of an engine: the copy ID is empty")
	}
	return c.Do(ctx, http.MethodDelete, route+"/installations/"+url.PathEscape(copyID), nil, nil)
}
