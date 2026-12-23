package apitypes

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The JSON of each type, as a client that is not written in Go sees it.
func TestWireForm(t *testing.T) {
	at := time.Date(2031, 3, 4, 5, 6, 7, 0, time.UTC)
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{
			"an error",
			ErrorBody{Error: ErrorInfo{Code: CodeNotFound, Message: "There is no such model.", Detail: map[string]any{}}},
			`{"error":{"code":"not_found","message":"There is no such model.","detail":{}}}`,
		},
		{
			"an error with a detail",
			ErrorBody{Error: ErrorInfo{Code: CodeInvalidJSON, Message: "The field is wrong.", Detail: map[string]any{"field": "name"}}},
			`{"error":{"code":"invalid_json","message":"The field is wrong.","detail":{"field":"name"}}}`,
		},
		{
			"an error for a value of the query",
			ErrorBody{Error: ErrorInfo{Code: CodeInvalidRequest, Message: "The challenge is wrong.", Detail: map[string]any{"parameter": PingChallengeParameter}}},
			`{"error":{"code":"invalid_request","message":"The challenge is wrong.","detail":{"parameter":"challenge"}}}`,
		},
		{
			"the ping",
			Ping{App: AppName},
			`{"app":"spork"}`,
		},
		{
			"the ping with the proof of the daemon",
			Ping{App: AppName, Proof: "oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8"},
			`{"app":"spork","proof":"oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8"}`,
		},
		{
			"the ping with the proof of a session",
			Ping{App: AppName, Proof: "oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8", SessionProof: "qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo"},
			`{"app":"spork","proof":"oSI7C_Ae5nlfwGCmnlQRsXVps9KER0wZSfSquO25qO8","session_proof":"qA2IeCV_mU1k42vi5Edf7lCIOLbLWQYHOfEroXAZ_Bo"}`,
		},
		{
			"a stop request",
			DaemonStopRequest{WaitSeconds: ptr(120)},
			`{"wait_seconds":120}`,
		},
		{
			"a stop request with no wait",
			DaemonStopRequest{},
			`{}`,
		},
		{
			"the answer to a stop request",
			DaemonStopAnswer{InFlight: 2, WaitSeconds: 120},
			`{"in_flight":2,"wait_seconds":120}`,
		},
		{
			"the ping of a daemon with a workbench password",
			Ping{App: AppName, PasswordSignIn: true},
			`{"app":"spork","password_sign_in":true}`,
		},
		{
			"a password",
			PasswordRequest{Password: "example-not-a-password"},
			`{"password":"example-not-a-password"}`,
		},
		{
			"the workbench address on every address",
			ControlSettings{Host: "0.0.0.0", Port: 7776, LAN: true, BoundAddr: "0.0.0.0:7776",
				WorkbenchURLs: []string{"http://127.0.0.1:7776/", "http://192.0.2.10:7776/"}, PasswordSet: true, CanChange: true, Addresses: []string{}},
			`{"host":"0.0.0.0","port":7776,"lan":true,"bound_addr":"0.0.0.0:7776","workbench_urls":["http://127.0.0.1:7776/","http://192.0.2.10:7776/"],"certificate":null,"password_set":true,"can_change":true,"addresses":[]}`,
		},
		{
			"the certificate of the workbench on every address",
			ControlSettings{Host: "0.0.0.0", Port: 7776, LAN: true, BoundAddr: "0.0.0.0:7776",
				WorkbenchURLs: []string{"http://127.0.0.1:7776/", "https://192.0.2.10:7776/"}, LANFallbackReason: LANFallbackCertificate,
				Certificate: &WorkbenchCertificate{Fingerprint: "11:22", AuthorityFingerprint: "AA:BB", AuthorityPEM: "-----BEGIN CERTIFICATE-----\n",
					NotAfter: at, Addresses: []string{"127.0.0.1", "192.0.2.10"}}, CanChange: true, Addresses: []string{}},
			`{"host":"0.0.0.0","port":7776,"lan":true,"bound_addr":"0.0.0.0:7776","workbench_urls":["http://127.0.0.1:7776/","https://192.0.2.10:7776/"],"lan_fallback_reason":"certificate","certificate":{"fingerprint":"11:22","authority_fingerprint":"AA:BB","authority_pem":"-----BEGIN CERTIFICATE-----\n","not_after":"2031-03-04T05:06:07Z","addresses":["127.0.0.1","192.0.2.10"]},"password_set":false,"can_change":true,"addresses":[]}`,
		},
		{
			"the workbench address with a further address",
			ControlSettings{Host: "127.0.0.1", Port: 7776, BoundAddr: "127.0.0.1:7776",
				WorkbenchURLs: []string{"http://127.0.0.1:7776/"}, CanChange: true, Addresses: []string{"192.168.1.20"}},
			`{"host":"127.0.0.1","port":7776,"lan":false,"bound_addr":"127.0.0.1:7776","workbench_urls":["http://127.0.0.1:7776/"],"certificate":null,"password_set":false,"can_change":true,"addresses":["192.168.1.20"]}`,
		},
		{
			"the meta",
			Meta{Version: "1.2.3", Commit: "0123456789abcdef", Demo: true, ControlPort: 7776, GatewayPort: 7775, Home: "/home/of/spork", Features: []string{"daemon"},
				NetworkURLs: []string{}, CertificateFingerprint: ""},
			`{"version":"1.2.3","commit":"0123456789abcdef","demo":true,"control_port":7776,"gateway_port":7775,"home":"/home/of/spork","features":["daemon"],"spork_update":null,"network_urls":[],"certificate_fingerprint":""}`,
		},
		{
			"a nonce",
			NonceResponse{Nonce: "abc", LoginURL: "http://127.0.0.1:7776/#" + LoginCodeParameter + "=abc", ExpiresAt: at},
			`{"nonce":"abc","login_url":"http://127.0.0.1:7776/#code=abc","expires_at":"2031-03-04T05:06:07Z"}`,
		},
		{
			"the trade of a login code",
			SessionRequest{Code: "abc"},
			`{"code":"abc"}`,
		},
		{
			"a session",
			SessionResponse{Token: "def", ExpiresAt: at},
			`{"token":"def","expires_at":"2031-03-04T05:06:07Z"}`,
		},
		{
			"a sign-out of one session",
			LogoutRequest{},
			`{"all":false}`,
		},
		{
			"a sign-out of every session",
			LogoutRequest{All: true},
			`{"all":true}`,
		},
		{
			"the gateway settings on every address",
			GatewaySettings{
				Host: "0.0.0.0", Port: 7775, LAN: true, BoundAddr: "0.0.0.0:7775", ClientURLs: []string{"http://127.0.0.1:7775/v1", "http://192.0.2.10:7775/v1"},
				OnDemandEngines: []string{"basalt"}, OnDemandChoices: []GatewayEngine{{ID: "basalt", Name: "Basalt"}},
			},
			`{"host":"0.0.0.0","port":7775,"lan":true,"bound_addr":"0.0.0.0:7775","client_urls":["http://127.0.0.1:7775/v1","http://192.0.2.10:7775/v1"],"on_demand_engines":["basalt"],"on_demand_choices":[{"id":"basalt","name":"Basalt"}]}`,
		},
		{
			"the API keys of the gateway",
			GatewayKeyList{Keys: []GatewayKey{{ID: "a1b2c3d4e5f6", Name: "ci-runner", Scope: GatewayScopeInference, CreatedAt: at}}},
			`{"keys":[{"id":"a1b2c3d4e5f6","name":"ci-runner","scope":"inference","created_at":"2031-03-04T05:06:07Z","last_used_at":null}]}`,
		},
		{
			"a new API key with its value",
			GatewayKeyCreated{Key: GatewayKey{ID: "a1b2c3d4e5f6", Name: "ci-runner", Scope: GatewayScopeInferenceModels, CreatedAt: at, LastUsedAt: &at}, Value: "example-value-not-a-key"},
			`{"key":{"id":"a1b2c3d4e5f6","name":"ci-runner","scope":"inference+models","created_at":"2031-03-04T05:06:07Z","last_used_at":"2031-03-04T05:06:07Z"},"value":"example-value-not-a-key"}`,
		},
		{
			"the model folders",
			ModelFolders{Dir: "/models/main", ExtraDirs: []string{"/models/more"}},
			`{"dir":"/models/main","extra_dirs":["/models/more"]}`,
		},
		{
			"the engines",
			EnginesResponse{Engines: []Engine{{
				ID: "basalt", Name: "Basalt", Formats: []string{"basalt_pack"}, State: EngineStateWorking,
				Folder: "/engines/basalt", Program: "/engines/basalt/bin/basalt", Version: "0.8.0",
				Installations: []EngineInstallation{},
			}}},
			`{"engines":[{"id":"basalt","name":"Basalt","formats":["basalt_pack"],"state":"working",` +
				`"folder":"/engines/basalt","program":"/engines/basalt/bin/basalt","version":"0.8.0","problem":"",` +
				`"installations":[]}]}`,
		},
		{
			"the engine folders",
			EngineFolders{Dirs: []string{"/engines/basalt"}},
			`{"dirs":["/engines/basalt"]}`,
		},
		{
			"the hello event",
			EventEnvelope{Topic: TopicHello, Time: at, Data: EventHello{Version: "1.2.3"}},
			`{"topic":"hello","time":"2031-03-04T05:06:07Z","data":{"version":"1.2.3"}}`,
		},
		{
			"an instance that loads",
			Instance{
				ID: "i-k3v9x2ab", Engine: "fake", EngineName: "Fake engine", EngineVersion: "0.9.0", Model: "demo-mirepoix-9b",
				ModelName: "Mirepoix 9B", ServedName: "mirepoix-9b", State: InstanceLoading, Progress: ptr(0.25),
				Detail: "reading layers", Port: 40100, PID: 4321, StartedAt: at, ReadyTimeoutSeconds: 14, ContextLength: 32768,
				Settings: map[string]any{"load-time": 2.5}, SettingSources: map[string]string{"load-time": SettingSourceRequest}, LeftOut: []LaunchProblem{}, CommandLine: "fake-engine --load-time 2.5",
			},
			`{"id":"i-k3v9x2ab","engine":"fake","engine_name":"Fake engine","engine_version":"0.9.0","model":"demo-mirepoix-9b",` +
				`"model_name":"Mirepoix 9B","served_name":"mirepoix-9b","state":"loading","progress":0.25,` +
				`"detail":"reading layers","port":40100,"pid":4321,"started_at":"2031-03-04T05:06:07Z",` +
				`"ready_at":null,"stopped_at":null,"load_seconds":null,"ready_timeout_seconds":14,` +
				`"context_length":32768,"thinking_switch":false,"reports_prompt_progress":false,"failure":null,"settings":{"load-time":2.5},"setting_sources":{"load-time":"request"},"left_out":[],` +
				`"command_line":"fake-engine --load-time 2.5","last_used_at":null,"stop_reason":"","start_reason":"","in_flight":0,"gpu_memory_bytes":null,"ram_bytes":null}`,
		},
		{
			"an instance whose load failed",
			Instance{
				ID: "i-k3v9x2ab", Engine: "fake", EngineName: "Fake engine", Model: "demo-mirepoix-9b",
				ModelName: "Mirepoix 9B", ServedName: "mirepoix-9b", State: InstanceFailed, Port: 40100, PID: 4321,
				StartedAt: at, StoppedAt: &at, ReadyTimeoutSeconds: 14, ContextLength: 32768,
				Failure:  &InstanceFailure{Class: "out_of_memory", Code: FailureEngineExited, Message: "The engine ended.", LogTail: []string{"out of memory"}},
				Settings: map[string]any{}, SettingSources: map[string]string{}, LeftOut: []LaunchProblem{},
			},
			`{"id":"i-k3v9x2ab","engine":"fake","engine_name":"Fake engine","engine_version":"","model":"demo-mirepoix-9b",` +
				`"model_name":"Mirepoix 9B","served_name":"mirepoix-9b","state":"failed","progress":null,` +
				`"detail":"","port":40100,"pid":4321,"started_at":"2031-03-04T05:06:07Z",` +
				`"ready_at":null,"stopped_at":"2031-03-04T05:06:07Z","load_seconds":null,"ready_timeout_seconds":14,` +
				`"context_length":32768,"thinking_switch":false,"reports_prompt_progress":false,"failure":{"class":"out_of_memory","code":"engine_exited",` +
				`"message":"The engine ended.","log_tail":["out of memory"],"advice":null},"settings":{},"setting_sources":{},"left_out":[],"command_line":"","last_used_at":null,"stop_reason":"","start_reason":"","in_flight":0,"gpu_memory_bytes":null,"ram_bytes":null}`,
		},
		{
			"the models",
			ModelsResponse{Models: []Model{{ID: "demo-mirepoix-9b", Name: "Mirepoix 9B", Engine: "fake", Format: "fake", SizeBytes: 5368709120, ContextLength: 32768, Demo: true, Kind: ModelKindModel}}},
			`{"models":[{"id":"demo-mirepoix-9b","name":"Mirepoix 9B","engine":"fake","format":"fake",` +
				`"size_bytes":5368709120,"context_length":32768,"vision":false,"demo":true,"path":"","kind":"model"}]}`,
		},
		{
			"an empty fleet",
			FleetResponse{Instances: []Instance{}},
			`{"instances":[]}`,
		},
		{
			"a start",
			StartInstanceRequest{Model: "demo-mirepoix-9b", Options: map[string]any{"load-time": 2.5}},
			`{"model":"demo-mirepoix-9b","options":{"load-time":2.5}}`,
		},
		{
			"a start that replaces, with the pin confirmation",
			StartInstanceRequest{Model: "demo-brioche-27b", Options: map[string]any{}, Replace: "i-k3v9x2ab", ReplacePinned: true},
			`{"model":"demo-brioche-27b","options":{},"replace":"i-k3v9x2ab","replace_pinned":true}`,
		},
		{
			"a start that replaces without the pin confirmation",
			StartInstanceRequest{Model: "demo-brioche-27b", Options: map[string]any{}, Replace: "i-k3v9x2ab"},
			`{"model":"demo-brioche-27b","options":{},"replace":"i-k3v9x2ab"}`,
		},
		{
			"a queued instance that replaces a model",
			Instance{
				ID: "i-q7m2c4de", Engine: "fake", EngineName: "Fake engine", Model: "demo-brioche-27b",
				ModelName: "Brioche 27B", ServedName: "brioche-27b", State: InstanceQueued, StartedAt: at,
				Settings: map[string]any{}, SettingSources: map[string]string{}, LeftOut: []LaunchProblem{},
				Replaces: &InstanceReplaces{Instance: "i-k3v9x2ab", Model: "demo-mirepoix-9b", ModelName: "Mirepoix 9B", Unload: ReplaceUnloadNotStarted},
			},
			`{"id":"i-q7m2c4de","engine":"fake","engine_name":"Fake engine","engine_version":"","model":"demo-brioche-27b",` +
				`"model_name":"Brioche 27B","served_name":"brioche-27b","state":"queued","progress":null,` +
				`"detail":"","port":0,"pid":0,"started_at":"2031-03-04T05:06:07Z",` +
				`"ready_at":null,"stopped_at":null,"load_seconds":null,"ready_timeout_seconds":0,` +
				`"context_length":0,"thinking_switch":false,"reports_prompt_progress":false,"failure":null,"settings":{},"setting_sources":{},"left_out":[],` +
				`"command_line":"","last_used_at":null,"stop_reason":"","start_reason":"","in_flight":0,"gpu_memory_bytes":null,"ram_bytes":null,` +
				`"replaces":{"instance":"i-k3v9x2ab","model":"demo-mirepoix-9b","model_name":"Mirepoix 9B","unload":"not_started"}}`,
		},
		{
			"a save of the settings of a model",
			ModelSettingsRequest{Options: map[string]any{"load-time": 2.5}},
			`{"options":{"load-time":2.5}}`,
		},
		{
			"an ignored proposal",
			ProposalRequest{Ignored: true},
			`{"ignored":true}`,
		},
		{
			"the log of an instance",
			InstanceLogResponse{Lines: []string{"level=INFO msg=listening"}},
			`{"lines":["level=INFO msg=listening"]}`,
		},
		{
			"the launch settings of a model",
			ModelSettingsResponse{Model: "demo-mirepoix-9b", Engine: "fake", EngineName: "Fake engine", ContextLength: 32768, ContextKey: "context", ContextDefault: 32768,
				Settings: []Setting{
					{Key: "context", Label: "Context", Help: "The context length.", Type: SettingInt, Group: SettingGroupSimple, Unit: "tokens", Min: ptr(256.0), Max: ptr(1048576.0), Choices: []string{}},
					{Key: "fail", Label: "Fail", Help: "The failure to inject.", Type: SettingChoice, Group: SettingGroupAdvanced, Choices: []string{"none", "load"}, Default: "none"},
				},
				Saved: map[string]any{}, SavedProblems: []LaunchProblem{}, Effective: []EffectiveSetting{{Key: "context", Value: 32768, Source: SettingSourceDefaultContext}},
				Proposal: LaunchProposal{Status: ProposalProposed, Applies: true, Values: []ProposedSetting{{
					Key: "resident-budget-gib", Value: 8, Rule: ProposalRuleResidentBudget30, Note: "FN-46", Verified: true,
					Reason: "A sample reason.", Replaces: nil, ReplacesSource: ReplacesNone,
				}}}},
			`{"model":"demo-mirepoix-9b","engine":"fake","engine_name":"Fake engine","context_length":32768,"context_key":"context","context_default":32768,"settings":[` +
				`{"key":"context","label":"Context","help":"The context length.","type":"int","group":"simple","unit":"tokens","min":256,"max":1048576,"choices":[],"default":null},` +
				`{"key":"fail","label":"Fail","help":"The failure to inject.","type":"choice","group":"advanced","unit":"","min":null,"max":null,"choices":["none","load"],"default":"none"}],"saved":{},"saved_problems":[],"effective":[{"key":"context","value":32768,"source":"default_context"}],` +
				`"proposal":{"status":"proposed","reason":"","ignored":false,"applies":true,"values":[{"key":"resident-budget-gib","value":8,"rule":"basalt-resident-budget-ram30","note":"FN-46","verified":true,"reason":"A sample reason.","replaces":null,"replaces_source":"none"}]}}`,
		},
		{
			"a refused launch setting",
			LaunchProblem{Code: "option_refused", Key: "api-key", Message: "The option is refused."},
			`{"code":"option_refused","key":"api-key","message":"The option is refused."}`,
		},
		{
			"the lagged event",
			EventEnvelope{Topic: TopicLagged, Time: at, Data: EventLagged{Dropped: 6}},
			`{"topic":"lagged","time":"2031-03-04T05:06:07Z","data":{"dropped":6}}`,
		},
		{
			"a chat request",
			ChatRequest{Model: "demo-chat", Messages: []ChatMessage{{Role: "user", Content: "Hello"}}, Stream: true,
				StreamOptions: &ChatStreamOptions{IncludeUsage: true}},
			`{"model":"demo-chat","messages":[{"role":"user","content":"Hello"}],"stream":true,"stream_options":{"include_usage":true}}`,
		},
		{
			"a choice of a Hub repo whose size is not known",
			HubChoice{
				ID: "gguf:heron-7b-Q4_K_M.gguf", Kind: HubChoiceGGUF, Label: "Q4_K_M", Quant: "Q4_K_M", Complete: true,
				Files: []HubFile{{Path: "heron-7b-Q4_K_M.gguf", Role: HubFileWeights}},
			},
			`{"id":"gguf:heron-7b-Q4_K_M.gguf","kind":"gguf","label":"Q4_K_M","quant":"Q4_K_M","size_bytes":null,"complete":true,` +
				`"files":[{"path":"heron-7b-Q4_K_M.gguf","size_bytes":null,"sha256":"","role":"weights"}]}`,
		},
		{
			"a notification change",
			NotificationChange{Change: NotifyChangeRaised, ID: "n-1a2b3c4d", Entry: &NotificationEntry{
				ID: "n-1a2b3c4d", Kind: NotifyKindDownloadFailed, Severity: NotifySeverityProblem,
				Params: map[string]string{"repo": "example/tern-9b"}, CreatedAt: at, Target: NotifyTargetDiscover,
			}},
			`{"change":"raised","id":"n-1a2b3c4d","entry":{"id":"n-1a2b3c4d","kind":"download_failed","severity":"problem","params":{"repo":"example/tern-9b"},"created_at":"2031-03-04T05:06:07Z","read":false,"target":"discover","action":""}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("JSON = %s\nwant   %s", got, tt.want)
			}

			// The JSON reads back into the same value.
			back := reflect.New(reflect.TypeOf(tt.value))
			if err := json.Unmarshal(got, back.Interface()); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			again, err := json.Marshal(back.Elem().Interface())
			if err != nil || string(again) != tt.want {
				t.Errorf("the JSON after a round trip = %s (error %v), want %s", again, err, tt.want)
			}
		})
	}
}

// ptr returns a pointer to a copy of v.
func ptr[T any](v T) *T { return &v }

// The names that a client writes into an address. The workbench and the Go
// client use them, so a change here is a change of the API.
func TestParameterNames(t *testing.T) {
	names := map[string][2]string{
		"the challenge of the ping":       {PingChallengeParameter, "challenge"},
		"the session of the ping":         {PingSessionParameter, "session"},
		"the login code in the fragment":  {LoginCodeParameter, "code"},
		"the name of the app in the ping": {AppName, "spork"},
		"the number of lines of a log":    {InstanceLogLinesParameter, "lines"},
		"the topic of the fleet":          {TopicFleetInstance, "fleet.instance"},
	}
	for what, pair := range names {
		if pair[0] != pair[1] {
			t.Errorf("%s is %q, want %q", what, pair[0], pair[1])
		}
	}
}

// sources parses the Go files of this package, without the tests.
func sources(t *testing.T) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("list the package folder: %v", err)
	}
	var files []*ast.File
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		t.Fatal("the package folder holds no Go file")
	}
	return files
}

// The rules of the package comment hold for every type, also for the types
// that a later change adds: each field is exported and has a JSON name in
// snake_case.
func TestEveryFieldHasASnakeCaseName(t *testing.T) {
	snakeCase := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	structs, fields := 0, 0
	for _, file := range sources(t) {
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			structs++
			for _, field := range st.Fields.List {
				if len(field.Names) == 0 {
					t.Errorf("%s embeds a type: write the fields out, so the wire form is plain to see", spec.Name.Name)
					continue
				}
				for _, name := range field.Names {
					fields++
					where := spec.Name.Name + "." + name.Name
					if !name.IsExported() {
						t.Errorf("%s is not exported, so it is not on the wire", where)
						continue
					}
					if field.Tag == nil {
						t.Errorf("%s has no json tag", where)
						continue
					}
					tag, err := strconv.Unquote(field.Tag.Value)
					if err != nil {
						t.Errorf("%s has a tag that Go cannot read: %v", where, err)
						continue
					}
					jsonName, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ",")
					if !snakeCase.MatchString(jsonName) {
						t.Errorf("%s has the JSON name %q, want a name in snake_case", where, jsonName)
					}
				}
			}
			return true
		})
	}
	// The walk itself can break. It must find at least the first types.
	if structs < 5 || fields < 10 {
		t.Errorf("the test found %d types with %d fields, want the types of the package", structs, fields)
	}
}

// Every Code constant is a code in snake_case, and no two constants share a
// code.
func TestCodesAreSnakeCaseAndUnique(t *testing.T) {
	snakeCase := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	seen := map[string]string{}
	for _, file := range sources(t) {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				value := spec.(*ast.ValueSpec)
				for i, name := range value.Names {
					if !strings.HasPrefix(name.Name, "Code") {
						continue
					}
					if i >= len(value.Values) {
						t.Errorf("%s has no value of its own", name.Name)
						continue
					}
					lit, ok := value.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						t.Errorf("%s is not a string", name.Name)
						continue
					}
					code, err := strconv.Unquote(lit.Value)
					if err != nil || !snakeCase.MatchString(code) {
						t.Errorf("%s = %s, want a code in snake_case", name.Name, lit.Value)
					}
					if other, taken := seen[code]; taken {
						t.Errorf("%s and %s are the same code %q", name.Name, other, code)
					}
					seen[code] = name.Name
				}
			}
		}
	}
	// The walk itself can break. It must find at least the first codes.
	if len(seen) < 5 {
		t.Errorf("the test found %d codes, want the codes of the package", len(seen))
	}
}
