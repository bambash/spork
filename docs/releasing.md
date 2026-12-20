# CI, releases and the repository settings

This page says what checks a change, how you run the same checks on your machine, and which
settings of the GitHub repository `bambash/spork` are set by hand.

## What runs where

| Where | When | What |
|---|---|---|
| Varroa (`Jenkinsfile`) | `main`, and the branches and pull requests of the repository itself | Web, Go (generated files, licences, vet, lint, race tests), the Windows on Arm64 release build |
| GitHub Actions `pr.yaml` (`PR`) | every pull request to `main` that is not a draft, also from a fork | Go on Linux, Go on Windows on Arm64, Web, Site, Workflow lint, Vulncheck, npm audit, Required checks |
| GitHub Actions `security.yaml` (`Security`) | pull requests, pushes to `main`, every Monday, by hand | CodeQL for Go and for JavaScript and TypeScript (public repository only), the private-terms scan, and govulncheck and npm audit on `main` and on the schedule |
| GitHub Actions `site.yaml` (`Site`) | a change of the site on a pull request or on `main`, by hand | build the site; deploy it to GitHub Pages and check the live site, when the variables below are set |
| Your RTX Spark | before a merge that changes Windows-only code | `tools/preflight.ps1`: the tests that read the real machine |

Varroa never builds a pull request from a fork. A hosted GitHub runner builds it, with no secret
and a read-only token.

The Linux jobs of `pr.yaml` and the stages of the `Jenkinsfile` call the same script,
`tools/ci.sh`. Change a check there, and both CI systems run the change.

A draft pull request skips CI, and the `Required checks` job fails on it. Mark the pull request
ready for review to run CI.

The `changes` job of `pr.yaml` reads which files changed and starts only the jobs that read them.
A change to `pr.yaml` or `tools/ci.sh` starts every job.

The Windows on Arm64 job runs every test that needs no RTX Spark. The tests that read the real
machine skip themselves unless `SPORK_TEST_HARDWARE` is `1`, and only `tools/preflight.ps1` sets it.

Releases are cut by release-please. This page describes them once that work lands.

## Run the checks on your machine

Run these from the root of the repository, in Git Bash on Windows or in a shell on Linux. On the
development laptop, set `GOFLAGS=-p=2` first and run one step at a time.

```
bash tools/ci.sh go-prepare
bash tools/check-generated.sh
bash tools/ci.sh go-licences
bash tools/ci.sh go-vet
bash tools/ci.sh go-lint        # installs golangci-lint in GOPATH/bin
bash tools/ci.sh go-test        # the race detector needs cgo and a C compiler
bash tools/ci.sh go-vulncheck   # installs govulncheck in GOPATH/bin
bash tools/ci.sh web
bash tools/ci.sh web-audit
bash tools/ci.sh site           # needs Edge or Chrome
powershell -ExecutionPolicy Bypass -File tools/preflight.ps1   # on an RTX Spark
```

Check the workflows:

```
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
pipx run zizmor==1.33.1 --config tools/zizmor.yml .
```

Run the private-terms scan with the terms in a file outside the repository. Do not type a term on
a command line:

```
PRIVATE_TERMS="$(cat <file outside the repository>)" python3 tools/scan_terms.py --require-terms
```

## Rules for the workflows

- Each action is pinned by its full commit SHA, with the version in a comment after it.
  Dependabot updates both.
- Each workflow starts with `permissions: {}`. A job asks for what it needs, most often
  `contents: read`.
- A job that runs the code of a pull request gets no secret. Workflows use `pull_request`, never
  `pull_request_target`.
- Each checkout sets `persist-credentials: false`.
- A value from an event reaches a `run:` step through `env:`, never as `${{ }}` inside the script.
- A concurrency group per workflow and ref cancels the older run. A Pages deploy is never
  cancelled.
- Caches are keyed by the lock files: `go.sum`, `web/package-lock.json` and
  `site/package-lock.json`. `site.yaml` uses no cache, because it publishes.
- No job runs on a self-hosted runner.

## Repository settings

Set these in the settings of `bambash/spork`. Some need a public repository on a personal
account; set them when the repository becomes public.

Each part also gives the `gh api` commands that make the same settings. The owner runs them,
with `gh` signed in to the owner's account. A contributor or an agent never runs them. If
`gh` refuses a field, set that one setting on the settings page as the list says.

