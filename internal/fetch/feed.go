package fetch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bambash/spork/internal/store"
)

const (
	// defaultFeedBase is the base address of a Feed that names none.
	defaultFeedBase = "https://api.github.com"

	// maxFeedBytes is the largest answer of a release feed that is read. A
	// page of releases with many assets has a few megabytes.
	maxFeedBytes = 16 << 20

	// feedCacheFormat is the version of the cache file. A file with another
	// number is not used, so a change to Release, or to the rules for what
	// a list can hold, cannot leave an old list in use for as long as the
	// server answers "not modified".
	feedCacheFormat = 3
)

// Feed names the releases of one repository on a forge that has the release
// API of GitHub.
type Feed struct {
	// BaseURL is the address of the API. The default is
	// https://api.github.com. Another forge with the same API gives its own,
	// such as https://forge.example/api/v1.
	BaseURL string
	// Owner and Repo name the repository.
	Owner string
	Repo  string
}

// Release is one release of a feed.
type Release struct {
	// Tag is the tag of the release, such as "v1.2.3".
	Tag string `json:"tag"`
	// Name is the title of the release. It can be empty.
	Name string `json:"name"`
	// PublishedAt is the time of publication, or the zero time when the
	// feed gave none.
	PublishedAt time.Time `json:"published_at"`
	// Prerelease is true when the publisher marked the release as one.
	Prerelease bool `json:"prerelease"`
	// Notes is the text of the release as the publisher wrote it.
	Notes string `json:"notes"`
	// Assets are the files of the release.
	Assets []Asset `json:"assets"`
}

// Asset is one file of a release.
type Asset struct {
	// Name is a plain file name, under the rules that ExtractZip has for
	// one part of an entry name. It is not empty, "." or "..". It holds no
	// slash, backslash, colon or control character, and none of <>"|?*. It
	// does not end with a dot or a space, and it is not the name of a
	// Windows device. Releases leaves out an asset with another name, so a
	// path that is built from a folder and Name names a file in that
	// folder.
	Name string `json:"name"`
	// URL is the download address.
	URL string `json:"url"`
	// Size is the size in bytes as the feed states it.
	Size int64 `json:"size"`
	// SHA256 is the digest that the feed gives for the file. It has no
	// digest when the feed gives none, or gives one in another form. Nothing
	// in this package decides what an asset without a digest may do; the
	// installs that use the asset decide that.
	SHA256 Digest `json:"sha256"`
}

// digestPrefix starts the digest of a release asset in the feed.
const digestPrefix = "sha256:"

// digestLen is the length of a digest in the feed: the prefix and 64 hex
// digits. A longer or shorter text is refused before any other check.
const digestLen = len(digestPrefix) + 2*sha256.Size

// Digest is the SHA-256 digest of an asset. The zero value has no digest.
// The field is not exported, so a Digest that has one is always a valid
// one: it comes from parseDigest, which checks the form of the text.
type Digest struct {
	hex string
}

// parseDigest reads a digest of the form sha256: followed by 64 hex digits.
// The algorithm name is lower case. The hex digits may be in either case,
// and the result holds them in lower case. Any other text gives no digest.
func parseDigest(s string) (Digest, bool) {
	if len(s) != digestLen || !strings.HasPrefix(s, digestPrefix) {
		return Digest{}, false
	}
	hexPart := s[len(digestPrefix):]
	if _, err := hex.DecodeString(hexPart); err != nil {
		return Digest{}, false
	}
	return Digest{hex: strings.ToLower(hexPart)}, true
}

// Has reports whether the asset has a digest.
func (d Digest) Has() bool {
	return d.hex != ""
}

// Hex returns the digest as 64 lower-case hex digits, or "" when there is
// none.
func (d Digest) Hex() string {
	return d.hex
}

// MarshalJSON writes the digest in the form of the feed, or "" when there
// is none.
func (d Digest) MarshalJSON() ([]byte, error) {
	if d.hex == "" {
		return []byte(`""`), nil
	}
	return json.Marshal(digestPrefix + d.hex)
}

