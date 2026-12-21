package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCheckRequestAcceptsAValidRequest(t *testing.T) {
	req := validRequest(t)
	if err := CheckRequest(newStub(), req); err != nil {
		t.Fatalf("CheckRequest refused a valid request: %v", err)
	}

	// The loopback address of version six passes as well.
	req.Host = "::1"
	if err := CheckRequest(newStub(), req); err != nil {
		t.Errorf("host ::1: %v", err)
	}

	// A switch can be off when Spork knows what to write for it.
	req.Options["mmap"] = Bool(false)
	req.Options["flash-attn"] = Bool(false)
	if err := CheckRequest(newStub(), req); err != nil {
		t.Errorf("switches that can be turned off: %v", err)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		if !IsLoopbackHost(host) {
			t.Errorf("IsLoopbackHost(%q) = false", host)
		}
	}
	// Every other spelling is refused, also when it means loopback: the text
	// goes to an engine as it is.
	for _, host := range []string{
		"", "localhost", "0.0.0.0", "::", "192.0.2.7", "2001:db8::7",
		"127.0.0.2", "127.1", "127.0.0.01", "127.0.0.1 ", " 127.0.0.1", "127.0.0.1:80",
		"::ffff:127.0.0.1", "::ffff:7f00:1", "0:0:0:0:0:0:0:1", "::0001", "[::1]", "::1%lo", "::1%1",
	} {
		if IsLoopbackHost(host) {
			t.Errorf("IsLoopbackHost(%q) = true", host)
		}
	}
}

func TestCheckRequestRefusals(t *testing.T) {
	tests := []struct {
		name   string
		change func(req *LaunchRequest)
		code   Code
		key    string
	}{
		{"installation of another engine", func(r *LaunchRequest) { r.Installation.Engine = LlamaCpp }, CodeRequestInvalid, "installation"},
		{"installation without a program", func(r *LaunchRequest) { r.Installation.Executable = "" }, CodeRequestInvalid, "installation"},
		{"program by a relative path", func(r *LaunchRequest) { r.Installation.Executable = "stub-server" }, CodeRequestInvalid, "installation"},

		{"format the engine cannot serve", func(r *LaunchRequest) { r.Model.Format = FormatSafetensors }, CodeFormatUnsupported, "model"},
		{"no served name", func(r *LaunchRequest) { r.Model.Name = "" }, CodeRequestInvalid, "model"},
		{"served name with a blank", func(r *LaunchRequest) { r.Model.Name = "mirepoix 9b" }, CodeRequestInvalid, "model"},
		{"served name that reads as an option", func(r *LaunchRequest) { r.Model.Name = "--port" }, CodeRequestInvalid, "model"},
		{"served name with a line feed", func(r *LaunchRequest) { r.Model.Name = "a\nb" }, CodeRequestInvalid, "model"},
		{"model by a relative path", func(r *LaunchRequest) { r.Model.Path = "models/x.gguf" }, CodeRequestInvalid, "model"},
		{"model path that reads as an option", func(r *LaunchRequest) { r.Model.Path = "--config" }, CodeRequestInvalid, "model"},
		{"further file by a relative path", func(r *LaunchRequest) {
			r.Model.Extra = []ModelFile{{Role: RoleProjector, Path: "projector.gguf"}}
		}, CodeRequestInvalid, "model"},

		{"every interface", func(r *LaunchRequest) { r.Host = "0.0.0.0" }, CodeRequestInvalid, "host"},
		{"every interface, version six", func(r *LaunchRequest) { r.Host = "::" }, CodeRequestInvalid, "host"},
		{"address of the network", func(r *LaunchRequest) { r.Host = "192.0.2.7" }, CodeRequestInvalid, "host"},
		{"host name", func(r *LaunchRequest) { r.Host = "localhost" }, CodeRequestInvalid, "host"},
		{"no host", func(r *LaunchRequest) { r.Host = "" }, CodeRequestInvalid, "host"},
		{"host with a port", func(r *LaunchRequest) { r.Host = "127.0.0.1:80" }, CodeRequestInvalid, "host"},
		{"host with a zone", func(r *LaunchRequest) { r.Host = "::1%lo" }, CodeRequestInvalid, "host"},
		{"version four inside version six", func(r *LaunchRequest) { r.Host = "::ffff:127.0.0.1" }, CodeRequestInvalid, "host"},
		{"another address of the loopback net", func(r *LaunchRequest) { r.Host = "127.0.0.2" }, CodeRequestInvalid, "host"},
		{"long spelling of the loopback address", func(r *LaunchRequest) { r.Host = "0:0:0:0:0:0:0:1" }, CodeRequestInvalid, "host"},
		{"port zero", func(r *LaunchRequest) { r.Port = 0 }, CodeRequestInvalid, "port"},
		{"negative port", func(r *LaunchRequest) { r.Port = -1 }, CodeRequestInvalid, "port"},
		{"port above the range", func(r *LaunchRequest) { r.Port = 65536 }, CodeRequestInvalid, "port"},

		{"no key", func(r *LaunchRequest) { r.Key = Secret{} }, CodeRequestInvalid, "key"},
		{"short key", func(r *LaunchRequest) { r.Key = NewSecret("short") }, CodeRequestInvalid, "key"},
		{"key with a blank", func(r *LaunchRequest) { r.Key = NewSecret("a key with blanks in it") }, CodeRequestInvalid, "key"},
		{"key with a line feed", func(r *LaunchRequest) { r.Key = NewSecret(testKey + "\n") }, CodeRequestInvalid, "key"},
		{"key with a quote", func(r *LaunchRequest) { r.Key = NewSecret(testKey + `"`) }, CodeRequestInvalid, "key"},
		{"masked key", func(r *LaunchRequest) { r.Key = NewSecret(Mask) }, CodeRequestInvalid, "key"},

		{"no instance folder", func(r *LaunchRequest) { r.InstanceDir = "" }, CodeRequestInvalid, "instance_dir"},
		{"instance folder by a relative path", func(r *LaunchRequest) { r.InstanceDir = "instance" }, CodeRequestInvalid, "instance_dir"},

		{"managed option", func(r *LaunchRequest) { r.Options["port"] = Int(9) }, CodeOptionManaged, "port"},
		{"refused option", func(r *LaunchRequest) { r.Options["config"] = String("x") }, CodeOptionRefused, "config"},
		{"option the build does not have", func(r *LaunchRequest) { r.Options["mlock"] = Bool(true) }, CodeOptionUnknown, "mlock"},
		{"option name with unsafe characters", func(r *LaunchRequest) { r.Options["ctx size"] = Int(1) }, CodeOptionKeyInvalid, "ctx size"},
		{"option value that reads as an option", func(r *LaunchRequest) { r.Options["alias"] = String("--port") }, CodeOptionValueInvalid, "alias"},
		{"option value of the wrong type", func(r *LaunchRequest) { r.Options["ctx-size"] = String("big") }, CodeOptionValueInvalid, "ctx-size"},
		{"option value below its limit", func(r *LaunchRequest) { r.Options["ctx-size"] = Int(1) }, CodeOptionValueInvalid, "ctx-size"},
		{"false for a switch that cannot be turned off", func(r *LaunchRequest) { r.Options["warmup"] = Bool(false) }, CodeOptionValueInvalid, "warmup"},
		{"false for a switch that is not a setting", func(r *LaunchRequest) { r.Options["jinja"] = Bool(false) }, CodeOptionValueInvalid, "jinja"},
		{"switch with the option that turns it off", func(r *LaunchRequest) {
			r.Options["mmap"] = Bool(true)
			r.Options["no-mmap"] = Bool(true)
		}, CodeOptionValueInvalid, "mmap"},

		{"variable with a bad name", func(r *LaunchRequest) { r.Env["A=B"] = "x" }, CodeEnvInvalid, "A=B"},
		{"variable with a bad value", func(r *LaunchRequest) { r.Env["STUB_LOG"] = "a\x00b" }, CodeEnvInvalid, "STUB_LOG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest(t)
			tt.change(&req)
			err := CheckRequest(newStub(), req)
			all := Errors(err)
			if len(all) != 1 {
				t.Fatalf("got %d errors, want 1: %v", len(all), err)
			}
			if all[0].Code != tt.code || all[0].Key != tt.key {
				t.Errorf("error = %q for %q (%v), want %q for %q", all[0].Code, all[0].Key, err, tt.code, tt.key)
			}
			if strings.Contains(err.Error(), testKey) {
				t.Error("the message holds the key")
			}
		})
	}
}