### General

In **General**:

- **Description**: `The local inference workshoppe for RTX Spark: one program that checks
  the laptop, manages inference engines and models, and serves them.` (one line)
- **Website**: `https://rtxspork.com`.
- **Topics**: `rtx-spark`, `local-llm`, `llm-inference`, `inference-server`,
  `windows-on-arm`, `llama-cpp`, `vllm`, `openai-api`, `anthropic-api`, `go`, `react`.
- **Features**: Issues on. Wikis, Projects and Discussions off.
- **Pull Requests**: allow squash merging only, with the default commit message "Pull request
  title and description". Turn off merge commits and rebase merging. Turn on "Always suggest
  updating pull request branches" and "Automatically delete head branches". Leave "Allow
  auto-merge" off.
- **Require contributors to sign off on web-based commits**: off. CONTRIBUTING.md asks for no
  sign-off.

A squash merge makes one commit on `main`, with the title of the pull request as its subject
and the description as its body. Release-please reads these subjects, so the title of a pull
request follows Conventional Commits. The `Fixes #<n>` line of the description closes the
issue.

The issue forms in `.github/ISSUE_TEMPLATE` use the labels `bug` and `device-report`. GitHub
makes `bug` in a new repository. Make `device-report` once.

```
gh api -X PATCH repos/bambash/spork \
  -f description='The local inference workshoppe for RTX Spark: one program that checks the laptop, manages inference engines and models, and serves them.' \
  -f homepage='https://rtxspork.com' \
  -F has_issues=true -F has_wiki=false -F has_projects=false -F has_discussions=false \
  -F allow_squash_merge=true -F allow_merge_commit=false -F allow_rebase_merge=false \
  -f squash_merge_commit_title=PR_TITLE -f squash_merge_commit_message=PR_BODY \
  -F allow_update_branch=true -F delete_branch_on_merge=true -F allow_auto_merge=false \
  -F web_commit_signoff_required=false
gh api -X PUT repos/bambash/spork/topics \
  -f 'names[]=rtx-spark' -f 'names[]=local-llm' -f 'names[]=llm-inference' \
  -f 'names[]=inference-server' -f 'names[]=windows-on-arm' -f 'names[]=llama-cpp' \
  -f 'names[]=vllm' -f 'names[]=openai-api' -f 'names[]=anthropic-api' \
  -f 'names[]=go' -f 'names[]=react'
gh label create device-report --repo bambash/spork --color 0e8a16 \
  --description 'A report of how Spork runs on a device'
```

### Branches and tags

- **Rulesets → New branch ruleset** named `main`, enforcement **Active**, for the default
  branch, with no bypass:
  - Restrict deletions.
  - Require linear history.
  - Require a pull request before merging, with 0 approvals and squash as the only allowed
    merge method. Spork has one maintainer, who cannot approve their own pull request.
  - Require status checks to pass: `Required checks` and `Private terms`, both from GitHub
    Actions. `Private terms` skips a pull request from a fork, and GitHub counts a skipped
    job as passed. The scan of the push to `main` then covers that change.
  - Block force pushes.

  Add the status that Varroa posts once it posts one on commits of this repository.
  Set this ruleset when the work moves to GitHub. Until then, direct pushes to `main` are the
  way of working, and the ruleset refuses them.
- **Rulesets → New tag ruleset** named `release tags`, for `refs/tags/v*`: restrict
  creations, updates and deletions, with the role **Repository admin** as the only bypass. A
  release workflow that creates tags needs a bypass entry of its own. The change that adds the
  workflow adds the entry here.

