package enginemgr

import (
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/engine/llamacpp"
	"github.com/bambash/spork/internal/engine/vllm"
	"github.com/bambash/spork/internal/fetch"
)

// channelRefusal returns the refusal of an install call, or fails the test
// when the error is not engine_channel_not_found.
func channelRefusal(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != apitypes.CodeEngineChannelNotFound {
		t.Fatalf("err = %v, want engine_channel_not_found", err)
	}
	return e
}

func TestChannelsCoverTheirPlatforms(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ch       Channel
		platform string
		want     bool
	}{
		{"basalt on windows-arm64", basaltChannel{}, "windows-arm64", true},
		{"basalt on linux-x64", basaltChannel{}, "linux-x64", true},
		{"basalt on linux-arm64", basaltChannel{}, "linux-arm64", true},
		{"basalt on windows-x64", basaltChannel{}, "windows-x64", true},
		{"llama.cpp on windows-arm64", NewLlamaCppChannel(nil), "windows-arm64", true},
		{"llama.cpp on linux-x64", NewLlamaCppChannel(nil), "linux-x64", false},
		{"llama.cpp on linux-arm64", NewLlamaCppChannel(nil), "linux-arm64", false},
		{"llama.cpp on windows-x64", NewLlamaCppChannel(nil), "windows-x64", false},
		{"vLLM on windows-arm64", NewVLLMChannel(nil), "windows-arm64", true},
		{"vLLM on linux-x64", NewVLLMChannel(nil), "linux-x64", false},
		{"vLLM on linux-arm64", NewVLLMChannel(nil), "linux-arm64", false},
		{"vLLM on windows-x64", NewVLLMChannel(nil), "windows-x64", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := covers(tc.ch, tc.platform); got != tc.want {
				t.Errorf("covers(%s, %s) = %v, want %v", tc.ch.Engine(), tc.platform, got, tc.want)
			}
		})
	}
}

// routeGitHub makes the fixture's fetch clients send the GitHub hosts to the
// fixture's server, so a request to a release feed is counted by totalHits.
func (fx *fixture) routeGitHub() {
	fx.t.Helper()
	to, err := url.Parse(fx.srv.URL)
	if err != nil {
		fx.t.Fatal(err)
	}
	hc := &http.Client{Transport: hostRewrite{base: fx.srv.Client().Transport, to: to}}
	space := func(string) (uint64, error) { return 1 << 40, nil }
	fopts := fetch.Options{HTTPClient: hc, CacheDir: filepath.Join(fx.layout.CacheDir(), "releases"), FreeSpace: space}
	fx.opts.Fetch = fetch.New(fopts)
	fopts.Offline = true
	fx.opts.Cached = fetch.New(fopts)
}

func TestAnUncoveredEngineHasNoChannel(t *testing.T) {
	for _, tt := range []struct{ platform, uvDir string }{
		{"linux-x64", "uv-x86_64-unknown-linux-gnu"},
		{"linux-arm64", "uv-aarch64-unknown-linux-gnu"},
	} {
		t.Run(tt.platform, func(t *testing.T) { testUncoveredEngine(t, tt.platform, tt.uvDir) })
	}
}

func testUncoveredEngine(t *testing.T, platform, uvDir string) {
	fx := newLinuxFixtureOn(t, platform, uvDir)
	fx.opts.Channels = append(fx.opts.Channels,
		NewLlamaCppChannel(llamacpp.New(llamacpp.Deps{})), NewVLLMChannel(vllm.New(vllm.Options{})))
	fx.routeGitHub()
	in := fx.installer()
	ctx := t.Context()
	before := fx.totalHits()

	for _, id := range []string{"llamacpp", "vllm"} {
		got, err := in.Repository(ctx, id)
		if err != nil {
			t.Fatalf("Repository(%s): %v", id, err)
		}
		if got.HasChannel {
			t.Errorf("Repository(%s) on %s: has_channel = true, want false", id, platform)
		}
		if got.Effective != got.Default {
			t.Errorf("Repository(%s) effective = %q, want the default %q", id, got.Effective, got.Default)
		}

		_, err = in.Releases(ctx, id, true)
		e := channelRefusal(t, err)
		if !strings.Contains(e.Message, platform) || strings.Contains(e.Message, "by hand") {
			t.Errorf("Releases(%s) message = %q, want the platform and no advice to install by hand", id, e.Message)
		}
		if _, err := in.Installs(ctx, id); err == nil {
			t.Errorf("Installs(%s): no error, want engine_channel_not_found", id)
		} else {
			channelRefusal(t, err)
		}
		_, err = in.Install(ctx, id, apitypes.EngineInstallRequest{Version: testVersion})
		channelRefusal(t, err)
	}

	if n := fx.totalHits() - before; n != 0 {
		t.Errorf("the test server received %d requests for the uncovered engines, want none", n)
	}

	// A saved setting stays saved and can still be changed.
	got, err := in.SetRepository(ctx, "llamacpp", apitypes.EngineRepositoryRequest{Repo: "https://forge.example/team/llama-fork"})
	if err != nil {
		t.Fatalf("SetRepository(llamacpp): %v", err)
	}
	if got.Effective != "https://forge.example/team/llama-fork" || got.HasChannel {
		t.Errorf("SetRepository(llamacpp) = effective %q, has_channel %v", got.Effective, got.HasChannel)
	}

	basalt, err := in.Repository(ctx, "basalt")
	if err != nil {
		t.Fatal(err)
	}
	if !basalt.HasChannel {
		t.Errorf("Repository(basalt) on %s: has_channel = false, want true", platform)
	}
}

func TestCoveredEnginesKeepTheirChannel(t *testing.T) {
	fx := newFixture(t)
	fx.opts.Channels = append(fx.opts.Channels,
		NewLlamaCppChannel(llamacpp.New(llamacpp.Deps{})), NewVLLMChannel(vllm.New(vllm.Options{})))
	in := fx.installer()
	for _, id := range []string{"basalt", "llamacpp", "vllm"} {
		got, err := in.Repository(t.Context(), id)
		if err != nil {
			t.Fatalf("Repository(%s): %v", id, err)
		}
		if !got.HasChannel {
			t.Errorf("Repository(%s) on %s: has_channel = false, want true", id, testPlatform)
		}
	}
}

func TestAnUnknownEngineKeepsItsAdvice(t *testing.T) {
	fx := newLinuxFixture(t)
	in := fx.installer()
	_, err := in.Releases(t.Context(), "llamacpp", false)
	e := channelRefusal(t, err)
	if !strings.Contains(e.Message, "Install it by hand") {
		t.Errorf("message = %q, want the advice to install by hand", e.Message)
	}
}