func TestCheckRequestReportsEveryProblem(t *testing.T) {
	req := validRequest(t)
	req.Host = "0.0.0.0"
	req.Port = 0
	req.Options["port"] = Int(9)
	req.Options["config"] = String("x")
	req.Env["BAD NAME"] = "x"
	err := CheckRequest(newStub(), req)
	for _, code := range []Code{CodeRequestInvalid, CodeOptionManaged, CodeOptionRefused, CodeEnvInvalid} {
		if !HasCode(err, code) {
			t.Errorf("the error does not hold the code %q: %v", code, err)
		}
	}
	if len(Errors(err)) != 5 {
		t.Errorf("got %d errors, want 5: %v", len(Errors(err)), err)
	}
}

// A masked secret stands for a key that is not here. The message says so,
// because "the key is too short" would send the reader the wrong way.
func TestCheckRequestSaysThatAKeyIsMasked(t *testing.T) {
	req := validRequest(t)
	saved, err := json.Marshal(struct {
		Key Secret `json:"key"`
	}{req.Key})
	if err != nil {
		t.Fatal(err)
	}
	var loaded struct {
		Key Secret `json:"key"`
	}
	if err := json.Unmarshal(saved, &loaded); err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]Secret{"the mask": NewSecret(Mask), "a key that was saved and loaded": loaded.Key} {
		req.Key = key
		err := CheckRequest(newStub(), req)
		if CodeOf(err) != CodeRequestInvalid || !strings.Contains(err.Error(), "masked") {
			t.Errorf("%s: %v, want the code %q and a message that names the masked key", name, err, CodeRequestInvalid)
		}
	}
}

func TestCheckRequestMessageDoesNotRepeatAShortKey(t *testing.T) {
	req := validRequest(t)
	req.Key = NewSecret("hunter2")
	err := CheckRequest(newStub(), req)
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the message for a refused key repeats the key: %v", err)
	}
}

func TestLaunchRequestPrintsNoKeyAndNoEnvironment(t *testing.T) {
	req := validRequest(t)
	leaks := func(out string) bool {
		return strings.Contains(out, testKey) || strings.Contains(out, "must-not-leak")
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		if out := fmt.Sprintf(verb, req); leaks(out) {
			t.Errorf("%s prints the key or the base environment: %s", verb, out)
		}
		if out := fmt.Sprintf(verb, &req); leaks(out) {
			t.Errorf("%s of a pointer prints the key or the base environment: %s", verb, out)
		}
	}
	if !strings.Contains(req.String(), "mirepoix-9b") || !strings.Contains(req.String(), "127.0.0.1:49152") {
		t.Errorf("String() = %q, want the model and the address", req.String())
	}

	for name, handler := range map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var buf bytes.Buffer
		slog.New(handler(&buf)).Info("plan", "request", req)
		if leaks(buf.String()) {
			t.Errorf("the %s log holds the key or the base environment: %s", name, buf.String())
		}
		if !strings.Contains(buf.String(), "mirepoix-9b") {
			t.Errorf("the %s log does not name the model: %s", name, buf.String())
		}
	}

	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if leaks(string(data)) {
		t.Errorf("the JSON holds the key or the base environment: %s", data)
	}
}

func TestCheckPlanAcceptsAValidPlan(t *testing.T) {
	req := validRequest(t)
	if err := CheckPlan(req, validPlan(t, req)); err != nil {
		t.Fatalf("CheckPlan refused a valid plan: %v", err)
	}

	// The key may travel in the environment instead.
	plan := validPlan(t, req)
	plan.Files = nil
	plan.KeyDelivery = KeyByEnv
	plan.Env = append(plan.Env, "STUB_KEY="+testKey)
	managed := []string{"--host", req.Host, "--port", "49152"}
	plan.Args = Args([]string{"serve"}, req.Options, newStub().schema, managed)
	plan.ManagedArgs = len(managed)
	if err := CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan refused a plan with the key in the environment: %v", err)
	}

	// An engine may take the listener as one argument.
	plan.Args = []string{"serve", "--listen", "127.0.0.1:49152"}
	plan.ManagedArgs = 2
	if err := CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan refused a plan with the listener in one argument: %v", err)
	}
}