```
gh api -X POST repos/bambash/spork/rulesets --input - <<'EOF'
{
  "name": "main",
  "target": "branch",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}},
  "bypass_actors": [],
  "rules": [
    {"type": "deletion"},
    {"type": "non_fast_forward"},
    {"type": "required_linear_history"},
    {"type": "pull_request", "parameters": {
      "required_approving_review_count": 0,
      "dismiss_stale_reviews_on_push": false,
      "require_code_owner_review": false,
      "require_last_push_approval": false,
      "required_review_thread_resolution": false,
      "allowed_merge_methods": ["squash"]
    }},
    {"type": "required_status_checks", "parameters": {
      "strict_required_status_checks_policy": false,
      "required_status_checks": [
        {"context": "Required checks", "integration_id": 15368},
        {"context": "Private terms", "integration_id": 15368}
      ]
    }}
  ]
}
EOF
gh api -X POST repos/bambash/spork/rulesets --input - <<'EOF'
{
  "name": "release tags",
  "target": "tag",
  "enforcement": "active",
  "conditions": {"ref_name": {"include": ["refs/tags/v*"], "exclude": []}},
  "bypass_actors": [{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}],
  "rules": [{"type": "creation"}, {"type": "update"}, {"type": "deletion"}]
}
EOF
```

`15368` is the ID of the GitHub Actions app, so only a job of GitHub Actions can set these
checks. `5` is the ID of the role Repository admin.

### Security

- **Advanced Security → Private vulnerability reporting**: on. SECURITY.md sends reporters
  there.
- **Advanced Security → Secret scanning** and **Push protection**: on.
- **Advanced Security → Code scanning**: leave default setup off. `security.yaml` uploads the
  CodeQL results.
- **Dependabot alerts** and **Dependabot security updates**: on.

```
gh api -X PUT repos/bambash/spork/private-vulnerability-reporting
gh api -X PATCH repos/bambash/spork --input - <<'EOF'
{"security_and_analysis": {
  "secret_scanning": {"status": "enabled"},
  "secret_scanning_push_protection": {"status": "enabled"}
}}
EOF
gh api -X PUT repos/bambash/spork/vulnerability-alerts
gh api -X PUT repos/bambash/spork/automated-security-fixes
```

### Actions

In **Actions → General**:

- **Actions permissions**: "Allow OWNER, and select non-OWNER, actions and reusable workflows".
  Allow exactly these, with `@*`: `actions/checkout`, `actions/setup-go`, `actions/setup-node`,
  `actions/upload-pages-artifact`, `actions/deploy-pages`, `github/codeql-action/init`,
  `github/codeql-action/analyze`, `dorny/paths-filter`. Turn on "Require actions to be pinned to a
  full-length commit SHA". When a workflow starts to use another action, the same change adds it
  to this list.
- **Approval for running fork pull request workflows from contributors**: "Require approval for
  first-time contributors".
- **Workflow permissions**: read access for the contents and packages permissions. Turn off
  "Allow GitHub Actions to create and approve pull requests".

```
gh api -X PUT repos/bambash/spork/actions/permissions \
  -F enabled=true -f allowed_actions=selected -F sha_pinning_required=true
gh api -X PUT repos/bambash/spork/actions/permissions/selected-actions --input - <<'EOF'
{
  "github_owned_allowed": false,
  "verified_allowed": false,
  "patterns_allowed": [
    "actions/checkout@*",
    "actions/setup-go@*",
    "actions/setup-node@*",
    "actions/upload-pages-artifact@*",
    "actions/deploy-pages@*",
    "github/codeql-action/init@*",
    "github/codeql-action/analyze@*",
    "dorny/paths-filter@*"
  ]
}
EOF
gh api -X PUT repos/bambash/spork/actions/permissions/fork-pr-contributor-approval \
  -f approval_policy=first_time_contributors
gh api -X PUT repos/bambash/spork/actions/permissions/workflow \
  -f default_workflow_permissions=read -F can_approve_pull_request_reviews=false
```

### Check the settings

These commands read the settings and change nothing:

```
gh api repos/bambash/spork --jq '{description, homepage, has_wiki, allow_squash_merge, allow_merge_commit, allow_rebase_merge, squash_merge_commit_title, squash_merge_commit_message, delete_branch_on_merge, security_and_analysis}'
gh api repos/bambash/spork/topics --jq .names
gh api repos/bambash/spork/rulesets --jq '.[] | {name, target, enforcement}'
gh api repos/bambash/spork/private-vulnerability-reporting
gh api repos/bambash/spork/actions/permissions
gh api repos/bambash/spork/actions/permissions/selected-actions
gh api repos/bambash/spork/actions/permissions/workflow
```

### Pages

In **Pages**: set **Source** to **GitHub Actions**, set **Custom domain** to `rtxspork.com`, and
turn on **Enforce HTTPS** once GitHub offers it. Pages on a personal account needs a public
repository on GitHub Free, or GitHub Pro for a private one.

