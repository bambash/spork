package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/bambash/spork/internal/api/apitypes"
)

// Models returns the models that the daemon can serve. A nil list in the
// answer is an empty list here.
func (c *Client) Models(ctx context.Context) ([]apitypes.Model, error) {
	var resp apitypes.ModelsResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/models", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Models == nil {
		return []apitypes.Model{}, nil
	}
	return resp.Models, nil
}

// Fleet returns the instances of the daemon, newest first. A nil list in the
// answer is an empty list here.
func (c *Client) Fleet(ctx context.Context) ([]apitypes.Instance, error) {
	var resp apitypes.FleetResponse
	if err := c.Do(ctx, http.MethodGet, "/api/v1/fleet", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Instances == nil {
		return []apitypes.Instance{}, nil
	}
	return resp.Instances, nil
}

// StartInstance asks the daemon to start an instance of a model. The answer
// is the instance in the state starting. A refusal is a *Error.
func (c *Client) StartInstance(ctx context.Context, req apitypes.StartInstanceRequest) (apitypes.Instance, error) {
	var inst apitypes.Instance
	err := c.Do(ctx, http.MethodPost, "/api/v1/fleet/instances", req, &inst)
	return inst, err
}

// StopInstance asks the daemon to stop an instance. The ID is escaped in the
// path. The answer is the instance as the daemon has it now.
func (c *Client) StopInstance(ctx context.Context, id string) (apitypes.Instance, error) {
	if id == "" {
		return apitypes.Instance{}, errors.New("stop an instance: the ID is empty")
	}
	var inst apitypes.Instance
	err := c.Do(ctx, http.MethodDelete, "/api/v1/fleet/instances/"+url.PathEscape(id), nil, &inst)
	return inst, err
}

// CancelLoad asks the daemon to stop an instance only while it is still
// queued and before its unload has started. The answer is the instance as the
// daemon has it now: stopping when the cancel took effect, or the instance in
// its own state when it did not. A queued load past its unload answers queued.
func (c *Client) CancelLoad(ctx context.Context, id string) (apitypes.Instance, error) {
	if id == "" {
		return apitypes.Instance{}, errors.New("cancel a load: the ID is empty")
	}
	var inst apitypes.Instance
	path := "/api/v1/fleet/instances/" + url.PathEscape(id) +
		"?" + apitypes.InstanceStopWhileParameter + "=" + string(apitypes.InstanceQueued)
	err := c.Do(ctx, http.MethodDelete, path, nil, &inst)
	return inst, err
}

// FleetPolicy returns the policy of the fleet: the idle time and the pinned
// models.
func (c *Client) FleetPolicy(ctx context.Context) (apitypes.FleetPolicy, error) {
	var p apitypes.FleetPolicy
	err := c.Do(ctx, http.MethodGet, "/api/v1/fleet/policy", nil, &p)
	return p, err
}

// SetFleetPolicy replaces the whole policy of the fleet with p. Send the
// values that stay, too.
func (c *Client) SetFleetPolicy(ctx context.Context, p apitypes.FleetPolicy) (apitypes.FleetPolicy, error) {
	var out apitypes.FleetPolicy
	err := c.Do(ctx, http.MethodPut, "/api/v1/fleet/policy", p, &out)
	return out, err
}

// InstanceLog returns the last lines of the engine log of an instance, oldest
// first. The daemon masks the engine key in them. A count of 0 sends no
// parameter, so the daemon sends its default. A nil list in the answer is an
// empty list here.
func (c *Client) InstanceLog(ctx context.Context, id string, lines int) ([]string, error) {
	if id == "" {
		return nil, errors.New("read the log of an instance: the ID is empty")
	}
	path := "/api/v1/fleet/instances/" + url.PathEscape(id) + "/log"
	if lines > 0 {
		path += "?" + apitypes.InstanceLogLinesParameter + "=" + strconv.Itoa(lines)
	}
	var resp apitypes.InstanceLogResponse
	if err := c.Do(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Lines == nil {
		return []string{}, nil
	}
	return resp.Lines, nil
}
