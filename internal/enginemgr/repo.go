package enginemgr

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/config"
	"github.com/bambash/spork/internal/engine"
	"github.com/bambash/spork/internal/engine/basalt"
	"github.com/bambash/spork/internal/fetch"
)

// Repo is the repository that an engine follows at the time of a call.
type Repo struct {
	// Name is the repository in its canonical form: owner/name on GitHub, or
	// https://host/owner/name.
	Name string
	// Default is true when Name is the default repository of the engine.
	Default bool
	// Accepted is true when the owner accepted installs that Spork cannot
	// verify from Name.
	Accepted bool
	// Feed is the release feed of Name.
	Feed fetch.Feed
	// DownloadBase is the address under which a release keeps its files:
	// <base>/<tag>/<file>.
	DownloadBase string
}

// DefaultRepo returns the repository that an engine follows when its setting
// is empty, and false for an engine that has no repository setting.
func DefaultRepo(id engine.ID) (string, bool) {
	switch id {
	case engine.Basalt:
		return basalt.ReleaseOwner + "/" + basalt.ReleaseRepo, true
	case engine.LlamaCpp:
		return "ggml-org/llama.cpp", true
	case engine.VLLM:
		return "devjeonghwan/vllm-for-rtx-spark", true
	}
	return "", false
}

// ResolveRepo returns the repository that the setting set names for the engine,
// or its default repository when set.Repo is empty. Accepted holds only when
// set.Accepted names the same repository. A setting that Spork cannot follow is
// the refusal engine_repo_invalid; an engine without a repository setting is
// engine_channel_not_found.
func ResolveRepo(id engine.ID, set config.EngineRepo) (Repo, error) {
	def, ok := DefaultRepo(id)
	if !ok {
		return Repo{}, &Error{Code: apitypes.CodeEngineChannelNotFound, Message: fmt.Sprintf("Spork follows no repository for the engine %s.", id)}
	}
	d, err := config.ParseRepository(def)
	if err != nil {
		return Repo{}, fmt.Errorf("read the default repository of %s: %w", id, err)
	}
	r := d
	if strings.TrimSpace(set.Repo) != "" {
		r, err = config.ParseRepository(set.Repo)
		if err != nil {
			return Repo{}, &Error{Code: apitypes.CodeEngineRepoInvalid, Message: fmt.Sprintf(
				"The config file names a repository for %s that Spork cannot follow. %v Correct engines.repos.%s.repo on the Engines tab of the Models page or in the config file.", id, err, id)}
		}
	}
	accepted := false
	if strings.TrimSpace(set.Accepted) != "" {
		if a, err := config.ParseRepository(set.Accepted); err == nil && a.Same(r) {
			accepted = true
		}
	}
	return Repo{
		Name: r.String(), Default: r.Same(d), Accepted: accepted,
		Feed:         fetch.Feed{BaseURL: r.APIBase(), Owner: r.Owner, Repo: r.Name},
		DownloadBase: r.DownloadBase(),
	}, nil
}

// repoOf reads the config file and returns the repository that the engine
// follows now. It reads the file at each call, so a change takes effect without
// a restart.
func (in *Installer) repoOf(id engine.ID) (Repo, error) {
	cfg, err := config.Load(in.layout.ConfigFile())
	if err != nil {
		return Repo{}, fmt.Errorf("read the repository of %s from the config file: %w", id, err)
	}
	set, _ := cfg.Engines.Repos.Of(string(id))
	return ResolveRepo(id, set)
}

// trustOf returns the trust state of the repository that an install of ch
// would take. Only the default repository of a channel with a pinned key is
// verified.
func trustOf(ch Channel, repo Repo) string {
	switch {
	case ch != nil && repo.Default && len(ch.SignatureAssets(repo)) > 0:
		return apitypes.EngineRepoVerified
	case repo.Accepted:
		return apitypes.EngineRepoAccepted
	}
	return apitypes.EngineRepoNotAccepted
}

// sourceNaming returns the ID of the source of ch that names repo. The ID is the
// fixed value of the channel. An engine with one source gives "", as does a
// repository that matches no source: a repository that the owner typed is never
// echoed as an ID.
func sourceNaming(ch Channel, repo Repo) string {
	sources := ch.Sources()
	if len(sources) < 2 {
		return ""
	}
	for _, s := range sources {
		if sameRepoName(s.Repository, repo.Name) {
			return s.ID
		}
	}
	return ""
}