func TestCheckPlanRefusals(t *testing.T) {
	tests := []struct {
		name   string
		change func(req LaunchRequest, p *LaunchPlan)
		key    string
	}{
		{"no program", func(_ LaunchRequest, p *LaunchPlan) { p.Executable = "" }, "executable"},
		{"program by a relative path", func(_ LaunchRequest, p *LaunchPlan) { p.Executable = "stub-server" }, "executable"},
		{"no working directory", func(_ LaunchRequest, p *LaunchPlan) { p.Dir = "" }, "dir"},

		{"managed count above the arguments", func(_ LaunchRequest, p *LaunchPlan) { p.ManagedArgs = len(p.Args) + 1 }, "managed_args"},
		{"negative managed count", func(_ LaunchRequest, p *LaunchPlan) { p.ManagedArgs = -1 }, "managed_args"},
		{"no managed arguments", func(_ LaunchRequest, p *LaunchPlan) { p.ManagedArgs = 0 }, "args"},
		{"option after the listener", func(_ LaunchRequest, p *LaunchPlan) {
			// The host and the port come first, so an option could follow
			// them. The count of managed arguments covers the last two only.
			p.Args = []string{"serve", "--host", "127.0.0.1", "--port", "49152", "--threads", "8"}
			p.ManagedArgs = 2
		}, "args"},
		{"another port", func(_ LaunchRequest, p *LaunchPlan) { p.Args[len(p.Args)-1] = "49153" }, "args"},
		{"another host", func(_ LaunchRequest, p *LaunchPlan) { p.Args[len(p.Args)-3] = "0.0.0.0" }, "args"},

		{"key as an argument", func(_ LaunchRequest, p *LaunchPlan) {
			p.Args = append([]string{"--api-key", testKey}, p.Args...)
		}, "args"},
		{"key inside an argument", func(_ LaunchRequest, p *LaunchPlan) {
			p.Args = append([]string{"--api-key=" + testKey}, p.Args...)
		}, "args"},
		{"another secret as an argument", func(_ LaunchRequest, p *LaunchPlan) {
			p.Secrets = append(p.Secrets, NewSecret("another-secret-0123456789"))
			p.Args = append([]string{"--token", "another-secret-0123456789"}, p.Args...)
		}, "args"},
		{"key in the working directory", func(_ LaunchRequest, p *LaunchPlan) { p.Dir = filepath.Join(p.Dir, testKey) }, "args"},
		{"key not listed as a secret", func(_ LaunchRequest, p *LaunchPlan) { p.Secrets = nil }, "secrets"},

		{"no key delivery", func(_ LaunchRequest, p *LaunchPlan) { p.KeyDelivery = "" }, "key_delivery"},
		{"unknown key delivery", func(_ LaunchRequest, p *LaunchPlan) { p.KeyDelivery = "argument" }, "key_delivery"},
		{"file delivery without the file", func(_ LaunchRequest, p *LaunchPlan) { p.Files = nil }, "key_delivery"},
		{"file delivery and the environment", func(_ LaunchRequest, p *LaunchPlan) {
			p.Env = append(p.Env, "STUB_KEY="+testKey)
		}, "key_delivery"},
		{"environment delivery without the variable", func(_ LaunchRequest, p *LaunchPlan) {
			p.Files = nil
			p.KeyDelivery = KeyByEnv
		}, "key_delivery"},
		{"environment delivery and a file", func(_ LaunchRequest, p *LaunchPlan) {
			p.KeyDelivery = KeyByEnv
			p.Env = append(p.Env, "STUB_KEY="+testKey)
		}, "key_delivery"},
		{"environment delivery with the mask in the variable", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = nil
			p.KeyDelivery = KeyByEnv
			p.Env = append(p.Env, "STUB_KEY="+r.Key.String())
		}, "key_delivery"},
		{"file delivery with the mask in the file", func(r LaunchRequest, p *LaunchPlan) {
			p.Files[0] = PlanFile{Path: p.Files[0].Path, Content: fmt.Sprint(r.Key), Mode: 0o600}
		}, "key_delivery"},

		{"entry of the environment with no name", func(_ LaunchRequest, p *LaunchPlan) { p.Env = append(p.Env, "=value") }, "env"},
		{"entry of the environment with no value", func(_ LaunchRequest, p *LaunchPlan) { p.Env = append(p.Env, "NAME") }, "env"},
		{"entry of the environment with a NUL", func(_ LaunchRequest, p *LaunchPlan) { p.Env = append(p.Env, "A=b\x00C=d") }, "env"},
		{"variable set twice", func(_ LaunchRequest, p *LaunchPlan) { p.Env = append(p.Env, "path=/evil") }, "env"},

		{"file outside the instance folder", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: filepath.Join(r.InstanceDir, "..", "other.txt"), Content: "x", Mode: 0o600})
		}, "files"},
		{"file by a relative path", func(_ LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: "config.yaml", Content: "x", Mode: 0o600})
		}, "files"},
		{"the instance folder as a file", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: r.InstanceDir, Content: "x", Mode: 0o600})
		}, "files"},
		{"file with no text", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: filepath.Join(r.InstanceDir, "empty.txt"), Mode: 0o600})
		}, "files"},
		{"key file with no key", func(_ LaunchRequest, p *LaunchPlan) { p.Files[0].Secret = Secret{} }, "files"},
		{"key file with a masked secret", func(_ LaunchRequest, p *LaunchPlan) { p.Files[0].Secret = NewSecret(Mask) }, "files"},
		{"key file with a secret that is the mask and a line end", func(_ LaunchRequest, p *LaunchPlan) {
			p.Files[0].Secret = NewSecret(Mask + "\n")
		}, "files"},
		{"masked secret in the list of secrets", func(_ LaunchRequest, p *LaunchPlan) {
			p.Secrets = append(p.Secrets, NewSecret(Mask))
		}, "secrets"},
		{"file that is not the key file with the mask as its whole text", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: filepath.Join(r.InstanceDir, "token"), Content: Mask + "\n", Mode: 0o600})
		}, "files"},
		{"file written twice", func(_ LaunchRequest, p *LaunchPlan) { p.Files = append(p.Files, p.Files[0]) }, "files"},
		{"key file that others may read", func(_ LaunchRequest, p *LaunchPlan) { p.Files[0].Mode = 0o644 }, "files"},
		{"key file that the group may read", func(_ LaunchRequest, p *LaunchPlan) { p.Files[0].Mode = 0o640 }, "files"},
		{"mode that is not a permission", func(_ LaunchRequest, p *LaunchPlan) { p.Files[0].Mode = os.ModeSymlink | 0o600 }, "files"},
		{"key in the plain content of a file", func(_ LaunchRequest, p *LaunchPlan) {
			p.Files[0] = PlanFile{Path: p.Files[0].Path, Content: testKey, Mode: 0o600}
		}, "files"},
		{"key inside the plain content of a file", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: filepath.Join(r.InstanceDir, "config.yaml"), Content: "api_key: " + testKey + "\n", Mode: 0o600})
		}, "files"},
		{"another secret in the plain content of a file", func(r LaunchRequest, p *LaunchPlan) {
			p.Secrets = append(p.Secrets, NewSecret("another-secret-0123456789"))
			p.Files = append(p.Files, PlanFile{Path: filepath.Join(r.InstanceDir, "config.yaml"), Content: "token: another-secret-0123456789\n", Mode: 0o600})
		}, "files"},
		{"file with a plain content and a secret content", func(_ LaunchRequest, p *LaunchPlan) { p.Files[0].Content = "threads: 8\n" }, "files"},
		{"secret file that is not the key file and that others may read", func(r LaunchRequest, p *LaunchPlan) {
			p.Files = append(p.Files, PlanFile{Path: filepath.Join(r.InstanceDir, "token"), Secret: NewSecret("a-token-0123456789"), Mode: 0o644})
		}, "files"},

		{"no readiness timeout", func(_ LaunchRequest, p *LaunchPlan) { p.ReadyTimeout = 0 }, "ready_timeout"},
		{"negative grace time", func(_ LaunchRequest, p *LaunchPlan) { p.Stop.Grace = -time.Second }, "stop"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest(t)
			plan := validPlan(t, req)
			tt.change(req, &plan)
			err := CheckPlan(req, plan)
			if err == nil {
				t.Fatal("CheckPlan accepted the plan")
			}
			found := false
			for _, e := range Errors(err) {
				if e.Code != CodePlanInvalid {
					t.Errorf("code = %q, want %q", e.Code, CodePlanInvalid)
				}
				found = found || e.Key == tt.key
			}
			if !found {
				t.Errorf("no error names %q: %v", tt.key, err)
			}
			if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "another-secret") {
				t.Errorf("the message holds a secret: %v", err)
			}
		})
	}
}

// A request can hold a masked key: one that was built from what a plan or a
// log shows. It can also hold no key. CheckPlan says so, with the code of a
// request, as CheckRequest does. It does not say that the key of the plan is
// missing as well, because it cannot know.
func TestCheckPlanSaysThatTheRequestHoldsNoKey(t *testing.T) {
	req := validRequest(t)
	masked, none := req, req
	masked.Key = NewSecret(Mask)
	none.Key = Secret{}
	requests := map[string]struct {
		req  LaunchRequest
		want string
	}{
		"a masked key": {masked, "masked"},
		"no key":       {none, "no engine key"},
	}
	for name, plan := range map[string]LaunchPlan{"file": validPlan(t, req), "environment": validPlanByEnv(t, req)} {
		if err := CheckPlan(req, plan); err != nil {
			t.Fatalf("%s: the plan of the test is not valid: %v", name, err)
		}
		for what, tt := range requests {
			err := CheckPlan(tt.req, plan)
			all := Errors(err)
			if len(all) != 1 || all[0].Code != CodeRequestInvalid || all[0].Key != "key" || !strings.Contains(all[0].Message, tt.want) {
				t.Errorf("%s, %s: %v, want one error with the code %q and a message with %q", name, what, err, CodeRequestInvalid, tt.want)
			}
			if err != nil && strings.Contains(err.Error(), testKey) {
				t.Errorf("%s, %s: the message holds the key", name, what)
			}
			// CheckRequest gives the same code for the same request.
			if err := CheckRequest(newStub(), tt.req); !HasCode(err, CodeRequestInvalid) {
				t.Errorf("%s: CheckRequest gave %v, want the code %q", what, err, CodeRequestInvalid)
			}
		}
	}
}