// UnmarshalJSON reads a digest in the form of the feed. Any other value
// gives no digest, and is not an error.
func (d *Digest) UnmarshalJSON(data []byte) error {
	*d = wireDigest(data)
	return nil
}

// wireDigest reads the digest of an asset of the release API. The value is
// kept raw, so a value of another type gives no digest and does not fail
// the whole release list.
func wireDigest(raw json.RawMessage) Digest {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return Digest{}
	}
	d, _ := parseDigest(s)
	return d
}

// FeedResult is an answer of Releases.
type FeedResult struct {
	// Releases holds the releases, the latest publication first. Drafts are
	// left out. Newest finds the release with the newest tag.
	Releases []Release
	// DroppedAssets is the number of assets that were left out because
	// their names are not plain file names. A caller can log it: a feed
	// with such a name is broken, or someone tried a trick.
	DroppedAssets int
	// FetchedAt is the time at which the server last gave this list or
	// confirmed it.
	FetchedAt time.Time
	// FromCache is true when the list was read from the cache folder: the
	// server said that it did not change, the Offline switch is set, or the
	// request failed.
	FromCache bool
}

// feedCache is the content of a cache file.
type feedCache struct {
	Format    int       `json:"format"`
	URL       string    `json:"url"`
	ETag      string    `json:"etag,omitempty"`
	FetchedAt time.Time `json:"fetched_at"`
	Releases  []Release `json:"releases"`
	// DroppedAssets is the count for the FeedResult.
	DroppedAssets int `json:"dropped_assets,omitempty"`
}

func (fc *feedCache) result() FeedResult {
	if fc == nil {
		return FeedResult{}
	}
	return FeedResult{Releases: fc.Releases, DroppedAssets: fc.DroppedAssets, FetchedAt: fc.FetchedAt, FromCache: true}
}

// Releases returns the releases of a feed, the latest publication first. It
// reads the first page of the list, which holds the latest releases: 30 of
// them on GitHub.
//
// The answer is kept in the cache folder of the Client together with its
// ETag. The next call sends the ETag. A server whose list did not change
// then answers "not modified" and sends no list, and Releases returns the
// kept answer. Releases sends no token.
//
// When the server limits requests (status 403 or 429 with no quota left or
// with a Retry-After header, or any 429), the error is a *RateLimitError
// that holds the time to try again. When any request fails and the cache
// holds an earlier answer, Releases returns that answer together with the
// error, so the caller can show the old list and say why it is old.
//
// The request and its answer have the ReadTimeout of the Client as their
// time limit. An answer that takes longer is a failed request.
//
// With the Offline switch set, Releases makes no request. It returns the
// cached answer, or ErrOffline when there is none.
func (c *Client) Releases(ctx context.Context, feed Feed) (FeedResult, error) {
	u, err := c.feedURL(feed)
	if err != nil {
		return FeedResult{}, fmt.Errorf("release feed: %w", err)
	}
	shown := redact(u)
	cachePath := c.feedCachePath(u)
	cached := c.readFeedCache(cachePath, u.String())

	if c.offline {
		if cached == nil {
			return FeedResult{}, ErrOffline
		}
		return cached.result(), nil
	}

	own := http.Header{"Accept": {"application/vnd.github+json, application/json;q=0.9"}}
	if cached != nil && cached.ETag != "" {
		own.Set("If-None-Match", cached.ETag)
	}
	readCtx, cancel := context.WithTimeout(ctx, c.readTimeout)
	defer cancel()
	resp, err := c.get(readCtx, u, own, nil)
	if err != nil {
		return cached.result(), fmt.Errorf("read the release feed: %w", c.slowAnswer(ctx, readCtx, err))
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotModified && cached != nil:
		cached.FetchedAt = c.now()
		c.writeFeedCache(cachePath, cached)
		return cached.result(), nil

	case resp.StatusCode == http.StatusOK:
		body, err := readLimited(resp.Body, maxFeedBytes)
		if err != nil {
			return cached.result(), fmt.Errorf("read the release feed %s: %w", shown, c.slowAnswer(ctx, readCtx, err))
		}
		releases, dropped, err := parseReleases(body)
		if err != nil {
			return cached.result(), fmt.Errorf("read the release feed %s: %w", shown, err)
		}
		if dropped > 0 {
			c.log.Warn("fetch: the release feed names assets that are not plain file names", "url", shown, "dropped", dropped)
		}
		fresh := &feedCache{
			Format:        feedCacheFormat,
			URL:           u.String(),
			ETag:          entityTag(resp.Header.Get("ETag")),
			FetchedAt:     c.now(),
			Releases:      releases,
			DroppedAssets: dropped,
		}
		c.writeFeedCache(cachePath, fresh)
		return FeedResult{Releases: releases, DroppedAssets: dropped, FetchedAt: fresh.FetchedAt}, nil
	}

	if retryAt, limited := rateLimit(resp, c.now()); limited {
		c.log.Info("fetch: the release feed limits requests", "url", shown, "retry_at", retryAt)
		return cached.result(), &RateLimitError{URL: shown, RetryAt: retryAt}
	}
	return cached.result(), fmt.Errorf("read the release feed: %w", &HTTPError{URL: shown, StatusCode: resp.StatusCode})
}

