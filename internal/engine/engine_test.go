package engine

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestAPIPaths(t *testing.T) {
	want := map[API]string{
		APIOpenAIChat:           "/v1/chat/completions",
		APIOpenAICompletions:    "/v1/completions",
		APIOpenAIResponses:      "/v1/responses",
		APIOpenAIEmbeddings:     "/v1/embeddings",
		APIAnthropicMessages:    "/v1/messages",
		APIAnthropicCountTokens: "/v1/messages/count_tokens",
	}
	if len(APIs()) != len(want) {
		t.Fatalf("APIs() has %d entries, want %d", len(APIs()), len(want))
	}
	for _, api := range APIs() {
		if api.Path() != want[api] {
			t.Errorf("%s has the path %q, want %q", api, api.Path(), want[api])
		}
		back, ok := APIForPath(api.Path())
		if !ok || back != api {
			t.Errorf("APIForPath(%q) = %q, %v, want %q", api.Path(), back, ok, api)
		}
	}
	if API("openai.images").Path() != "" {
		t.Error("an unknown API must have no path")
	}
	if _, ok := APIForPath("/v1/models"); ok {
		t.Error("a path of no data-plane API must not match")
	}
	if _, ok := APIForPath(""); ok {
		t.Error("an empty path must not match the unknown API")
	}
}

func TestNewCapabilitiesIsCanonical(t *testing.T) {
	a := NewCapabilities(
		[]string{"threads", "ctx-size", "threads"},
		[]string{"tools", "caching", "tools"},
		[]API{APIOpenAIChat, APIAnthropicMessages, APIOpenAIChat},
	)
	b := NewCapabilities(
		[]string{"ctx-size", "threads"},
		[]string{"caching", "tools"},
		[]API{APIAnthropicMessages, APIOpenAIChat},
	)
	if !slices.Equal(a.Options, b.Options) || !slices.Equal(a.Features, b.Features) || !slices.Equal(a.APIs, b.APIs) {
		t.Errorf("two reads of one build differ: %+v and %+v", a, b)
	}
	if strings.Join(a.Options, ",") != "ctx-size,threads" {
		t.Errorf("options = %v, want them in order and without repeats", a.Options)
	}
	if !a.HasOption("threads") || a.HasOption("port") {
		t.Error("HasOption gave the wrong answer")
	}
	if !a.HasFeature("tools") || a.HasFeature("vision") {
		t.Error("HasFeature gave the wrong answer")
	}
	if !a.Speaks(APIOpenAIChat) || a.Speaks(APIOpenAIEmbeddings) {
		t.Error("Speaks gave the wrong answer")
	}

	in := []string{"b", "a"}
	NewCapabilities(in, nil, nil)
	if in[0] != "b" {
		t.Error("NewCapabilities changed the list it was given")
	}
	if c := NewCapabilities(nil, nil, nil); c.Options != nil || c.Features != nil || c.APIs != nil {
		t.Errorf("empty capabilities = %+v, want nil lists", c)
	}
}

func TestModelRefFiles(t *testing.T) {
	m := ModelRef{
		Path: "first.gguf",
		Extra: []ModelFile{
			{Role: RoleSplit, Path: "second.gguf"},
			{Role: RoleProjector, Path: "projector.gguf"},
			{Role: RoleSplit, Path: "third.gguf"},
		},
	}
	if m.Projector() != "projector.gguf" {
		t.Errorf("Projector() = %q", m.Projector())
	}
	if got := strings.Join(m.SplitFiles(), ","); got != "second.gguf,third.gguf" {
		t.Errorf("SplitFiles() = %q, want the later files in order", got)
	}
	if (ModelRef{}).Projector() != "" || (ModelRef{}).SplitFiles() != nil {
		t.Error("a model with no further files must have none")
	}
}

func TestInstallationJSON(t *testing.T) {
	inst := Installation{
		Engine: LlamaCpp, Version: "b0001", Root: "root", Executable: "exe",
		Managed: true, Channel: "upstream", Health: HealthDegraded,
		Problems: []Problem{{Code: "library_missing", Message: "A library is missing."}},
	}
	data, err := json.Marshal(inst)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"engine":"llamacpp","version":"b0001","root":"root","executable":"exe","managed":true,"channel":"upstream","health":"degraded","problems":[{"code":"library_missing","message":"A library is missing."}]}`
	if string(data) != want {
		t.Errorf("JSON = %s\nwant   %s", data, want)
	}
}

func TestIdentifiersAreStable(t *testing.T) {
	// The API, the config file and the state file store these texts.
	ids := []struct{ got, want string }{
		{string(Basalt), "basalt"},
		{string(LlamaCpp), "llamacpp"},
		{string(VLLM), "vllm"},
		{string(Fake), "fake"},
		{string(FormatBasaltPack), "basalt_pack"},
		{string(FormatGGUF), "gguf"},
		{string(FormatSafetensors), "safetensors"},
		{string(FormatFake), "fake"},
		{string(ExitClean), "clean"},
		{string(ExitRefusedSetting), "refused_setting"},
		{string(ExitOutOfMemory), "out_of_memory"},
		{string(ExitMissingLibrary), "missing_library"},
		{string(ExitPortInUse), "port_in_use"},
		{string(ExitCrash), "crash"},
		{string(ExitUnknown), "unknown"},
		{string(StateStarting), "starting"},
		{string(StateLoading), "loading"},
		{string(StateReady), "ready"},
		{string(StateFailed), "failed"},
	}
	for _, id := range ids {
		if id.got != id.want {
			t.Errorf("identifier %q changed, want %q", id.got, id.want)
		}
	}
}