// The mask in the place of the key has two causes: the plan is a masked
// copy, or the adapter wrote the print of the secret. The message names the
// mask, so that the reader does not look for a missing variable or file. It
// states what CheckPlan sees, and does not claim one of the two causes.
func TestCheckPlanSaysThatTheMaskIsInThePlaceOfTheKey(t *testing.T) {
	req := validRequest(t)
	byEnv := validPlanByEnv(t, req)
	for i, entry := range byEnv.Env {
		if strings.HasPrefix(entry, "STUB_API_KEY=") {
			byEnv.Env[i] = fmt.Sprintf("STUB_API_KEY=%s", req.Key)
		}
	}
	// The adapter forgot the variable of the key, and another variable
	// holds the mask for a reason of its own.
	forgotten := validPlanByEnv(t, req)
	forgotten.Env = slices.DeleteFunc(forgotten.Env, func(entry string) bool { return strings.HasPrefix(entry, "STUB_API_KEY=") })
	forgotten.Env = append(forgotten.Env, "STUB_BANNER="+Mask)
	byFile := validPlan(t, req)
	byFile.Files[0] = PlanFile{Path: byFile.Files[0].Path, Content: fmt.Sprint(req.Key), Mode: 0o600}
	longer := validPlan(t, req)
	longer.Files[0] = PlanFile{Path: longer.Files[0].Path, Content: "api_key: " + fmt.Sprint(req.Key) + "\n", Mode: 0o600}

	tests := map[string]struct {
		plan LaunchPlan
		keys []string // the keys of the errors, in their order
		want string
	}{
		"environment":                    {byEnv, []string{"key_delivery"}, "no variable holds the key, and a variable holds the mask"},
		"environment, forgotten key":     {forgotten, []string{"key_delivery"}, "no variable holds the key, and a variable holds the mask"},
		"file with the mask alone":       {byFile, []string{"key_delivery", "files"}, "no file holds the key, and a file holds the mask"},
		"file with the mask in its text": {longer, []string{"key_delivery"}, "no file holds the key, and a file holds the mask"},
	}
	for name, tt := range tests {
		err := CheckPlan(req, tt.plan)
		if err == nil {
			t.Errorf("%s: CheckPlan accepted the plan", name)
			continue
		}
		var keys []string
		for _, e := range Errors(err) {
			keys = append(keys, e.Key)
			if e.Code != CodePlanInvalid {
				t.Errorf("%s: code = %q, want %q", name, e.Code, CodePlanInvalid)
			}
		}
		if !slices.Equal(keys, tt.keys) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want errors at %q and a message with %q", name, err, tt.keys, tt.want)
		}
	}
	if err := CheckPlan(req, byFile); err == nil || !strings.Contains(err.Error(), "file 1 holds the mask as its whole text") {
		t.Errorf("a key file with the mask as its whole text: %v, want a message that names the file", err)
	}

	// A text with the mask beside the key is no problem: only the missing
	// key is one.
	plan := validPlanByEnv(t, req)
	plan.Env = append(plan.Env, "STUB_BANNER="+Mask)
	if err := CheckPlan(req, plan); err != nil {
		t.Errorf("a plan with the key and with another variable that holds the mask: %v", err)
	}
	withConfig := validPlan(t, req)
	withConfig.Files = append(withConfig.Files, PlanFile{Path: filepath.Join(req.InstanceDir, "config.yaml"), Content: "banner: \"" + Mask + "\"\n", Mode: 0o644})
	if err := CheckPlan(req, withConfig); err != nil {
		t.Errorf("a plan with the key and with a config file that holds the mask in a longer text: %v", err)
	}
}

func TestCheckPlanAllowsWhatIsHarmless(t *testing.T) {
	// A config file with no secret may be readable by others.
	req := validRequest(t)
	plan := validPlan(t, req)
	plan.Files = append(plan.Files, PlanFile{Path: filepath.Join(req.InstanceDir, "config.yaml"), Content: "threads: 8\n", Mode: 0o644})
	if err := CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan refused a config file with no secret: %v", err)
	}
	// A stop with no grace time ends the tree at once. That is allowed.
	plan.Stop = StopRule{}
	if err := CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan refused a stop rule with no grace time: %v", err)
	}
	// A second file with a secret is allowed. Its text need not be a secret
	// of the plan, because a secret file never shows its text.
	plan.Files = append(plan.Files, PlanFile{Path: filepath.Join(req.InstanceDir, "token"), Secret: NewSecret("a-token-0123456789"), Mode: 0o600})
	if err := CheckPlan(req, plan); err != nil {
		t.Errorf("CheckPlan refused a second file with a secret: %v", err)
	}
}

func TestLaunchPlanPrintsNoSecret(t *testing.T) {
	req := validRequest(t)
	plans := map[string]LaunchPlan{"key in a file": validPlan(t, req)}
	byEnv := validPlan(t, req)
	byEnv.Files = nil
	byEnv.KeyDelivery = KeyByEnv
	byEnv.Env = append(byEnv.Env, "STUB_KEY="+testKey)
	plans["key in the environment"] = byEnv
	// A defective plan must not print its key either.
	broken := validPlan(t, req)
	broken.Args = append(broken.Args, "--api-key", testKey)
	plans["key in an argument"] = broken

	for name, plan := range plans {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			if out := fmt.Sprintf(verb, plan); strings.Contains(out, testKey) {
				t.Errorf("%s: %s prints the key: %s", name, verb, out)
			}
			if out := fmt.Sprintf(verb, &plan); strings.Contains(out, testKey) {
				t.Errorf("%s: %s of a pointer prints the key: %s", name, verb, out)
			}
			wrapped := struct{ Plan LaunchPlan }{plan}
			if out := fmt.Sprintf(verb, wrapped); strings.Contains(out, testKey) {
				t.Errorf("%s: %s of a struct with the plan prints the key: %s", name, verb, out)
			}
		}

		for kind, handler := range map[string]func(*bytes.Buffer) slog.Handler{
			"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
			"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		} {
			var buf bytes.Buffer
			slog.New(handler(&buf)).Info("start", "plan", plan, "pointer", &plan)
			if strings.Contains(buf.String(), testKey) {
				t.Errorf("%s: the %s log holds the key: %s", name, kind, buf.String())
			}
			if !strings.Contains(buf.String(), "stub-server") {
				t.Errorf("%s: the %s log does not show the command: %s", name, kind, buf.String())
			}
		}

		data, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), testKey) {
			t.Errorf("%s: the JSON holds the key: %s", name, data)
		}
		var back struct {
			Executable  string   `json:"executable"`
			Args        []string `json:"args"`
			ManagedArgs int      `json:"managed_args"`
			Env         []string `json:"env"`
			KeyDelivery string   `json:"key_delivery"`
			Stop        struct {
				Grace time.Duration `json:"grace"`
			} `json:"stop"`
		}
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatal(err)
		}
		if back.Executable != plan.Executable || len(back.Args) != len(plan.Args) || back.ManagedArgs != plan.ManagedArgs ||
			len(back.Env) != len(plan.Env) || back.KeyDelivery != string(plan.KeyDelivery) || back.Stop.Grace != 5*time.Second {
			t.Errorf("%s: the JSON lost a field: %s", name, data)
		}
		if strings.Contains(string(data), `"secrets"`) || strings.Contains(string(data), `"Secrets"`) {
			t.Errorf("%s: the JSON has a field for the secrets: %s", name, data)
		}
	}
}