// slowAnswer returns the error for an answer that did not arrive within the
// read time limit of the Client, when that is why err happened. Otherwise
// it returns err. ctx is the context of the caller, and readCtx the one
// with the time limit.
func (c *Client) slowAnswer(ctx, readCtx context.Context, err error) error {
	if ctx.Err() == nil && errors.Is(readCtx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("no complete answer in %s: %w", c.readTimeout, context.DeadlineExceeded)
	}
	return err
}

// feedURL returns the address of the release list of a feed.
func (c *Client) feedURL(f Feed) (*url.URL, error) {
	if !validFeedName(f.Owner) || !validFeedName(f.Repo) {
		return nil, errors.New("the owner and the repository must be names of letters, digits, '.', '-' and '_'")
	}
	base := f.BaseURL
	if base == "" {
		base = defaultFeedBase
	}
	u, err := c.parseURL(base)
	if err != nil {
		return nil, fmt.Errorf("the base address: %w", err)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("the base address must not hold a query string or a fragment")
	}
	return u.JoinPath("repos", f.Owner, f.Repo, "releases"), nil
}

// validFeedName reports whether name can be the owner or the repository of
// a feed. The name becomes a part of a path, so it must not be able to
// change the path.
func validFeedName(name string) bool {
	if name == "" || len(name) > 100 || name == "." || name == ".." {
		return false
	}
	for i := range len(name) {
		c := name[i]
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		digit := c >= '0' && c <= '9'
		if !letter && !digit && c != '.' && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// feedCachePath returns the cache file of a feed address, or "" when the
// Client keeps no cache.
func (c *Client) feedCachePath(u *url.URL) string {
	if c.cacheDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(u.String()))
	return filepath.Join(c.cacheDir, "releases-"+hex.EncodeToString(sum[:8])+".json")
}

// readFeedCache returns the cached answer for a feed address, or nil when
// there is none that can be used.
func (c *Client) readFeedCache(path, address string) *feedCache {
	if path == "" {
		return nil
	}
	var cached feedCache
	if err := store.ReadJSON(path, &cached); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.log.Warn("fetch: the cached release feed cannot be read", "error", err)
		}
		return nil
	}
	if cached.Format != feedCacheFormat || cached.URL != address || cached.DroppedAssets < 0 {
		return nil
	}
	// The file is data from the disk. An ETag that is not one would make
	// every later request fail, and the names of the assets must keep the
	// promise of Asset.Name.
	cached.ETag = entityTag(cached.ETag)
	for i := range cached.Releases {
		kept, dropped := plainAssets(cached.Releases[i].Assets)
		cached.Releases[i].Assets = kept
		cached.DroppedAssets += dropped
	}
	return &cached
}

