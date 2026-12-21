package notify

import (
	"context"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/fetch"
	"github.com/bambash/spork/internal/version"
)

// sporkUpdatePrefix is the start of the key of every notice of a newer
// release of Spork. The rest of the key is the tag of the release.
const sporkUpdatePrefix = apitypes.NotifyKindSporkUpdate + "|"

// SporkSource reads the release list of Spork. It is the one call of the
// Spork check that can send a request.
type SporkSource interface {
	// SporkReleases returns the releases of Spork from the release feed. A
	// failed read is an error, and the checker raises nothing.
	SporkReleases(ctx context.Context) ([]fetch.Release, error)
}

// IsReleaseVersion reports whether v is the version of a release: one to four
// numbers that dots separate, with an optional leading "v", and nothing else.
// A build from source ("0.0.0-dev"), a prerelease and a build suffix are not
// release versions.
func IsReleaseVersion(v string) bool {
	v = strings.TrimPrefix(v, "v")
	if v == "" || len(v) > 64 {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}

// NewestSporkRelease returns the tag of the newest release that is not marked
// as a prerelease and whose tag is a release version, by version order. ok is
// false when there is none.
func NewestSporkRelease(releases []fetch.Release) (tag string, ok bool) {
	var kept []fetch.Release
	for _, r := range releases {
		if !r.Prerelease && IsReleaseVersion(r.Tag) {
			kept = append(kept, r)
		}
	}
	newest, ok := fetch.Newest(kept, fetch.VersionTags, false)
	return newest.Tag, ok
}

// newerThan reports whether tag is a release version that is newer than
// running.
func newerThan(tag, running string) bool {
	return IsReleaseVersion(tag) && fetch.CompareTags(fetch.VersionTags, tag, running) > 0
}

// NoteSporkReleases raises the notice of the newest release when it is newer
// than running, and resolves the notices of every other release. With no
// newer release it resolves the notices that are no longer true, and keeps
// the dismissals of the newer ones. A running version that is not a release
// version raises nothing.
func (c *Center) NoteSporkReleases(ctx context.Context, running string, releases []fetch.Release) {
	newest, ok := NewestSporkRelease(releases)
	if !ok || !IsReleaseVersion(running) || !newerThan(newest, running) {
		c.ResolveSporkUpdates(ctx, running)
		return
	}
	key := sporkUpdatePrefix + newest
	// A notice of an older release is no longer the update to make.
	c.resolve(ctx, func(other string) bool { return strings.HasPrefix(other, sporkUpdatePrefix) && other != key })
	c.raiseLogged(ctx, Notice{
		Kind: apitypes.NotifyKindSporkUpdate,
		Key:  key,
		Params: map[string]string{
			apitypes.NotifyParamVersion:        Clip(strings.TrimPrefix(newest, "v")),
			apitypes.NotifyParamCurrentVersion: Clip(running),
			apitypes.NotifyParamURL:            Clip(version.ReleasePageURL(newest)),
		},
	})
}

// ResolveSporkUpdates removes the notices of releases of Spork that are not
// newer than running, and forgets their dismissals. With a running version
// that is not a release version, it removes every such notice. It sends no
// request. The daemon calls it at its start.
func (c *Center) ResolveSporkUpdates(ctx context.Context, running string) {
	release := IsReleaseVersion(running)
	c.resolve(ctx, func(key string) bool {
		tag, ok := strings.CutPrefix(key, sporkUpdatePrefix)
		return ok && (!release || !newerThan(tag, running))
	})
}

// SporkUpdate returns the newest release of Spork that is newer than running
// and that the notices know of: from a notice in the list, or from a notice
// that the owner dismissed in the last DismissedFor. It sends no request. ok
// is false when there is none, or when running is not a release version.
func (c *Center) SporkUpdate(_ context.Context, running string) (apitypes.SporkUpdate, bool) {
	if !IsReleaseVersion(running) {
		return apitypes.SporkUpdate{}, false
	}
	c.mu.Lock()
	var tags []string
	for _, r := range c.items {
		if tag, ok := strings.CutPrefix(r.Key, sporkUpdatePrefix); ok {
			tags = append(tags, tag)
		}
	}
	now := c.now()
	for key, at := range c.dismissed {
		if tag, ok := strings.CutPrefix(key, sporkUpdatePrefix); ok && now.Sub(at) < DismissedFor {
			tags = append(tags, tag)
		}
	}
	c.mu.Unlock()
	best := ""
	for _, tag := range tags {
		if newerThan(tag, running) && (best == "" || fetch.CompareTags(fetch.VersionTags, tag, best) > 0) {
			best = tag
		}
	}
	if best == "" {
		return apitypes.SporkUpdate{}, false
	}
	return apitypes.SporkUpdate{Version: strings.TrimPrefix(best, "v"), URL: version.ReleasePageURL(best)}, true
}