// What reads back from the JSON of a plan is the masked copy: the same start
// for a reader, with no key in it.
func TestAStoredPlanReadsBackAsItsMaskedCopy(t *testing.T) {
	req := validRequest(t)
	for name, plan := range map[string]LaunchPlan{"file": validPlan(t, req), "environment": validPlanByEnv(t, req)} {
		if err := CheckPlan(req, plan); err != nil {
			t.Fatalf("%s: the plan of the test is not valid: %v", name, err)
		}
		data, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		var back LaunchPlan
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatalf("%s: the stored plan does not read back: %v\n%s", name, err, data)
		}
		want := MaskSecrets(plan)
		if !reflect.DeepEqual(back, want) {
			t.Errorf("%s: the stored plan reads back as\n%#v\nwant the masked copy\n%#v", name, fields(back), fields(want))
		}
		if !back.IsMasked() || !want.IsMasked() || plan.IsMasked() {
			t.Errorf("%s: IsMasked() = %t for the plan that was read back, %t for the masked copy and %t for the plan itself, want true, true and false",
				name, back.IsMasked(), want.IsMasked(), plan.IsMasked())
		}
		if back.Stop != plan.Stop || back.ReadyTimeout != plan.ReadyTimeout || back.ManagedArgs != plan.ManagedArgs {
			t.Errorf("%s: the stored plan lost its stop rule, its timeout or its managed arguments", name)
		}
		// The key is in no part of what was read back. A secret of it is
		// masked: it reveals nothing, and never the mask as if that were a key.
		all := fmt.Sprintf("%q %q %q", back.Args, back.Env, back.Dir)
		for _, f := range back.Files {
			all += " " + f.Path + " " + f.Content + " " + f.Secret.Reveal()
			if !f.Secret.IsMasked() || f.Secret.Reveal() != "" {
				t.Errorf("%s: the secret of the file %s is not masked after it was read back", name, filepath.Base(f.Path))
			}
		}
		if strings.Contains(all, testKey) {
			t.Errorf("%s: the plan that was read back holds the key", name)
		}

		// Writing it again gives the same JSON: the round trip is stable,
		// and the JSON does not say whether a plan is a masked copy.
		for what, p := range map[string]LaunchPlan{"the plan that was read back": back, "the masked copy": want} {
			again, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(again) != string(data) {
				t.Errorf("%s: the JSON of %s is\n%s\nwant the JSON of the plan itself\n%s", name, what, again, data)
			}
		}
	}
}

// passed returns its argument, so a test can pass a plan by value.
func passed(p LaunchPlan) LaunchPlan { return p }

// A masked copy of a plan knows what it is, so it refuses to start by
// itself. WriteFiles refuses it, also when it has no file to write, and
// CheckPlan refuses it before every other check. The plan with the key in
// the environment is the one that matters most: its masked copy has no file,
// and a variable of it holds the mask in the place of the key.
func TestAMaskedCopyOfAPlanRefusesToStart(t *testing.T) {
	builders := map[string]func(*testing.T, LaunchRequest) LaunchPlan{"file": validPlan, "environment": validPlanByEnv}
	for name, build := range builders {
		req := validRequest(t)
		plan := build(t, req)
		data, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		var decoded LaunchPlan
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("%s: the plan does not read back: %v\n%s", name, err, data)
		}
		masked := MaskSecrets(plan)
		if name == "environment" && (len(decoded.Files) != 0 || len(masked.Files) != 0 || !slices.Contains(decoded.Env, "STUB_API_KEY="+Mask)) {
			t.Fatalf("%s: the masked copy has a file, or no variable of it holds the mask: the test would not show what it must", name)
		}

		// A masked copy with every field of the plan itself written into
		// it. The mark does not depend on what the fields hold.
		filled := MaskSecrets(plan)
		filled.Executable, filled.Args, filled.Env, filled.Dir = plan.Executable, plan.Args, plan.Env, plan.Dir
		filled.Files, filled.Secrets = plan.Files, plan.Secrets

		// A copy of the value is a masked copy too, however it is made.
		assigned := masked
		inStruct := struct{ Plan LaunchPlan }{masked}
		inList := []LaunchPlan{decoded}
		inMap := map[string]LaunchPlan{"plan": decoded}
		pointer := &masked

		copies := map[string]LaunchPlan{
			"the plan that was read back":               decoded,
			"the result of MaskSecrets":                 masked,
			"a masked copy that was masked again":       MaskSecrets(decoded),
			"a masked copy with the fields of the plan": filled,
			"a copy by assignment":                      assigned,
			"a copy in a field of a struct":             inStruct.Plan,
			"a copy in a list":                          inList[0],
			"a copy in a map":                           inMap["plan"],
			"a copy as an argument and a result":        passed(masked),
			"a copy through a pointer":                  *pointer,
		}
		for what, c := range copies {
			if !c.IsMasked() {
				t.Errorf("%s, %s: IsMasked() = false, want true", name, what)
			}
			for check, err := range map[string]error{"WriteFiles": c.WriteFiles(req.InstanceDir), "CheckPlan": CheckPlan(req, c)} {
				all := Errors(err)
				if len(all) != 1 || all[0].Code != CodePlanInvalid || !strings.Contains(all[0].Message, "the plan is a masked copy") {
					t.Errorf("%s, %s: %s gave %v, want one error with the code %q that names the masked copy", name, what, check, err, CodePlanInvalid)
				}
				if err != nil && strings.Contains(err.Error(), testKey) {
					t.Errorf("%s, %s: the message of %s holds the key", name, what, check)
				}
			}
			if _, statErr := os.Stat(req.InstanceDir); statErr == nil {
				t.Fatalf("%s, %s: WriteFiles wrote into the instance folder for a masked copy", name, what)
			}
		}

		// The plan itself is no masked copy, also after copies of it were
		// masked. It passes both checks.
		if plan.IsMasked() || passed(plan).IsMasked() {
			t.Errorf("%s: IsMasked() = true for the plan itself", name)
		}
		if err := CheckPlan(req, plan); err != nil {
			t.Errorf("%s: CheckPlan refused the plan itself: %v", name, err)
		}
		if err := plan.WriteFiles(req.InstanceDir); err != nil {
			t.Errorf("%s: WriteFiles refused the plan itself: %v", name, err)
		}
	}
}