// repoChoices returns the sources of ch that the repository answer lists. An
// engine with one source lists none, so the page shows no choice.
func repoChoices(ch Channel) []apitypes.EngineChannelChoice {
	out := []apitypes.EngineChannelChoice{}
	if ch == nil {
		return out
	}
	sources := ch.Sources()
	if len(sources) < 2 {
		return out
	}
	for _, s := range sources {
		out = append(out, apitypes.EngineChannelChoice{ID: s.ID, Repository: s.Repository})
	}
	return out
}

// sameRepoName reports whether two repository names name one repository. A
// name that does not parse is compared as text.
func sameRepoName(a, b string) bool {
	ra, errA := config.ParseRepository(a)
	rb, errB := config.ParseRepository(b)
	if errA == nil && errB == nil {
		return ra.Same(rb)
	}
	return strings.EqualFold(a, b)
}

// defaultComparable reports whether the releases of repo order against the
// default copy def. A managed copy compares when it came from repo; a record
// that names no repository came from the default repository of its engine. A
// copy that Spork did not install compares only with the default repository,
// by version as before.
func defaultComparable(def Record, repo Repo) bool {
	switch {
	case def.ID == "":
		return false
	case def.Managed == nil:
		return repo.Default
	case def.Managed.Repo == "":
		return repo.Default
	}
	return sameRepoName(def.Managed.Repo, repo.Name)
}

