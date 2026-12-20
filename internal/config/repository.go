package config

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// gitHubHost is the host of the repositories that owner/name names.
const gitHubHost = "github.com"

// repoHint ends every message about a repository that Spork cannot follow.
const repoHint = "Use owner/name for a repository on GitHub, or https://host/owner/name for a repository on another forge."

// hostText is a host name or an IPv4 address in lower case.
var hostText = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// Repository is a repository on a forge whose releases Spork reads.
type Repository struct {
	// Host is the host in lower case, with ":<port>" when the address names
	// a port. It is "github.com" for GitHub.
	Host string
	// Owner and Name name the repository on the host.
	Owner, Name string
}

// ParseRepository reads the repository setting of an engine. It takes
// owner/name for GitHub and https://host/owner/name for any forge. The host
// github.com means GitHub. The error is a Problem with the code CodeRepoInvalid
// or CodeRepoNotHTTPS and no Key. Its message never repeats the text, which can
// hold a password.
func ParseRepository(text string) (Repository, error) {
	r, code, reason := parseRepository(text)
	if code != "" {
		return Repository{}, Problem{Code: code, Message: "Spork cannot follow this repository. " + reason + " " + repoHint}
	}
	return r, nil
}

// parseRepository applies the rules of the repository setting in order. It
// returns the code and the reason of the first rule that the text breaks, and
// an empty code when the text is a repository.
func parseRepository(text string) (r Repository, code, reason string) {
	invalid := func(why string) (Repository, string, string) {
		return Repository{}, CodeRepoInvalid, why
	}
	t := strings.TrimSpace(text)
	if t == "" {
		return invalid("It is empty.")
	}
	if strings.ContainsFunc(t, func(c rune) bool { return unicode.IsSpace(c) || unicode.IsControl(c) }) {
		return invalid("It holds a space or a control character.")
	}

	scheme, rest, found := strings.Cut(t, "://")
	if !found {
		if strings.ContainsAny(t, ":@") || strings.Count(t, "/") != 1 {
			return invalid("Give owner/name for a repository on GitHub.")
		}
		owner, name, _ := strings.Cut(t, "/")
		name = strings.TrimSuffix(name, ".git")
		if !validRepoName(owner) || !validRepoName(name) {
			return invalid("The owner and the name take only letters, digits, '.', '-' and '_', at most 100 of them.")
		}
		return Repository{Host: gitHubHost, Owner: owner, Name: name}, "", ""
	}

	if !strings.EqualFold(scheme, "https") {
		return Repository{}, CodeRepoNotHTTPS, "Spork reads a repository over HTTPS only."
	}
	u, err := url.Parse("https://" + rest)
	if err != nil {
		return invalid("It is not a valid address.")
	}
	if u.User != nil {
		return invalid("The address holds a user name or a password. Spork takes neither in the setting.")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return invalid("The address holds a query or a fragment.")
	}
	host := strings.ToLower(u.Hostname())
	if len(host) > 253 || !hostText.MatchString(host) {
		return invalid("The host is not a host name or an IPv4 address.")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return invalid("The port is not a number from 1 to 65535.")
		}
	}
	if host == "www.github.com" {
		host = gitHubHost
	}
	switch {
	case host == "api.github.com":
		return invalid("It is the address of the GitHub API. Give the address of the repository page.")
	case host == gitHubHost && port != "":
		return invalid("An address on GitHub takes no port.")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if u.RawPath != "" || len(parts) != 2 {
		return invalid("The address must name the repository and nothing below it, as in https://host/owner/name.")
	}
	name := strings.TrimSuffix(parts[1], ".git")
	if !validRepoName(parts[0]) || !validRepoName(name) {
		return invalid("The owner and the name take only letters, digits, '.', '-' and '_', at most 100 of them.")
	}
	hostPort := host
	if port != "" {
		hostPort = host + ":" + port
	}
	return Repository{Host: hostPort, Owner: parts[0], Name: name}, "", ""
}

// validRepoName reports whether name is a legal owner or repository name. It
// is the rule of the feed client, which this package cannot import.
func validRepoName(name string) bool {
	if len(name) < 1 || len(name) > 100 || name == "." || name == ".." {
		return false
	}
	for _, c := range name {
		ok := c == '.' || c == '-' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}

// GitHub reports whether the repository is on GitHub.
func (r Repository) GitHub() bool { return r.Host == gitHubHost }

// String returns the canonical form that the config file keeps: owner/name on
// GitHub, and the address of the repository page otherwise.
func (r Repository) String() string {
	if r.GitHub() {
		return r.Owner + "/" + r.Name
	}
	return r.URL()
}

// URL returns the address of the repository page.
func (r Repository) URL() string {
	return "https://" + r.Host + "/" + r.Owner + "/" + r.Name
}

// APIBase returns the base address of the release API: GitHub's, or the one of
// Gitea and Forgejo.
func (r Repository) APIBase() string {
	if r.GitHub() {
		return "https://api.github.com"
	}
	return "https://" + r.Host + "/api/v1"
}

// DownloadBase returns the address under which a release keeps its files:
// <base>/<tag>/<file>.
func (r Repository) DownloadBase() string {
	return r.URL() + "/releases/download"
}

// Same reports whether two repositories are one. Forges do not tell upper and
// lower case apart in these names.
func (r Repository) Same(other Repository) bool {
	return strings.EqualFold(r.String(), other.String())
}

// Of returns the setting of the engine with the ID, and false for an ID that
// has none.
func (r EngineRepos) Of(id string) (EngineRepo, bool) {
	switch id {
	case EngineBasalt:
		return r.Basalt, true
	case EngineLlamaCpp:
		return r.LlamaCpp, true
	case EngineVLLM:
		return r.VLLM, true
	}
	return EngineRepo{}, false
}

// Set replaces the setting of the engine with the ID. It reports false for an
// ID that has none, and then changes nothing.
func (r *EngineRepos) Set(id string, v EngineRepo) bool {
	switch id {
	case EngineBasalt:
		r.Basalt = v
	case EngineLlamaCpp:
		r.LlamaCpp = v
	case EngineVLLM:
		r.VLLM = v
	default:
		return false
	}
	return true
}

// repositoryProblem judges one repository setting for Validate. An empty text
// is the default repository and is valid.
func repositoryProblem(key, text string) (Problem, bool) {
	if strings.TrimSpace(text) == "" {
		return Problem{}, false
	}
	_, code, reason := parseRepository(text)
	if code == "" {
		return Problem{}, false
	}
	return problemf(code, key, "%s is not a repository that Spork can follow. %s %s", key, reason, repoHint), true
}