// Every way to read a plan from JSON gives a masked copy. The copy holds
// what the JSON holds, and nothing of what the target held before.
func TestAPlanFromJSONIsAMaskedCopy(t *testing.T) {
	req := validRequest(t)
	data, err := json.Marshal(validPlanByEnv(t, req))
	if err != nil {
		t.Fatal(err)
	}
	one := string(data)

	var holder struct {
		Plan    LaunchPlan            `json:"plan"`
		Pointer *LaunchPlan           `json:"pointer"`
		List    []LaunchPlan          `json:"list"`
		Map     map[string]LaunchPlan `json:"map"`
	}
	text := `{"plan":` + one + `,"pointer":` + one + `,"list":[` + one + `,{}],"map":{"plan":` + one + `}}`
	if err := json.Unmarshal([]byte(text), &holder); err != nil {
		t.Fatalf("the JSON does not read back: %v\n%s", err, text)
	}
	var streamed, empty LaunchPlan
	if err := json.NewDecoder(strings.NewReader(one)).Decode(&streamed); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{}`), &empty); err != nil {
		t.Fatal(err)
	}
	if holder.Pointer == nil || len(holder.List) != 2 {
		t.Fatalf("the JSON read back with no pointer or with %d plans in the list, want 2", len(holder.List))
	}
	plans := map[string]LaunchPlan{
		"a field":                   holder.Plan,
		"a pointer":                 *holder.Pointer,
		"an entry of a list":        holder.List[0],
		"an empty entry of a list":  holder.List[1],
		"a value of a map":          holder.Map["plan"],
		"a plan from a decoder":     streamed,
		"a plan from an empty JSON": empty,
	}
	for name, p := range plans {
		if !p.IsMasked() {
			t.Errorf("%s: IsMasked() = false after the plan was read from JSON", name)
		}
		if err := p.WriteFiles(req.InstanceDir); CodeOf(err) != CodePlanInvalid {
			t.Errorf("%s: WriteFiles gave %v, want the code %q", name, err, CodePlanInvalid)
		}
		if err := CheckPlan(req, p); CodeOf(err) != CodePlanInvalid {
			t.Errorf("%s: CheckPlan gave %v, want the code %q", name, err, CodePlanInvalid)
		}
	}

	// A plan that is read over another plan holds nothing of the other
	// one: no file with its key and no secret.
	over := validPlan(t, req)
	if err := json.Unmarshal([]byte(`{"args":["serve"],"ready_timeout":1000}`), &over); err != nil {
		t.Fatal(err)
	}
	want := LaunchPlan{Args: []string{"serve"}, ReadyTimeout: 1000, masked: true}
	if !reflect.DeepEqual(over, want) {
		t.Errorf("a plan that was read over another plan is\n%#v\nwant only what the JSON holds\n%#v", fields(over), fields(want))
	}

	// A null changes nothing, as for every other type: the plan stays the
	// plan that was built.
	kept := validPlan(t, req)
	if err := json.Unmarshal([]byte(`null`), &kept); err != nil {
		t.Fatalf("a null: %v", err)
	}
	var withNull struct {
		Plan LaunchPlan `json:"plan"`
	}
	withNull.Plan = validPlan(t, req)
	if err := json.Unmarshal([]byte(`{"plan":null}`), &withNull); err != nil {
		t.Fatalf("a null in a field: %v", err)
	}
	for name, p := range map[string]LaunchPlan{"a null": kept, "a null in a field": withNull.Plan} {
		if p.IsMasked() || !reflect.DeepEqual(p, validPlan(t, req)) {
			t.Errorf("%s changed the plan", name)
		}
	}

	// A JSON that cannot be read changes nothing. The error says what was
	// read and does not repeat a key.
	bad := map[string]string{
		"a list in the place of a plan":         `[]`,
		"a text in the place of the arguments":  `{"args":"serve"}`,
		"a key in the place of a masked secret": `{"args":["serve"],"files":[{"path":"engine.key","secret":"` + testKey + `"}]}`,
	}
	for name, text := range bad {
		target := validPlan(t, req)
		err := json.Unmarshal([]byte(text), &target)
		if err == nil {
			t.Errorf("%s: the JSON reads as a plan", name)
			continue
		}
		if !strings.Contains(err.Error(), "read a launch plan") || strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: the error is %q, want one that names the launch plan and holds no key", name, err)
		}
		if target.IsMasked() || !reflect.DeepEqual(target, validPlan(t, req)) {
			t.Errorf("%s: the refused JSON changed the plan", name)
		}
	}
}

// fields is a plan with none of its methods, so a test can print the fields
// of a plan that holds no secret.
type fields LaunchPlan

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	f, err := KeyFile(dir, NewSecret(testKey))
	if err != nil {
		t.Fatalf("KeyFile: %v", err)
	}
	if f.Path != filepath.Join(dir, KeyFileName) {
		t.Errorf("path = %q, want the key file in the instance folder", f.Path)
	}
	// The file holds the key and nothing else: an engine may read the whole
	// file as the key. The key is the secret content, never the plain one.
	if f.Secret.Reveal() != testKey || f.text() != testKey {
		t.Error("the secret content is not exactly the key")
	}
	if f.Content != "" {
		t.Error("the key file has a plain content")
	}
	if f.Mode != 0o600 {
		t.Errorf("mode = %o, want 600", f.Mode)
	}
}

// A key file with no key in it would start an engine with no key.
func TestKeyFileRefusesASecretThatHoldsNoKey(t *testing.T) {
	dir := t.TempDir()
	masked := MaskSecrets(LaunchPlan{Files: []PlanFile{{Path: filepath.Join(dir, KeyFileName), Secret: NewSecret(testKey), Mode: 0o600}}})
	tests := map[string]struct {
		key  Secret
		want string
	}{
		"no key":                           {Secret{}, "no engine key"},
		"an empty key":                     {NewSecret(""), "no engine key"},
		"the mask":                         {NewSecret(Mask), "masked"},
		"the secret of a masked copy":      {masked.Files[0].Secret, "masked"},
		"a masked secret, printed as text": {NewSecret(NewSecret(testKey).String()), "masked"},
		// A text that is not a plain token. An engine that drops the line
		// end would read the first one as the mask.
		"the mask and a line end": {NewSecret(Mask + "\n"), "must have"},
		"a key and a line end":    {NewSecret(testKey + "\n"), "must have"},
		"a key with a blank":      {NewSecret("a key with blanks in it"), "must have"},
		"a short key":             {NewSecret("short"), "must have"},
	}
	for name, tt := range tests {
		f, err := KeyFile(dir, tt.key)
		all := Errors(err)
		if len(all) != 1 || all[0].Code != CodeRequestInvalid || all[0].Key != "key" || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want the code %q for the key and a message with %q", name, err, CodeRequestInvalid, tt.want)
		}
		if text := tt.key.Reveal(); err != nil && text != "" && strings.Contains(err.Error(), strings.TrimSpace(text)) {
			t.Errorf("%s: the message repeats the key", name)
		}
		if f != (PlanFile{}) {
			t.Errorf("%s: KeyFile refused the key and returned a file as well", name)
		}
	}
}

// CheckRequest, CheckPlan and KeyFile apply one test to the key. An adapter
// that calls KeyFile alone gets the refusal that CheckRequest would give.
func TestTheKeyHasOneTest(t *testing.T) {
	keys := map[string]struct {
		key Secret
		ok  bool
	}{
		"a key":                   {NewSecret(testKey), true},
		"a key of every kind":     {NewSecret("Az09-._~+/=Az09-._~+/="), true},
		"no key":                  {Secret{}, false},
		"the mask":                {NewSecret(Mask), false},
		"the mask and a line end": {NewSecret(Mask + "\n"), false},
		"the mask twice":          {NewSecret(Mask + Mask), false},
		"a key and a line end":    {NewSecret(testKey + "\n"), false},
		"a key and a blank":       {NewSecret(testKey + " "), false},
		"a key with a tab":        {NewSecret("a-key\twith-a-tab-in-it"), false},
		"a key with an asterisk":  {NewSecret("a-key-with-*-in-it-0123"), false},
		"a short key":             {NewSecret("short"), false},
		"a long key":              {NewSecret(strings.Repeat("k", maxKeyLen+1)), false},
	}
	forKey := func(err error) string {
		for _, e := range Errors(err) {
			if e.Code == CodeRequestInvalid && e.Key == "key" {
				return e.Message
			}
		}
		return ""
	}
	for name, tt := range keys {
		good := validRequest(t)
		plan := validPlanByEnv(t, good)
		req := good
		req.Key = tt.key

		_, err := KeyFile(req.InstanceDir, tt.key)
		fromFile := forKey(err)
		fromRequest := forKey(CheckRequest(newStub(), req))
		fromPlan := forKey(CheckPlan(req, plan))
		if (fromFile == "") != tt.ok {
			t.Errorf("%s: KeyFile gave %q, want an error: %t", name, fromFile, !tt.ok)
		}
		if fromRequest != fromFile || fromPlan != fromFile {
			t.Errorf("%s: the three checks do not agree:\nKeyFile:      %q\nCheckRequest: %q\nCheckPlan:    %q", name, fromFile, fromRequest, fromPlan)
		}
		if text := strings.TrimSpace(tt.key.Reveal()); text != "" && strings.Contains(fromFile, text) {
			t.Errorf("%s: the message repeats the key", name)
		}
	}
}

func TestWriteFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "instance")
	keyFile, err := KeyFile(dir, NewSecret(testKey))
	if err != nil {
		t.Fatalf("KeyFile: %v", err)
	}
	config := PlanFile{Path: filepath.Join(dir, "conf", "engine.yaml"), Content: "threads: 8\n", Mode: 0o644}
	noMode := PlanFile{Path: filepath.Join(dir, "plain.txt"), Content: "x"}
	plan := LaunchPlan{Files: []PlanFile{keyFile, config, noMode}}

	// A file from an earlier start, with wider permissions and other content.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile.Path, []byte("an older key and more text"), 0o666); err != nil {
		t.Fatal(err)
	}

	if err := plan.WriteFiles(dir); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}
	for _, f := range plan.Files {
		got, err := os.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != f.text() {
			t.Errorf("%s holds %d bytes, want exactly the %d bytes of the plan", filepath.Base(f.Path), len(got), len(f.text()))
		}
	}
	if runtime.GOOS != "windows" {
		// Windows has no permission bits. There the folder protects the file.
		for path, want := range map[string]os.FileMode{keyFile.Path: 0o600, config.Path: 0o644, noMode.Path: 0o600} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != want {
				t.Errorf("%s has the mode %o, want %o", filepath.Base(path), info.Mode().Perm(), want)
			}
		}
	}

	// No temporary file stays behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("a temporary file stayed behind: %s", e.Name())
		}
	}

	// Writing again replaces the files.
	plan.Files[1].Content = "threads: 4\n"
	if err := plan.WriteFiles(dir); err != nil {
		t.Fatalf("WriteFiles a second time: %v", err)
	}
	if got, _ := os.ReadFile(config.Path); string(got) != "threads: 4\n" {
		t.Errorf("the second write did not replace the file: %q", got)
	}
}

func TestWriteFilesRefusesAFileOutsideTheInstanceFolder(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "instance")
	outside := filepath.Join(root, "outside.txt")
	tests := map[string]string{
		"a sibling":          outside,
		"a path with dots":   filepath.Join(dir, "..", "outside.txt"),
		"a relative path":    "outside.txt",
		"the folder itself":  dir,
		"a folder alongside": dir + "-other" + string(filepath.Separator) + "x.txt",
	}
	for name, path := range tests {
		t.Run(name, func(t *testing.T) {
			inside := PlanFile{Path: filepath.Join(dir, "inside.txt"), Content: "x", Mode: 0o600}
			plan := LaunchPlan{Files: []PlanFile{inside, {Path: path, Secret: NewSecret(testKey), Mode: 0o600}}}
			err := plan.WriteFiles(dir)
			if CodeOf(err) != CodePlanInvalid {
				t.Fatalf("code = %q (%v), want %q", CodeOf(err), err, CodePlanInvalid)
			}
			// Nothing is written when one file is refused.
			if _, statErr := os.Stat(inside.Path); statErr == nil {
				t.Error("a file was written although the plan was refused")
			}
			if _, statErr := os.Stat(outside); statErr == nil {
				t.Error("the file outside the instance folder was written")
			}
		})
	}
	if err := (LaunchPlan{}).WriteFiles(dir); err != nil {
		t.Errorf("a plan with no files gave %v", err)
	}
	if err := (LaunchPlan{Files: []PlanFile{{Path: filepath.Join(dir, "x"), Content: "x", Mode: 0o600}}}).WriteFiles("relative"); CodeOf(err) != CodePlanInvalid {
		t.Errorf("a relative instance folder: code = %q, want %q", CodeOf(err), CodePlanInvalid)
	}

	// A file with two contents is refused, and nothing is written.
	both := PlanFile{Path: filepath.Join(dir, "both.txt"), Content: "plain", Secret: NewSecret(testKey), Mode: 0o600}
	first := PlanFile{Path: filepath.Join(dir, "first.txt"), Content: "x", Mode: 0o600}
	err := (LaunchPlan{Files: []PlanFile{first, both}}).WriteFiles(dir)
	if CodeOf(err) != CodePlanInvalid || strings.Contains(err.Error(), testKey) {
		t.Errorf("a file with two contents: %v, want the code %q and no key", err, CodePlanInvalid)
	}
	for _, f := range []PlanFile{first, both} {
		if _, statErr := os.Stat(f.Path); statErr == nil {
			t.Errorf("%s was written although the plan was refused", filepath.Base(f.Path))
		}
	}
}

// A file with a secret that holds no key is refused, and nothing is written:
// the engine would start with the mask as its key, or with no key at all.
func TestWriteFilesRefusesAFileWithNoKey(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "instance")
	keyPath := filepath.Join(dir, KeyFileName)
	first := PlanFile{Path: filepath.Join(dir, "first.yaml"), Content: "threads: 8\n", Mode: 0o600}
	original := LaunchPlan{
		Files:   []PlanFile{first, {Path: keyPath, Secret: NewSecret(testKey), Mode: 0o600}},
		Secrets: []Secret{NewSecret(testKey)},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	var stored LaunchPlan
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("the plan does not read back: %v\n%s", err, data)
	}

	tests := map[string]struct {
		plan LaunchPlan
		want string
	}{
		"a plan that was read back from JSON": {stored, "the plan is a masked copy"},
		"a masked copy":                       {MaskSecrets(original), "the plan is a masked copy"},
		"a key file with the mask":            {LaunchPlan{Files: []PlanFile{first, {Path: keyPath, Secret: NewSecret(Mask), Mode: 0o600}}}, "masked"},
		"a key file with no key":              {LaunchPlan{Files: []PlanFile{first, {Path: keyPath, Mode: 0o600}}}, "no text"},
		"a masked secret and a plain content": {LaunchPlan{Files: []PlanFile{first, {Path: keyPath, Content: "x", Secret: NewSecret(Mask), Mode: 0o600}}}, "masked"},
		// The print of a secret, or the masked copy of a plan that holds its
		// key as a plain content.
		"the mask as the whole plain text": {LaunchPlan{Files: []PlanFile{first, {Path: keyPath, Content: Mask, Mode: 0o600}}}, "the mask as its whole text"},
		"the mask and a line end":          {LaunchPlan{Files: []PlanFile{first, {Path: keyPath, Content: Mask + "\n", Mode: 0o600}}}, "the mask as its whole text"},
		// A secret that was built from the print of a secret and a line end.
		// It is not masked, and an engine that drops the line end would read
		// the mask.
		"a secret that is the mask and a line end": {LaunchPlan{Files: []PlanFile{first, {Path: keyPath, Secret: NewSecret(Mask + "\n"), Mode: 0o600}}}, "the mask as its whole text"},
		"the masked copy of a plain key": {
			MaskSecrets(LaunchPlan{
				Files:   []PlanFile{first, {Path: keyPath, Content: testKey + "\n", Mode: 0o600}},
				Secrets: []Secret{NewSecret(testKey)},
			}),
			"the plan is a masked copy",
		},
	}
	for name, tt := range tests {
		err := tt.plan.WriteFiles(dir)
		if CodeOf(err) != CodePlanInvalid || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want the code %q and a message with %q", name, err, CodePlanInvalid, tt.want)
		}
		// Nothing is written, also not the good file in front of the bad one.
		if _, statErr := os.Stat(dir); statErr == nil {
			t.Errorf("%s: WriteFiles wrote although it refused the plan", name)
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}
	}

	// The plan itself can be written, and its key file holds the key.
	if err := original.WriteFiles(dir); err != nil {
		t.Fatalf("WriteFiles of the plan itself: %v", err)
	}
	if got, err := os.ReadFile(keyPath); err != nil || string(got) != testKey {
		t.Errorf("the key file does not hold exactly the key after the plan itself was written (%v)", err)
	}

	// A longer text that holds the mask is no key, and it is written.
	banner := PlanFile{Path: filepath.Join(dir, "config.yaml"), Content: "banner: \"" + Mask + "\"\n", Mode: 0o644}
	if err := (LaunchPlan{Files: []PlanFile{banner}}).WriteFiles(dir); err != nil {
		t.Errorf("a file with the mask inside a longer text: %v", err)
	}
}

// showings returns a value in every way that code shows one by accident: the
// verbs of fmt, an error that wraps it, both handlers of slog, and JSON.
func showings(t *testing.T, value any) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		out["the verb "+verb] = fmt.Sprintf(verb, value)
	}
	out["Sprint"] = fmt.Sprint(value)
	out["an error"] = fmt.Errorf("write %v", value).Error()
	for kind, handler := range map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var buf bytes.Buffer
		slog.New(handler(&buf)).Info("start", slog.Any("value", value))
		out["the "+kind+" log"] = buf.String()
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	out["JSON"] = string(data)
	return out
}

func TestThePartsOfAPlanPrintNoSecret(t *testing.T) {
	req := validRequest(t)
	plan := validPlan(t, req)
	config := PlanFile{Path: filepath.Join(req.InstanceDir, "config.yaml"), Content: "threads: 8\n", Mode: 0o644}
	plan.Files = append(plan.Files, config)
	keyFile := plan.Files[0]

	parts := map[string]any{
		"the files":               plan.Files,
		"the key file":            keyFile,
		"a pointer to a key file": &keyFile,
		"the files in a struct":   struct{ Files []PlanFile }{plan.Files},
		"the secrets":             plan.Secrets,
		"the masked files":        MaskSecrets(plan).Files,
	}
	for name, part := range parts {
		for how, text := range showings(t, part) {
			if strings.Contains(text, testKey) || strings.Contains(text, fmt.Sprintf("%x", testKey)) {
				t.Errorf("%s with %s show the key: %s", name, how, text)
			}
		}
	}

	// A file still says where it is, and a plain content still shows.
	for how, text := range showings(t, plan.Files) {
		if how == "the verb %x" || how == "the verb %d" {
			continue
		}
		if !strings.Contains(text, KeyFileName) || !strings.Contains(text, "threads: 8") {
			t.Errorf("the files with %s lost the path or the plain content: %s", how, text)
		}
	}

	data, err := json.Marshal(plan.Files)
	if err != nil {
		t.Fatal(err)
	}
	var back []map[string]any
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || back[0]["secret"] != Mask || back[1]["content"] != "threads: 8\n" {
		t.Errorf("the JSON of the files = %s, want the mask for the key file and the text for the config file", data)
	}
	if _, has := back[0]["content"]; has {
		t.Errorf("the JSON of the key file has a plain content: %s", data)
	}
	if _, has := back[1]["secret"]; has {
		t.Errorf("the JSON of a file with no secret has a secret content: %s", data)
	}
}

func TestStopRuleJSON(t *testing.T) {
	data, err := json.Marshal(StopRule{Grace: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	// The rule stays an object, so that a field can be added to it.
	if string(data) != `{"grace":5000000000}` {
		t.Errorf("JSON = %s", data)
	}
}

func TestCheckPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		ok   bool
	}{
		{"absolute folder", "/models/a", true},
		{"drive folder", `C:\models\a`, true},
		{"drive folder with slashes", "C:/models/a", true},
		{"relative", "models/a", false},
		{"drive relative", "C:models", false},
		{"empty", "", false},
		{"dot dot", "/models/../a", false},
		{"dot dot first", `..\a`, false},
		{"not clean", "/models//a", false},
		{"trailing slash", "/models/a/", false},
		{"device prefix", `\\?\C:\models`, false},
		{"network share", `\\server\share\a`, false},
		{"device namespace", `\\.\COM1`, false},
		{"alternate data stream", `/models/a:stream`, false},
		{"device name", "/models/CON", false},
		{"device name with extension", "/models/nul.txt", false},
		{"numbered device name", "/models/com1", false},
		{"console input device", "/models/CONIN$", false},
		{"console output device with extension", "/models/conout$.txt", false},
		{"COM with a superscript digit", "/models/COM¹", false},
		{"LPT with a superscript digit", "/models/lpt³", false},
		{"drive root with a slash", "C:/", true},
		{"drive root with a backslash", `D:\`, true},
		{"drive letter alone", "C:", false},
		{"root", "/", true},
		{"part ends in a dot", "/models/a.", false},
		{"part ends in a space", "/models/a ", false},
		{"control character", "/models/a\x01", false},
		{"too long", "/" + strings.Repeat("a", maxPathBytes), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckPath(tt.path)
			if tt.ok && err != nil {
				t.Errorf("CheckPath(%q) = %v, want a plain path", tt.path, err)
			}
			if !tt.ok && err == nil {
				t.Errorf("CheckPath(%q) accepted a path that must be refused", tt.path)
			}
		})
	}
}

func TestPathWithin(t *testing.T) {
	folders := []string{"/models/a", "/library/b"}
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"equal to a folder", "/models/a", true},
		{"inside a folder", "/models/a/x/y", true},
		{"inside the other folder", "/library/b/z", true},
		{"sibling with a shared prefix", "/models/ab/x", false},
		{"parent of a folder", "/models", false},
		{"outside", "/etc/passwd", false},
		{"refused text", "/models/a/../../etc", false},
		{"no folders", "/models/a", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := folders
			if tt.name == "no folders" {
				f = nil
			}
			if got := PathWithin(tt.path, f); got != tt.want {
				t.Errorf("PathWithin(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
	// Case counts on Windows only: a name in another case is the same file
	// there, and another file on every other system.
	if got, want := PathWithin("/MODELS/A/x", []string{"/models/a"}), runtime.GOOS == "windows"; got != want {
		t.Errorf("PathWithin in another case = %v, want %v on %s", got, want, runtime.GOOS)
	}
	if got, want := PathWithin(`c:\models\a\x`, []string{`C:\models\a`}), runtime.GOOS == "windows"; got != want {
		t.Errorf("PathWithin with a drive letter in another case = %v, want %v on %s", got, want, runtime.GOOS)
	}
}

func TestPathWithinParts(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		folders []string
		want    bool
	}{
		{"backslashes read as slashes", `\models\a\x`, []string{"/models/a"}, true},
		{"backslash folder", `D:\library\b\z`, []string{`D:\library\b`}, true},
		{"drive root holds the drive", "C:/x/y", []string{"C:/"}, true},
		{"drive root with a backslash", `D:\x`, []string{`D:\`}, true},
		{"slash root holds every absolute path", "/x/y", []string{"/"}, true},
		{"drive root is not another drive", "D:/x", []string{"C:/"}, false},
		{"Kelvin sign is not k", "/models/\u212a/x", []string{"/models/k"}, false},
		{"empty list", "/models/a", []string{}, false},
		{"relative folder", "/models/a", []string{"models/a"}, false},
		{"unclean folder with a trailing slash", "/models/a/x", []string{"/models/a/"}, false},
		{"unclean folder with a dot dot", "/models/a/x", []string{"/models/../models/a"}, false},
		{"a bad folder does not hide a good one", "/models/a/x", []string{"models/a", "/models/a"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PathWithin(tt.path, tt.folders); got != tt.want {
				t.Errorf("PathWithin(%q, %q) = %v, want %v", tt.path, tt.folders, got, tt.want)
			}
		})
	}
}

// TestWriteFilesSecretIsPrivateWhateverTheMode writes a secret file that
// the plan gives mode 0o644, in a folder that is open to others. On
// systems with modes the file is 0o600, and its text is the key.
func TestWriteFilesSecretIsPrivateWhateverTheMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "instance")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	key, err := KeyFile(dir, NewSecret(testKey))
	if err != nil {
		t.Fatalf("KeyFile: %v", err)
	}
	key.Mode = 0o644
	if err := (LaunchPlan{Files: []PlanFile{key}}).WriteFiles(dir); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}
	data, err := os.ReadFile(key.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != testKey {
		t.Error("the key file does not hold the key")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(key.Path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("key file mode = %o, want 600", got)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the folder holds %d entries, want only the key file", len(entries))
	}
}
