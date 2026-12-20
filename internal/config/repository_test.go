package config

import (
	"errors"
	"strings"
	"testing"
)

func TestParseRepository(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
		url  string
		api  string
		dl   string
		git  bool
		code string
	}{
		{name: "GitHub owner and name", text: "jesdga95/basalt", want: "jesdga95/basalt",
			url: "https://github.com/jesdga95/basalt", api: "https://api.github.com",
			dl: "https://github.com/jesdga95/basalt/releases/download", git: true},
		{name: "spaces at the ends", text: "  someone/basalt-fork ", want: "someone/basalt-fork", git: true},
		{name: "a git suffix", text: "someone/basalt.git", want: "someone/basalt", git: true},
		{name: "a dot in the name", text: "ggml-org/llama.cpp", want: "ggml-org/llama.cpp", git: true},
		{name: "GitHub address", text: "https://github.com/someone/basalt-fork", want: "someone/basalt-fork", git: true},
		{name: "GitHub address in other case", text: "HTTPS://GitHub.com/someone/basalt-fork/", want: "someone/basalt-fork", git: true},
		{name: "GitHub address with www", text: "https://www.github.com/someone/basalt-fork.git", want: "someone/basalt-fork", git: true},
		{name: "forge address", text: "https://forge.example/team/basalt", want: "https://forge.example/team/basalt",
			url: "https://forge.example/team/basalt", api: "https://forge.example/api/v1",
			dl: "https://forge.example/team/basalt/releases/download"},
		{name: "forge with a port", text: "https://Forge.Example:3000/team/basalt/", want: "https://forge.example:3000/team/basalt",
			url: "https://forge.example:3000/team/basalt", api: "https://forge.example:3000/api/v1",
			dl: "https://forge.example:3000/team/basalt/releases/download"},
		{name: "forge by address", text: "https://10.0.0.5/team/basalt", want: "https://10.0.0.5/team/basalt"},
		{name: "empty", text: "", code: CodeRepoInvalid},
		{name: "spaces only", text: "   ", code: CodeRepoInvalid},
		{name: "a bare name", text: "basalt", code: CodeRepoInvalid},
		{name: "three parts", text: "a/b/c", code: CodeRepoInvalid},
		{name: "host without scheme", text: "github.com/someone/basalt", code: CodeRepoInvalid},
		{name: "SSH form", text: "git@github.com:someone/basalt", code: CodeRepoInvalid},
		{name: "space in owner", text: "own er/basalt", code: CodeRepoInvalid},
		{name: "parent folder", text: "../basalt", code: CodeRepoInvalid},
		{name: "empty name after git suffix", text: "someone/.git", code: CodeRepoInvalid},
		{name: "plain HTTP", text: "http://forge.example/team/basalt", code: CodeRepoNotHTTPS},
		{name: "FTP", text: "ftp://forge.example/team/basalt", code: CodeRepoNotHTTPS},
		{name: "user and password", text: "https://user:secret@forge.example/team/basalt", code: CodeRepoInvalid},
		{name: "query", text: "https://forge.example/team/basalt?tab=releases", code: CodeRepoInvalid},
		{name: "fragment", text: "https://forge.example/team/basalt#readme", code: CodeRepoInvalid},
		{name: "owner only", text: "https://forge.example/team", code: CodeRepoInvalid},
		{name: "below the repository", text: "https://forge.example/team/basalt/releases", code: CodeRepoInvalid},
		{name: "encoded slash", text: "https://forge.example/team/bas%2Falt", code: CodeRepoInvalid},
		{name: "IPv6 host", text: "https://[::1]/team/basalt", code: CodeRepoInvalid},
		{name: "port zero", text: "https://forge.example:0/team/basalt", code: CodeRepoInvalid},
		{name: "GitHub API", text: "https://api.github.com/repos/someone/basalt", code: CodeRepoInvalid},
		{name: "GitHub with a port", text: "https://github.com:8443/someone/basalt", code: CodeRepoInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ParseRepository(tt.text)
			if tt.code != "" {
				var p Problem
				if !errors.As(err, &p) || p.Code != tt.code {
					t.Fatalf("ParseRepository(%q) error = %v, want code %s", tt.text, err, tt.code)
				}
				if p.Key != "" {
					t.Errorf("Key = %q, want empty", p.Key)
				}
				if !strings.HasSuffix(p.Message, repoHint) {
					t.Errorf("message %q does not end with the hint", p.Message)
				}
				if strings.Contains(p.Message, "secret") || strings.Contains(p.Message, "user:") {
					t.Errorf("message %q repeats the input", p.Message)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRepository(%q): %v", tt.text, err)
			}
			if got := r.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
			if tt.url != "" && r.URL() != tt.url {
				t.Errorf("URL() = %q, want %q", r.URL(), tt.url)
			}
			if tt.api != "" && r.APIBase() != tt.api {
				t.Errorf("APIBase() = %q, want %q", r.APIBase(), tt.api)
			}
			if tt.dl != "" && r.DownloadBase() != tt.dl {
				t.Errorf("DownloadBase() = %q, want %q", r.DownloadBase(), tt.dl)
			}
			if r.GitHub() != tt.git {
				t.Errorf("GitHub() = %t, want %t", r.GitHub(), tt.git)
			}
		})
	}
}

func TestRepositorySameIgnoresCase(t *testing.T) {
	a, err := ParseRepository("JesDGA95/Basalt")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseRepository("https://github.com/jesdga95/basalt")
	if err != nil {
		t.Fatal(err)
	}
	if !a.Same(b) {
		t.Errorf("%s and %s are not the same repository", a, b)
	}
	c, _ := ParseRepository("a/b")
	d, _ := ParseRepository("https://forge.example/a/b")
	if c.Same(d) {
		t.Errorf("%s and %s are the same repository", c, d)
	}
}

func TestEngineReposOfAndSet(t *testing.T) {
	var r EngineRepos
	v := EngineRepo{Repo: "someone/llama.cpp", Accepted: "someone/llama.cpp"}
	if !r.Set(EngineLlamaCpp, v) {
		t.Fatal("Set(llamacpp) = false")
	}
	if got, ok := r.Of(EngineLlamaCpp); !ok || got != v {
		t.Errorf("Of(llamacpp) = %+v, %t; want %+v, true", got, ok, v)
	}
	if _, ok := r.Of("fake"); ok {
		t.Error("Of(fake) = true, want false")
	}
	before := r
	if r.Set("fake", v) {
		t.Error("Set(fake) = true, want false")
	}
	if r != before {
		t.Errorf("Set(fake) changed the table: %+v", r)
	}
}
