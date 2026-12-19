package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

// holder keeps a secret the way the types of this package do.
type holder struct {
	Name string
	Key  Secret
}

func TestSecretNeverPrints(t *testing.T) {
	s := NewSecret(testKey)
	if s.Reveal() != testKey {
		t.Fatal("Reveal must return the text")
	}
	if s.IsZero() || !(Secret{}).IsZero() || !NewSecret("").IsZero() {
		t.Error("IsZero must be true for the empty secret only")
	}
	if s.String() != Mask || (Secret{}).String() != "" {
		t.Errorf("String() = %q and %q, want the mask and an empty string", s.String(), Secret{}.String())
	}

	values := map[string]any{
		"secret":            s,
		"pointer":           &s,
		"struct":            holder{Name: "x", Key: s},
		"pointer to struct": &holder{Name: "x", Key: s},
		"list":              []Secret{s},
		"map":               map[string]Secret{"key": s},
		"endpoint":          Endpoint{BaseURL: "http://127.0.0.1:1", Key: s},
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T"}
	for name, value := range values {
		for _, verb := range verbs {
			if out := fmt.Sprintf(verb, value); strings.Contains(out, testKey) {
				t.Errorf("%s with %s prints the secret: %s", name, verb, out)
			}
		}
		if out := fmt.Sprint(value); strings.Contains(out, testKey) {
			t.Errorf("%s with Sprint prints the secret", name)
		}
	}
	// The hex form of the text must not print either.
	if out := fmt.Sprintf("%x", s); strings.Contains(out, fmt.Sprintf("%x", testKey)) {
		t.Error("the hex verb prints the secret as hex")
	}
}

func TestSecretStaysOutOfLogsAndJSON(t *testing.T) {
	s := NewSecret(testKey)
	for name, handler := range map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var buf bytes.Buffer
		log := slog.New(handler(&buf))
		log.Info("start", "key", s, "holder", holder{Key: s}, "pointer", &holder{Key: s},
			slog.Group("nested", slog.Any("key", s)), "endpoint", Endpoint{Key: s})
		if strings.Contains(buf.String(), testKey) {
			t.Errorf("the %s log holds the secret: %s", name, buf.String())
		}
		if !strings.Contains(buf.String(), Mask) {
			t.Errorf("the %s log does not show the mask: %s", name, buf.String())
		}
	}

	data, err := json.Marshal(map[string]any{"key": s, "holder": holder{Key: s}, "list": []Secret{s}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), testKey) {
		t.Errorf("the JSON holds the secret: %s", data)
	}
	data, err = json.Marshal(Endpoint{BaseURL: "http://127.0.0.1:1", Key: s})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"base_url":"http://127.0.0.1:1"}` {
		t.Errorf("the JSON of an endpoint = %s, want the address only", data)
	}
}

// A masked secret stands for a secret whose text is not here. It must never
// read as a key: the mask is a text that is printed in the source code.
func TestAMaskedSecretRevealsNothing(t *testing.T) {
	masked := NewSecret(Mask)
	if !masked.IsMasked() || masked.IsZero() {
		t.Error("the mask must give a masked secret, and a masked secret is not the zero secret")
	}
	if got := masked.Reveal(); got != "" {
		t.Errorf("a masked secret reveals %q, want nothing", got)
	}
	// It prints as a secret that holds a text does.
	if got := fmt.Sprintf("%v %s %q %d", masked, masked, masked, masked); masked.String() != Mask || got != Mask+" "+Mask+" "+Mask+" "+Mask {
		t.Errorf("a masked secret prints as %q, want the mask for every verb", got)
	}
	if got := fmt.Sprintf("%+v", holder{Name: "x", Key: masked}); got != "{Name:x Key:"+Mask+"}" {
		t.Errorf("a struct with a masked secret prints as %q", got)
	}
	data, err := json.Marshal(masked)
	if err != nil || string(data) != `"`+Mask+`"` {
		t.Errorf("the JSON of a masked secret = %s (%v), want the mask", data, err)
	}
	if masked != NewSecret(Mask) {
		t.Error("two masked secrets must compare as equal")
	}

	for name, s := range map[string]Secret{"the zero secret": {}, "an empty text": NewSecret(""), "a key": NewSecret(testKey)} {
		if s.IsMasked() {
			t.Errorf("%s is masked", name)
		}
	}

	// The print of a secret never becomes a key again.
	again := NewSecret(NewSecret(testKey).String())
	if !again.IsMasked() || again.Reveal() != "" {
		t.Error("the print of a secret, wrapped again, must be a masked secret")
	}
	if same := NewSecret(fmt.Sprint(Secret{})); !same.IsZero() {
		t.Error("the print of the zero secret, wrapped again, must be the zero secret")
	}
}

// stored is a value that is saved with a secret in it.
type stored struct {
	Name string `json:"name"`
	Key  Secret `json:"key,omitzero"`
}

// A value that is saved with a secret and loaded again must not hold the mask
// as its key. It holds a masked secret, which reveals nothing and says so.
func TestASavedSecretLoadsAsAMaskedSecret(t *testing.T) {
	data, err := json.Marshal(stored{Name: "x", Key: NewSecret(testKey)})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"name":"x","key":"`+Mask+`"}` {
		t.Fatalf("the JSON = %s, want the mask in the place of the key", data)
	}
	var back stored
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("the JSON %s does not read back: %v", data, err)
	}
	if back.Name != "x" {
		t.Errorf("the name read back as %q", back.Name)
	}
	if !back.Key.IsMasked() || back.Key.IsZero() {
		t.Errorf("the JSON %s reads back with a secret that is not masked", data)
	}
	if got := back.Key.Reveal(); got != "" {
		t.Errorf("a secret that was saved and loaded reveals %q, want nothing: the mask is not a key", got)
	}
	if back.Key.String() != Mask {
		t.Errorf("a secret that was saved and loaded prints as %q, want the mask", back.Key.String())
	}

	// The state does not wear off: saving and loading again gives the same.
	again, err := json.Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Errorf("the second JSON = %s, want %s", again, data)
	}
	var third stored
	if err := json.Unmarshal(again, &third); err != nil {
		t.Fatal(err)
	}
	if third != back {
		t.Error("a masked secret that was saved and loaded is another value")
	}

	// A list and a map of secrets load in the same way.
	type many struct {
		List []Secret          `json:"list"`
		Map  map[string]Secret `json:"map"`
	}
	data, err = json.Marshal(many{List: []Secret{NewSecret(testKey), {}}, Map: map[string]Secret{"key": NewSecret(testKey)}})
	if err != nil {
		t.Fatal(err)
	}
	var loaded many
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatalf("the JSON %s does not read back: %v", data, err)
	}
	if len(loaded.List) != 2 || !loaded.List[0].IsMasked() || !loaded.List[1].IsZero() || !loaded.Map["key"].IsMasked() {
		t.Errorf("the JSON %s reads back as %+v", data, loaded)
	}
	if loaded.List[0].Reveal() != "" || loaded.Map["key"].Reveal() != "" {
		t.Error("a secret of a list or a map reveals a text after it was saved and loaded")
	}

	// No secret stays no secret, with and without the field in the JSON.
	for _, text := range []string{`{"name":"x"}`, `{"name":"x","key":""}`, `{"name":"x","key":null}`} {
		var none stored
		if err := json.Unmarshal([]byte(text), &none); err != nil {
			t.Fatalf("%s does not read back: %v", text, err)
		}
		if !none.Key.IsZero() || none.Key.IsMasked() {
			t.Errorf("%s reads back with a secret", text)
		}
	}
	plain, err := json.Marshal(holder{Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	var none holder
	if err := json.Unmarshal(plain, &none); err != nil {
		t.Fatalf("a value with no secret, saved as %s, does not read back: %v", plain, err)
	}
	if !none.Key.IsZero() {
		t.Errorf("%s reads back with a secret", plain)
	}
}

// No key is read from a stored text as a side effect of reading something
// else. Only the mask and the empty text read back.
func TestSecretIsNotReadFromAStoredText(t *testing.T) {
	texts := map[string]string{
		"a key":                      testKey,
		"a short text":               "x",
		"a blank":                    " ",
		"the mask and a blank":       Mask + " ",
		"a blank and the mask":       " " + Mask,
		"the mask twice":             Mask + Mask,
		"a shorter row of asterisks": Mask[1:],
		"a longer row of asterisks":  Mask + "*",
		"the mask and a line feed":   Mask + "\n",
		"the word null":              "null",
		"a key that holds the mask":  "key-" + Mask + "-0123456789",
	}
	for name, text := range texts {
		for state, before := range map[string]Secret{"zero": {}, "masked": NewSecret(Mask), "with a text": NewSecret("the-secret-that-was-there-0123")} {
			s := before
			err := s.UnmarshalText([]byte(text))
			if err == nil {
				t.Errorf("%s: UnmarshalText accepted the text for a secret that was %s", name, state)
			}
			if s != before {
				t.Errorf("%s: a refused text changed the secret that was %s", name, state)
			}
			// The text may be a key, so the message must not repeat it.
			if err != nil && len(text) > 1 && strings.Contains(err.Error(), text) {
				t.Errorf("%s: the message repeats the text: %v", name, err)
			}
		}
	}

	// The two texts that read back replace what was there.
	s := NewSecret("the-secret-that-was-there-0123")
	if err := s.UnmarshalText([]byte(Mask)); err != nil || !s.IsMasked() || s.Reveal() != "" {
		t.Errorf("the mask did not read back as a masked secret (%v)", err)
	}
	s = NewSecret("the-secret-that-was-there-0123")
	if err := s.UnmarshalText(nil); err != nil || !s.IsZero() {
		t.Errorf("the empty text did not read back as the zero secret (%v)", err)
	}

	// Through JSON, the error reaches the caller, and the key is not in it.
	for name, text := range map[string]string{
		"a key in a field":       `{"name":"x","key":"` + testKey + `"}`,
		"a key in a list":        `{"list":["` + testKey + `"]}`,
		"a key in a map":         `{"map":{"key":"` + testKey + `"}}`,
		"a key in a nested plan": `{"plan":{"files":[{"path":"/inst/engine.key","secret":"` + testKey + `"}]}}`,
	} {
		var got struct {
			Name string            `json:"name"`
			Key  Secret            `json:"key"`
			List []Secret          `json:"list"`
			Map  map[string]Secret `json:"map"`
			Plan LaunchPlan        `json:"plan"`
		}
		err := json.Unmarshal([]byte(text), &got)
		if err == nil {
			t.Errorf("%s: the JSON reads back", name)
			continue
		}
		if strings.Contains(err.Error(), testKey) {
			t.Errorf("%s: the error repeats the key", name)
		}
		revealed := got.Key.Reveal()
		for _, s := range got.List {
			revealed += s.Reveal()
		}
		for _, s := range got.Map {
			revealed += s.Reveal()
		}
		for _, f := range got.Plan.Files {
			revealed += f.Secret.Reveal() + f.Content
		}
		if revealed != "" {
			t.Errorf("%s: a secret was read from the JSON although it was refused", name)
		}
	}
}

func TestMaskSecrets(t *testing.T) {
	const other = "another-secret-0123456789"
	plan := LaunchPlan{
		Executable: "/opt/stub/server",
		Args:       []string{"serve", "--note", "before " + testKey + " after", "--port", "1"},
		Env:        []string{"STUB_KEY=" + testKey, "PATH=/bin", "STUB_OTHER=" + other},
		Dir:        "/opt/stub",
		Files: []PlanFile{
			{Path: "/inst/engine.key", Secret: NewSecret(testKey), Mode: 0o600},
			{Path: "/inst/config.yaml", Content: "threads: 8\n", Mode: 0o600},
			// A defective plan with a secret in a plain content is masked too.
			{Path: "/inst/" + other + ".yaml", Content: "token: " + other + "\n", Mode: 0o600},
		},
		// The zero secret and a masked secret have no text to look for.
		Secrets: []Secret{NewSecret(testKey), NewSecret(other), {}, NewSecret(Mask)},
	}
	masked := MaskSecrets(plan)

	if masked.Secrets != nil {
		t.Error("the masked copy must not carry the secrets")
	}
	all := fmt.Sprintf("%q %q %q %q", masked.Executable, masked.Args, masked.Env, masked.Dir)
	for _, f := range masked.Files {
		// Reveal shows that the copy holds no secret behind its mask either.
		all += " " + f.Path + " " + f.Content + " " + f.Secret.Reveal()
	}
	if strings.Contains(all, testKey) || strings.Contains(all, other) {
		t.Errorf("the masked copy holds a secret: %s", all)
	}
	if masked.Args[2] != "before "+Mask+" after" {
		t.Errorf("argument = %q, want the secret replaced inside the text", masked.Args[2])
	}
	if masked.Env[0] != "STUB_KEY="+Mask || masked.Env[1] != "PATH=/bin" || masked.Env[2] != "STUB_OTHER="+Mask {
		t.Errorf("environment = %q", masked.Env)
	}
	// The secret of a file is masked. It does not hold the mask as a text.
	if !masked.Files[0].Secret.IsMasked() || masked.Files[0].Secret.Reveal() != "" {
		t.Error("the secret of a file of the masked copy is not a masked secret that reveals nothing")
	}
	if masked.Files[0].Content != "" || masked.Files[1].Content != "threads: 8\n" {
		t.Errorf("files = %+v", masked.Files)
	}
	if !masked.Files[1].Secret.IsZero() {
		t.Error("a file with no secret content got one")
	}
	if masked.Files[0].Mode != 0o600 || masked.Files[0].Path != "/inst/engine.key" {
		t.Errorf("the masked copy changed a file that holds no secret in its path: %+v", masked.Files[0])
	}
	if masked.Files[2].Path != "/inst/"+Mask+".yaml" || masked.Files[2].Content != "token: "+Mask+"\n" {
		t.Errorf("a secret in a path or in a plain content is not masked: %+v", masked.Files[2])
	}

	// The plan itself is not changed.
	if plan.Args[2] != "before "+testKey+" after" || plan.Env[0] != "STUB_KEY="+testKey || plan.Files[0].Secret.Reveal() != testKey {
		t.Error("MaskSecrets changed the plan it was given")
	}
	if len(plan.Secrets) != 4 {
		t.Error("MaskSecrets changed the secrets of the plan it was given")
	}

	// Masking a masked copy again changes nothing.
	if again := MaskSecrets(masked); !reflect.DeepEqual(again, masked) {
		t.Errorf("the masked copy of a masked copy is another plan:\n%#v\n%#v", fields(again), fields(masked))
	}
}

func TestMaskSecretsLongestFirst(t *testing.T) {
	// One secret is the start of another. Masking the short one first would
	// leave the end of the long one in view.
	const short = "shared-start-0123456789"
	const long = short + "-and-a-private-end"
	masked := MaskSecrets(LaunchPlan{
		Env:     []string{"A=" + long, "B=" + short},
		Secrets: []Secret{NewSecret(short), NewSecret(long)},
	})
	if masked.Env[0] != "A="+Mask || masked.Env[1] != "B="+Mask {
		t.Errorf("environment = %q, want both values masked whole", masked.Env)
	}
}

func TestMaskSecretsWithNoSecrets(t *testing.T) {
	plan := LaunchPlan{Executable: "/opt/stub/server", Args: []string{"serve"}, Env: []string{"PATH=/bin"}}
	masked := MaskSecrets(plan)
	if masked.Executable != plan.Executable || masked.Args[0] != "serve" || masked.Env[0] != "PATH=/bin" {
		t.Errorf("a plan with no secrets changed: %+v", masked)
	}
	if masked.Files != nil {
		t.Error("a plan with no files must keep none")
	}
	// The copy shares no list with the plan.
	masked.Args[0] = "changed"
	if plan.Args[0] != "serve" {
		t.Error("the masked copy shares its arguments with the plan")
	}
}

func TestCommandLine(t *testing.T) {
	plan := LaunchPlan{
		Executable: "/opt/stub engine/server",
		Args:       []string{"serve", "--alias", "mirepoix 9b", "--empty", "", "--quote", `say "hi"`, "--port", "49152"},
		Env:        []string{"STUB_KEY=" + testKey},
		Secrets:    []Secret{NewSecret(testKey)},
	}
	const want = `"/opt/stub engine/server" serve --alias "mirepoix 9b" --empty "" --quote "say \"hi\"" --port 49152`
	if got := CommandLine(plan); got != want {
		t.Errorf("CommandLine = %s\nwant          %s", got, want)
	}

	// A defective plan with the key in an argument still shows the mask.
	plan.Args = append(plan.Args, "--api-key", testKey)
	if got := CommandLine(plan); strings.Contains(got, testKey) || !strings.HasSuffix(got, "--api-key "+Mask) {
		t.Errorf("CommandLine shows a secret: %s", got)
	}
}