// writeFeedCache keeps an answer for later calls. A failure is logged and
// not returned: the answer in hand is still good.
func (c *Client) writeFeedCache(path string, cache *feedCache) {
	if path == "" {
		return
	}
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = store.WriteJSON(path, cache, 0o600)
	}
	if err != nil {
		c.log.Warn("fetch: the release feed cannot be cached", "error", err)
	}
}

// entityTag returns tag when it is an entity tag, strong or weak, and ""
// otherwise. A weak tag is good enough for If-None-Match.
func entityTag(tag string) string {
	strong, _ := strings.CutPrefix(tag, "W/")
	if strongETag(strong) == "" {
		return ""
	}
	return tag
}

// rateLimit reports whether an answer says that the server limits the
// requests of this client, and when a new request can succeed. The time is
// zero when the answer gives none.
func rateLimit(resp *http.Response, now time.Time) (retryAt time.Time, limited bool) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	limited = resp.StatusCode == http.StatusTooManyRequests
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		limited = true
		if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil && reset > 0 {
			retryAt = time.Unix(reset, 0)
		}
	}
	if wait, ok := retryAfter(resp.Header, now); ok {
		limited = true
		if at := now.Add(wait); at.After(retryAt) {
			retryAt = at
		}
	}
	return retryAt, limited
}

// readLimited reads all of r, and fails when r holds more than limit bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the answer is larger than %d bytes", limit)
	}
	return data, nil
}

// plainAssets returns the assets whose names are plain file names, and the
// number of the others.
func plainAssets(assets []Asset) (kept []Asset, dropped int) {
	kept = make([]Asset, 0, len(assets))
	for _, a := range assets {
		if !plainFileName(a.Name) {
			dropped++
			continue
		}
		kept = append(kept, a)
	}
	return kept, dropped
}

// plainFileName reports whether name is the name of one file under the
// rules for the name of an archive entry. A caller can join such a name to
// a folder of its own, on Windows and on other systems: the path then
// names a file in that folder, and nothing else.
func plainFileName(name string) bool {
	parts, dir, reason := entryPath(name)
	return reason == "" && !dir && len(parts) == 1
}

// parseReleases reads the release list of the GitHub API and of the forges
// that copy it. It leaves out drafts and entries without a tag, and puts
// the latest publication first. dropped is the number of assets that it
// left out because their names are not plain file names.
func parseReleases(body []byte) (releases []Release, dropped int, err error) {
	var wire []struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		PublishedAt string `json:"published_at"`
		Prerelease  bool   `json:"prerelease"`
		Draft       bool   `json:"draft"`
		Body        string `json:"body"`
		Assets      []struct {
			Name   string          `json:"name"`
			Size   int64           `json:"size"`
			URL    string          `json:"browser_download_url"`
			Digest json.RawMessage `json:"digest"`
		} `json:"assets"`
	}
	// The decoder takes "null" for a list. A forge that has no releases
	// sends "[]".
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, 0, errors.New("the answer is not a release list")
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, 0, fmt.Errorf("the answer is not a release list: %w", err)
	}
	releases = make([]Release, 0, len(wire))
	for _, w := range wire {
		if w.Draft || w.TagName == "" {
			continue
		}
		release := Release{
			Tag:        w.TagName,
			Name:       w.Name,
			Prerelease: w.Prerelease,
			Notes:      w.Body,
			Assets:     make([]Asset, 0, len(w.Assets)),
		}
		// A date in another form is not worth losing the whole list for.
		if at, err := time.Parse(time.RFC3339, w.PublishedAt); err == nil {
			release.PublishedAt = at.UTC()
		}
		for _, a := range w.Assets {
			if !plainFileName(a.Name) {
				dropped++
				continue
			}
			release.Assets = append(release.Assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size, SHA256: wireDigest(a.Digest)})
		}
		releases = append(releases, release)
	}
	// A release without a time comes last. Equal times keep the order of
	// the feed.
	slices.SortStableFunc(releases, func(a, b Release) int { return b.PublishedAt.Compare(a.PublishedAt) })
	return releases, dropped, nil
}