// threeNumbers is a tag of three numbers, with an optional "v" and an optional
// suffix.
var threeNumbers = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z]+(?:\.[0-9A-Za-z]+)*)?$`)

// compareInRepo orders two releases of one repository: by number when both
// tags have three numbers, otherwise by the time of publication. It returns 0
// when a time is not known.
func compareInRepo(a, b fetch.Release) int {
	if threeNumbers.MatchString(a.Tag) && threeNumbers.MatchString(b.Tag) {
		return fetch.CompareTags(fetch.VersionTags, a.Tag, b.Tag)
	}
	if a.PublishedAt.IsZero() || b.PublishedAt.IsZero() {
		return 0
	}
	return a.PublishedAt.Compare(b.PublishedAt)
}

// defaultRelease returns the release of the default copy as compareInRepo
// reads it: its tag, and its time of publication when the feed lists that tag.
func defaultRelease(def Record, releases []fetch.Release) fetch.Release {
	tag := def.Version
	if def.Managed != nil && def.Managed.Tag != "" {
		tag = def.Managed.Tag
	}
	out := fetch.Release{Tag: tag}
	for _, r := range releases {
		if strings.TrimPrefix(r.Tag, "v") == strings.TrimPrefix(tag, "v") {
			out.PublishedAt = r.PublishedAt
			break
		}
	}
	return out
}

// newerThanDefault reports whether r is newer than the default copy. A copy
// that Spork did not install compares by version as before, except that two
// build tags compare by their build number.
func newerThanDefault(r fetch.Release, def Record, defRel fetch.Release) bool {
	if def.Managed == nil {
		v := strings.TrimPrefix(def.Version, "v")
		tag := strings.TrimPrefix(r.Tag, "v")
		if n, ok := buildNumber(tag); ok {
			if m, ok := buildNumber(v); ok {
				return n > m
			}
		}
		return v != "" && fetch.CompareTags(fetch.VersionTags, tag, v) > 0
	}
	return compareInRepo(r, defRel) > 0
}

// buildNumber returns the build number of a build tag such as "b13171" or
// "b13171-mix-ed41b12", and false for any other text.
func buildNumber(v string) (int64, bool) {
	if !buildPattern.MatchString(v) {
		return 0, false
	}
	digits, _, _ := strings.Cut(v[1:], "-")
	n, err := strconv.ParseInt(digits, 10, 64)
	return n, err == nil
}

// hasAll reports whether every name is the name of one of the assets.
func hasAll(assets []fetch.Asset, names []string) bool {
	for _, name := range names {
		if !slices.ContainsFunc(assets, func(a fetch.Asset) bool { return a.Name == name }) {
			return false
		}
	}
	return true
}

// installability returns whether Spork can install a release now, and the
// reason when it cannot. It checks the archive, the checksums, and then the
// trust, in that order.
func installability(archiveBytes int64, hasChecksums, verified, accepted bool) (bool, string) {
	switch {
	case archiveBytes <= 0:
		return false, apitypes.EngineReleaseBlockedNoArchive
	case !hasChecksums:
		return false, apitypes.EngineReleaseBlockedNoChecksum
	case !verified && !accepted:
		return false, apitypes.EngineReleaseBlockedNotAccepted
	}
	return true, ""
}

// Repository returns the repository setting of the engine and the repository
// that it follows now. A saved value that Spork cannot follow is reported in
// Problem, not as an error, so the owner can correct it, and its text is left
// out of Saved. The refusal: engine_channel_not_found for an engine without a
// repository setting.
func (in *Installer) Repository(_ context.Context, engineID string) (apitypes.EngineRepository, error) {
	id := engine.ID(engineID)
	def, ok := DefaultRepo(id)
	if !ok {
		_, err := ResolveRepo(id, config.EngineRepo{})
		return apitypes.EngineRepository{}, err
	}
	cfg, err := config.Load(in.layout.ConfigFile())
	if err != nil {
		return apitypes.EngineRepository{}, fmt.Errorf("read the config file: %w", err)
	}
	set, _ := cfg.Engines.Repos.Of(engineID)
	return in.repositoryOf(id, def, set), nil
}

// repositoryOf returns the answer for the repository setting set of the engine.
// Saved holds the text of the setting only when Spork can follow it.
func (in *Installer) repositoryOf(id engine.ID, def string, set config.EngineRepo) apitypes.EngineRepository {
	out := apitypes.EngineRepository{
		Engine: string(id), Default: def, HasChannel: in.channels[id] != nil,
		Channels: repoChoices(in.channels[id]),
	}
	repo, err := ResolveRepo(id, set)
	if err != nil {
		// The saved text stays out of the answer: a hand edit can put a user
		// name or a password into it, and every session may read the route.
		// The message of the error never repeats the text.
		out.Trust, out.Problem = apitypes.EngineRepoNotAccepted, err.Error()
		return out
	}
	r, _ := config.ParseRepository(repo.Name)
	out.Saved, out.Effective, out.URL, out.Trust = set.Repo, repo.Name, r.URL(), trustOf(in.channels[id], repo)
	return out
}

// SetRepository saves the repository that the engine follows and whether the
// owner accepts installs from it that Spork cannot verify. It replaces both
// parts of the setting. It reads nothing from the network: the next read of the
// releases and the next daily check use the new repository. A text that is not
// a repository is a config.Problem with the code repo_invalid or repo_not_https,
// and nothing changes.
func (in *Installer) SetRepository(ctx context.Context, engineID string, req apitypes.EngineRepositoryRequest) (apitypes.EngineRepository, error) {
	id := engine.ID(engineID)
	def, ok := DefaultRepo(id)
	if !ok {
		_, err := ResolveRepo(id, config.EngineRepo{})
		return apitypes.EngineRepository{}, err
	}
	d, _ := config.ParseRepository(def)
	set := config.EngineRepo{}
	effective := d
	if strings.TrimSpace(req.Repo) != "" {
		r, err := config.ParseRepository(req.Repo)
		if err != nil {
			return apitypes.EngineRepository{}, err
		}
		if !r.Same(d) {
			set.Repo, effective = r.String(), r
		}
	}
	if req.Accept {
		set.Accepted = effective.String()
	}

	if err := os.MkdirAll(filepath.Dir(in.layout.ConfigFile()), 0o700); err != nil {
		return apitypes.EngineRepository{}, fmt.Errorf("make the folder of the config file: %w", err)
	}
	if _, err := config.Update(ctx, in.layout.ConfigFile(), func(c *config.Config) error {
		c.Engines.Repos.Set(engineID, set)
		return nil
	}); err != nil {
		return apitypes.EngineRepository{}, err
	}
	in.log.InfoContext(ctx, "the repository of an engine is saved; the next check uses it",
		"engine", id, "repository", effective.String(), "accepted", req.Accept)
	return in.repositoryOf(id, def, set), nil
}