### Secrets and variables

In **Secrets and variables → Actions**. The workflows need no other secret: they use the token
that GitHub gives each job.

| Kind | Name | What it holds |
|---|---|---|
| Secret | `PRIVATE_TERMS` | The private terms that no tracked file may hold, one per line: the addresses of the private forge and the private CI server, the host names and the account names of the development machine. The `Private terms` job reads it. A term matches as a whole word: a letter, a digit or an underscore must not stand right before or after it. A term that is part of a longer name needs its own entry. |
| Secret | `SITE_FORBIDDEN_TERMS` | The terms that no file of the site may hold, one per line. `site/check.mjs` reads it. It may hold the same list. |
| Variable | `PAGES_ENABLED` | `true` turns on the deploy to GitHub Pages. Set it after the Pages source is GitHub Actions. |
| Variable | `SITE_DOMAIN_LIVE` | `true` turns on the check of the live site after each deploy. Set it after HTTPS works on the domain. |

## The domain rtxspork.com

The owner does these steps, in this order. Replace nothing in the record values except where a
step says so.

1. **Verify the domain for the account**, so no other account can claim it. In your profile
   settings (not the repository settings), open **Pages**, select **Add a domain**, and enter
   `rtxspork.com`. GitHub shows a `TXT` record. Add it at the registrar:

   | Name | Type | Value |
   |---|---|---|
   | `_github-pages-challenge-bambash.rtxspork.com` | `TXT` | the value that GitHub shows |

   Check it with
   `dig _github-pages-challenge-bambash.rtxspork.com +nostats +nocomments +nocmd TXT`, then select
   **Verify**. Keep the record: the domain stays verified only while it exists.
   Source: GitHub Docs, "Verifying your custom domain for GitHub Pages", section "Verifying a
   domain for your user site".

2. **Add the records of the apex and of `www`** at the registrar:

   | Name | Type | Value |
   |---|---|---|
   | `rtxspork.com` | `A` | `185.199.108.153` |
   | `rtxspork.com` | `A` | `185.199.109.153` |
   | `rtxspork.com` | `A` | `185.199.110.153` |
   | `rtxspork.com` | `A` | `185.199.111.153` |
   | `rtxspork.com` | `AAAA` | `2606:50c0:8000::153` |
   | `rtxspork.com` | `AAAA` | `2606:50c0:8001::153` |
   | `rtxspork.com` | `AAAA` | `2606:50c0:8002::153` |
   | `rtxspork.com` | `AAAA` | `2606:50c0:8003::153` |
   | `www.rtxspork.com` | `CNAME` | `bambash.github.io` |

   The `CNAME` record names the account's Pages domain without the repository name.
   Source: GitHub Docs, "Managing a custom domain for your GitHub Pages site", sections
   "Configuring an apex domain" and "Configuring an apex domain and the `www` subdomain variant".

3. **`CAA`, only if the domain has `CAA` records.** GitHub Pages gets its certificate from Let's
   Encrypt (GitHub Docs, "Securing your GitHub Pages site with HTTPS", section "Troubleshooting
   certificate provisioning"). If the domain has any `CAA` record, add this one. Its value is the
   issuer domain that Let's Encrypt documents; the GitHub page does not name it.

   | Name | Type | Value |
   |---|---|---|
   | `rtxspork.com` | `CAA` | `0 issue "letsencrypt.org"` |

4. **Set up Pages in the repository**: Source **GitHub Actions**, custom domain `rtxspork.com`.
   Wait until the DNS check passes and the certificate exists, then turn on **Enforce HTTPS**.
   With the apex as the custom domain and the `www` record in place, GitHub sends `www` to the apex.

5. **Turn on the deploy**: set the variable `PAGES_ENABLED` to `true`, then run the `Site` workflow
   by hand on `main` (**Actions → Site → Run workflow**).

6. **Turn on the check after the deploy**: when `https://rtxspork.com` answers, set the variable
   `SITE_DOMAIN_LIVE` to `true`. From then on, each deploy checks that the page answers over HTTPS
   with the page that was built, and that `http://rtxspork.com` and `https://www.rtxspork.com` lead
   to `https://rtxspork.com/`.
