# CI, releases and the repository settings

This page says what checks a change, how you run the same checks on your machine, and which
settings of the GitHub repository `bambash/spork` are set by hand.

## What runs where

| Where | When | What |
|---|---|---|
| Varroa (`Jenkinsfile`) | `main`, and the branches and pull requests of the repository itself | Web, Go (generated files, licences, vet, lint, race tests), the Windows on Arm64 build of `spork.exe`. The result gates no merge. |
| GitHub Actions `pr.yaml` (`PR`) | every pull request to `main` that is not a draft, also from a fork | Go on Linux, Go on Linux on Arm64, Go on Windows on Arm64, Web, Linux archives, Start the Linux on Arm64 program, Site, Docs, Workflow lint, Vulncheck, npm audit, Required checks |
| GitHub Actions `security.yaml` (`Security`) | pull requests, pushes to `main`, every Monday, by hand | CodeQL for Go and for JavaScript and TypeScript (public repository only), the private-terms scan, and govulncheck and npm audit on `main` and on the schedule |
| GitHub Actions `site.yaml` (`Site`) | a change of the site on a pull request or on `main`, by hand | build the site; deploy it to GitHub Pages and check the live site, when the variables below are set |
| Your RTX Spark | before a merge that changes Windows-only code | `tools/preflight.ps1`: the tests that read the real machine |
| Your Linux x86-64 machine with an RTX GPU | before a release that changes a Linux reading, and before the merge of a pull request that changes a Linux reading for an issue marked for hardware | `tools/preflight.sh`: the tests that read the real machine. See [Linux preflight](#linux-preflight). |

Varroa never builds a pull request from a fork. A hosted GitHub runner builds it, with no secret
and a read-only token. A merge waits for GitHub Actions only: the `Required checks` job of `PR`
and the `Private terms` job of `Security`.

The Linux jobs of `pr.yaml` and the stages of the `Jenkinsfile` call the same script,
`tools/ci.sh`. Change a check there, and both CI systems run the change.

A draft pull request skips CI, and the `Required checks` job fails on it. Mark the pull request
ready for review to run CI.

The `changes` job of `pr.yaml` reads which files changed and starts only the jobs that read them.
A change to `pr.yaml` or `tools/ci.sh` starts every job.

`Go on Linux on Arm64` runs the build, the vet and the tests with the race detector. The checks of
the format, the generated files, the licences, the lint and the known vulnerabilities do not depend
on the processor, so only the x86-64 jobs run them.

The jobs for Linux and for Windows on Arm64 run every test that needs no GPU. The tests that read
the real machine skip themselves unless `SPORK_TEST_HARDWARE` is `1`. Only `tools/preflight.ps1`
and `tools/preflight.sh` set it.

Releases are cut by release-please. See [Releases](#releases).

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
bash tools/ci.sh api-schema     # installs jv in GOPATH/bin
bash tools/ci.sh web
bash tools/ci.sh web-csp-daemon   # builds spork and runs the check against it; Linux, needs Go and Chrome
bash tools/ci.sh linux-archive   # after web: the Linux archives in dist/out; starts the one of a Linux host
bash tools/ci.sh linux-start arm64   # after linux-archive, on Linux on Arm64: starts the program of the archive
bash tools/ci.sh web-audit
bash tools/ci.sh site           # needs Edge or Chrome
bash tools/ci.sh docs           # the links and the prose rules of the Markdown files
powershell -ExecutionPolicy Bypass -File tools/preflight.ps1   # on an RTX Spark
bash tools/preflight.sh         # on Linux x86-64 with an RTX GPU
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

### Linux preflight

`tools/preflight.sh` reads a real Linux x86-64 machine with an NVIDIA RTX GPU, with or without
WSL2. Run it in these cases:

- Before a release that changes a Linux reading. This command lists the changed files since the
  last release:

  ```
  git diff --stat v<last version> origin/main -- internal/machine internal/telemetry internal/doctor internal/winsys
  ```

- Before the merge of a pull request that changes a Linux reading for an issue marked for
  hardware.

```
bash tools/preflight.sh
```

| Question | Answer |
|---|---|
| What it needs | Go and the NVIDIA driver. It needs no root and no C compiler. `nvidia-smi` can be on the `PATH` or in the WSL2 folder. |
| What it reads | The GPU, the driver, the RAM, the disk, the kernel, WSL2, and the libraries that Basalt needs. |
| What it changes | No system setting. It starts no engine, loads no model, and sends no request. Go can fetch modules and a toolchain into its cache. |
| What a pass looks like | Four lines that end with `passed`, then `preflight: passed`, and the exit code 0. |
| What a pass does not prove | That an engine runs. A machine without cuBLAS passes. |

Paste the output of a pass into the pull request. It holds no host name, no user name, and no
personal path. Read the output of a failed run before you share it.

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

## Releases

release-please cuts the releases of Spork from the Conventional Commits on `main`. GitHub
Actions builds the release files.

| File | What it does |
|---|---|
| `.github/release-please-config.json` | The settings of release-please: the Go release type, tags of the form `v<version>`, the changelog sections, and the first version, `0.1.0`. |
| `.release-please-manifest.json` | The version of the last release. `0.0.0` means that there is no release yet. |
| `CHANGELOG.md` | The changes of each release. release-please writes it. Do not edit it by hand. |
| `.github/workflows/release-please.yaml` (`Release Please`) | On each push to `main` that changes more than documents: keeps the release pull request up to date. After the merge of that pull request, it makes the tag and the release and starts `Release`. |
| `.github/workflows/release.yaml` (`Release`) | Checks the tag, builds the release files, scans the Windows archive and `spork.exe` with Microsoft Defender, attests the files, uploads them to the release, and starts `Site`. |

### Version numbers

Before 1.0.0, release-please picks the next version from the commits since the last
release:

| Commits since the last release | Next version after `0.4.2` |
|---|---|
| Only `fix` and `perf` | `0.4.3` |
| At least one `feat` | `0.5.0` |
| A breaking change: `feat!:`, `fix!:` or a `BREAKING CHANGE:` footer | `0.5.0` |

The first release is `0.1.0`. The manifest starts at `0.0.0`, which release-please reads as
"no release yet", and the option `initial-version` sets the first version. To choose
another version, add the footer `Release-As: <version>` to the body of a commit on `main`.

The changelog of the first release starts after the commit that the option `bootstrap-sha`
names: the last commit before the work moved to GitHub. The older commit subjects carry
numbers of another tracker, and a changelog would link each to a wrong issue. release-please
reads `bootstrap-sha` only while there is no release.

The changelog lists the `feat`, `fix`, `perf` and `revert` commits. It leaves out `docs`,
`chore`, `ci`, `test`, `build`, `refactor` and `style`. It also leaves out a commit that
changes only files under `site/`, because the site is not part of the program. A push that
changes only Markdown files or files under `docs/` does not start `Release Please`. The
next push that starts it collects those commits too.

### Turn on releases

Do these steps once, before the first release.

1. In **Actions → General → Workflow permissions**, turn on **Allow GitHub Actions to
   create and approve pull requests**. release-please opens its pull request with the
   token of the workflow. This step replaces that setting under [Actions](#actions).
2. In **Actions → General → Actions permissions**, add these actions to the allowed list,
   with `@*`: `googleapis/release-please-action`, `actions/upload-artifact`,
   `actions/download-artifact`, `actions/attest-build-provenance`, `actions/attest` (which
   `actions/attest-build-provenance` calls), `anchore/sbom-action`, and
   `anchore/sbom-action/download-syft`.
3. Let the workflow create release tags. release-please makes the tag `v<version>` with
   the token of the workflow, and a tag ruleset that restricts creations blocks it. In the
   tag ruleset of [Branches and tags](#branches-and-tags), restrict only updates and
   deletions of `refs/tags/v*`.
4. Do the [dry run](#dry-run-on-a-pre-release-version).
5. In **Secrets and variables → Actions → Variables**, set `RELEASES_ENABLED` to `true`.

### Cut a release

1. Merge pull requests to `main` as usual. After each push, `Release Please` opens or
   updates the release pull request. Its title starts with `chore(main): release`. It
   holds the new version in `.release-please-manifest.json` and the new part of
   `CHANGELOG.md`.
2. Read the release pull request. Check the version and the changelog. To choose another
   version, see [Version numbers](#version-numbers). If the release changes a Linux reading,
   run the [Linux preflight](#linux-preflight) on `main`.
3. The token of the workflow opened the pull request, so no check has run on it. Close the
   pull request and reopen it: the `PR` workflow then runs its checks. Do this again after
   each update by release-please.
4. Squash-merge the pull request when `Required checks` passes. Keep its title as the
   commit subject, and keep its label `autorelease: pending`.
5. The push of the merge starts `Release Please` again. It tags the merge commit
   `v<version>`, makes the GitHub release with the new part of the changelog as its text,
   and starts `Release` for the tag.
6. Watch `Release` in **Actions**. When it passes, the release holds every file in
   [The release files](#the-release-files), and `Site` runs on `main`, so rtxspork.com
   shows the new version.
   If `Scan with Microsoft Defender` fails, follow [A flagged build](#a-flagged-build).
7. [Check the files](#check-the-files-of-a-release).

If the last step of `Release Please` fails, start `Release` yourself:

```
gh workflow run release.yaml --ref v<version> --repo bambash/spork
```

### The release files

| File | What it holds |
|---|---|
| `spork-windows-arm64.zip` | `spork.exe` for Windows on Arm64, `LICENSE`, `NOTICE` and `README.md`. |
| `spork-linux-amd64.tar.gz` | `spork` for Linux x86-64, `LICENSE`, `NOTICE` and `README.md`. The program needs no C library. |
| `spork-linux-arm64.tar.gz` | `spork` for Linux on Arm64, `LICENSE`, `NOTICE` and `README.md`. The program needs no C library. |
| `SHA256SUMS` | The SHA-256 of every other file, in the form that `sha256sum -c` reads. The site reads the checksum of the Windows archive from it. |
| `spork.spdx.json` | The software bill of materials, in SPDX JSON: the Go modules in `spork.exe` and the two Linux programs, and the npm packages that the workbench ships. |
| `bambash.Spork.yaml`, `bambash.Spork.installer.yaml`, `bambash.Spork.locale.en-US.yaml` | The winget manifest of the release. |

The jobs of `Release`:

| Job | Runs for | What it does |
|---|---|---|
| Check the tag | every run | Reads the version from the tag. Refuses a tag that is not `v<major>.<minor>.<patch>` with an optional `-<pre-release>`, and a tag on a commit that is not on `main`. Checks the notices, runs `go vet`, and tests the release scripts. The full checks ran on the pull request that brought the commit to `main`. |
| Repository visibility | every run | Reads whether the repository is public. |
| Build the release files | every run | Builds the workbench, `spork.exe` and the two Linux programs, packs the three archives, and writes the winget manifest, the bill of materials and `SHA256SUMS`. A failure for one system stops the release for all. Keeps the files for 14 days as the workflow artifact `release-files`. |
| Scan with Microsoft Defender | every run | Updates Microsoft Defender on a Windows 11 on Arm runner, checks that it finds a test file, and scans the Windows archive and `spork.exe`. A detection or a scan error stops the attestation and the upload. |
| Start the Linux on Arm64 program | every run | Unpacks the Arm64 archive on a Linux on Arm64 runner, starts its program, and compares the version that it prints (D1570-2). The build job starts the x86-64 program. A failure stops the attestation and the upload. |
| Attest the build provenance | a tag, in a public repository | Attests each release file. |
| Upload to the release | a tag | Uploads the files to the release of the tag. When a person pushed the tag, it makes the release first, as a pre-release when the version has a pre-release part. |
| Rebuild the site | a tag without a pre-release part | Starts `Site` on `main`. |

No job of `Release` uses a cache, because the workflow publishes. The build job has read
access only. Only the attestation job can get a token that signs, so no npm package that
the build runs can sign a file.

### The antivirus scan

The job `Scan with Microsoft Defender` runs `MpCmdRun.exe` of the runner image with
definitions that are at most one day old. It needs no secret and no account.

The job does not scan the Linux archives. Their checksums, the bill of materials and the attestation
cover them (D1446).

| Question | Answer |
|---|---|
| What a clean scan proves | Defender on the runner, with the definitions of that time, does not flag these bytes when it reads them. |
| What it does not prove | That Defender on the machine of a user does the same. That machine can have later definitions. It also checks the program while it runs, and asks the cloud about new files. |
| What leaves the runner | Metadata of the files, such as hashes and sizes, to the cloud service of Defender. The job turns the submission of samples off. |

To scan a build without a release, run `Release` on a branch, as
[Build the files without a release](#build-the-files-without-a-release) says.

### A flagged build

release-please makes the release before the files exist. When the scan fails, the release is
visible and has no files. Do these steps in this order:

1. Read the output of the failed step. Exit code 2 means a detection or a scan error. When the
   output names no threat, run the failed job again:

   ```
   gh run rerun <run id> --failed --repo bambash/spork
   ```

2. For a detection, mark the release as a pre-release. The latest release is then the one before
   it, for the site and for the update check of Spork:

   ```
   gh release edit v<version> --prerelease --repo bambash/spork
   ```

3. Find out whether the detection is right. Read the changes since the last release, and look at
   new dependencies first. If the build holds something that nobody can explain, stop. Treat it as
   a security problem.
4. Get the flagged files. The run keeps them for 14 days. Defender on your machine can remove the
   download. Do not turn the protection off for it: use a Linux machine.

   ```
   gh run download <run id> --name release-files --repo bambash/spork
   ```

5. Report the false detection at <https://www.microsoft.com/wdsi/filesubmission> as a software
   developer. It needs a Microsoft account. Give the detection name and the version of the
   definitions from the output of the job. Wait for the final determination.
6. When Microsoft has corrected the detection, run the failed job again, as in step 1. It scans the
   same bytes with new definitions. After 14 days, start a new run for the tag instead.
7. When the run passes, make the release the latest one, and build the site again:

   ```
   gh release edit v<version> --prerelease=false --latest --repo bambash/spork
   gh workflow run site.yaml --ref main --repo bambash/spork
   ```

Do not upload the files by hand, and do not change the build only to get another verdict. When the
next version is ready first, release it, and leave the flagged version as a pre-release without
files.

### Check the files of a release

In Git Bash or a Linux shell:

```
gh release download v0.1.0 --repo bambash/spork --dir spork-0.1.0
cd spork-0.1.0
sha256sum -c SHA256SUMS
gh attestation verify spork-windows-arm64.zip --repo bambash/spork \
  --signer-workflow bambash/spork/.github/workflows/release.yaml \
  --source-ref refs/tags/v0.1.0
```

For a release that has the Linux archives, verify `spork-linux-amd64.tar.gz` and
`spork-linux-arm64.tar.gz` with the same command.

`sha256sum -c` prints `OK` for each file. `gh attestation verify` proves that the
`Release` workflow of `bambash/spork` built the archive from the tag `v0.1.0`. Verify the
other files in the same way. A release made while the repository was private has no
attestation.

In PowerShell, compare the checksum of the archive with its line in `SHA256SUMS`:

```
Get-FileHash .\spork-windows-arm64.zip -Algorithm SHA256
```

### Run the release workflow again

`Release` can run again for a tag, for example after a network fault. Select **Re-run
failed jobs** on the failed run, or start a new run:

```
gh workflow run release.yaml --ref v0.1.0 --repo bambash/spork
```

The upload replaces the files of the same name. It stops with an error when the release
already holds one of the three archives with another SHA-256 than the new build, because the
site, winget and users may already hold that checksum. That happens when the new run uses a
newer Go patch release than the first run. To replace published files on purpose, delete them
first, then run `Release` again:

```
gh release delete-asset v<version> spork-windows-arm64.zip --repo bambash/spork --yes
gh release delete-asset v<version> spork-linux-amd64.tar.gz --repo bambash/spork --yes
gh release delete-asset v<version> spork-linux-arm64.tar.gz --repo bambash/spork --yes
gh release delete-asset v<version> SHA256SUMS --repo bambash/spork --yes
```

### Dry run on a pre-release version

A dry run proves the release workflow without a real release. Use a pre-release version
above the last release, for example `0.1.0-rc.1` before the first release. A pre-release
is never the latest release, so the site does not show it, and `Rebuild the site` skips.
The dry run does not need `RELEASES_ENABLED`.

1. Tag a commit of `main` on GitHub and push the tag. In these commands, `origin` is your
   remote for `bambash/spork`. The tag ruleset limits who can push a tag.

   ```
   git fetch origin main
   git tag -a v0.1.0-rc.1 -m "Dry run of the release workflow" FETCH_HEAD
   git push origin v0.1.0-rc.1
   ```

   The push starts `Release`. If no run starts within a minute, start it:
   `gh workflow run release.yaml --ref v0.1.0-rc.1 --repo bambash/spork`.
2. Wait until `Release` passes. `Upload to the release` makes the pre-release
   `v0.1.0-rc.1` with the files.
3. Check the files as in [Check the files of a release](#check-the-files-of-a-release),
   with the tag `v0.1.0-rc.1`. In a private repository, `Attest the build provenance`
   skips, and `gh attestation verify` has nothing to verify.
4. Start `Release` again for the tag, and check that it passes. The second build gives the
   same archives, so the upload accepts both.
5. Remove the dry run:

   ```
   gh release delete v0.1.0-rc.1 --cleanup-tag --yes --repo bambash/spork
   git tag -d v0.1.0-rc.1
   ```

   The attestations of the dry run stay on GitHub. They name the files of the dry run
   only, so they verify no file of a real release.

### Build the files without a release

To try the build without a tag, run `Release` on a branch:

```
gh workflow run release.yaml --ref main --repo bambash/spork
gh run download <run id> --name release-files --repo bambash/spork
```

The run checks and builds with the version `0.0.0-dev+<commit>` and publishes nothing.

### Build the same bytes again

`spork.exe`, the two Linux programs and the three archives of a tag can be built again with the same bytes. The
workflow fixes what would otherwise change from one build to the next:

- `CGO_ENABLED=0`, `-trimpath` and `-buildvcs=false` keep the paths and the state of the
  build machine out of `spork.exe`.
- The version comes from the tag, the commit from the checkout, and the date from the
  commit time, not from the clock.
- `npm ci` installs the workbench packages from `web/package-lock.json`.
- `tools/release_files.py` writes the entries of each archive in a fixed order, with the
  commit time and fixed attributes. The tar archive has the owner and the group 0 with no
  names, and its gzip header has no time and no file name.

A second build matches only when these are also the same:

- The Go version. The build takes the newest patch release of the Go version that `go.mod`
  names, at the time of the run. `go version spork.exe` prints the version of a release.
- The Node.js 24 release of the runner, which runs the workbench build.
- The Python and the zlib of the runner, which compress the archive.
- The line ends of `LICENSE`, `NOTICE` and `README.md`. The runner checks them out with
  LF.

The bill of materials holds the time of the run and a random document name, so it differs
on each run.

To build `spork.exe` of a release again on Linux, with Node.js 24 and Go:

```
git checkout v0.1.0
(cd web && npm ci && npm run build)
export GOTOOLCHAIN=go1.26.N   # the version that `go version spork.exe` prints
module="$(go list -m)"
commit="$(git rev-parse HEAD)"
date="$(TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD)"
CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -buildvcs=false \
  -ldflags "-s -w -X ${module}/internal/version.Version=0.1.0 -X ${module}/internal/version.Commit=${commit} -X ${module}/internal/version.Date=${date}" \
  -o spork.exe ./cmd/spork
sha256sum spork.exe
unzip -p spork-windows-arm64.zip spork.exe | sha256sum
```

The two checksums are the same.

To build the Linux archives of a release again, check out the tag, build the workbench, set
`GOTOOLCHAIN` as above, and run:

```
VERSION=<version> bash tools/ci.sh linux-archive
```

The step prints the SHA-256 of each archive. It matches the line in `SHA256SUMS`. A release up to
v0.6.0 has the x86-64 archive only, or no Linux archive.

### Code signing

`spork.exe` is not code-signed yet. When a user starts a downloaded unsigned program for
the first time, Windows SmartScreen can show **Windows protected your PC**. The user then
selects **More info** and **Run anyway**. With Smart App Control on, Windows can block an
unsigned program. Check the checksum and the attestation of a download before you run it.

The build job has a placeholder for the signing step. It runs only when the repository
variable `CODE_SIGNING_ENABLED` is `true`, and then it fails the build on purpose, because
no signing step exists yet. Leave the variable unset. Signing needs a certificate and a
signing service. When they exist, a signing step takes the place of the placeholder,
before the archive is packed, and the certificate lives in an Actions environment with a
required reviewer.

### Submit the winget manifest

`Release` writes the winget manifest. It does not submit it. To submit a release, copy the
three files to `manifests/b/bambash/Spork/<version>/` in a fork of `microsoft/winget-pkgs`,
check them with `winget validate --manifest <folder>` on Windows, and open a pull request
there.

### Later: the signed manifest of the self-update

The self-update reads `release.json` and `release.json.minisig` of a release, the form that
Spork checks for a Basalt release ([design.md](design.md) section 4.2). Releases before the
self-update do not have them. With the self-update, one more job of `Release` writes
`release.json` and signs it with a key that lives only in an Actions environment with a
required reviewer. The upload job waits for that job, so each release then also waits for
the approval of the reviewer.

## Repository settings

Set these in the settings of `bambash/spork`. Some need a public repository on a personal
account; set them when the repository becomes public.

Each part also gives the `gh api` commands that make the same settings. The owner runs them,
with `gh` signed in to the owner's account. A contributor or an agent never runs them. If
`gh` refuses a field, set that one setting on the settings page as the list says.

### General

In **General**:

- **Description**: `Run Basalt on RTX Spark and RTX Blackwell. Loads the model that a request
  names. Windows 11 on Arm and Linux x86-64.` (one line)
- **Website**: `https://rtxspork.com`.
- **Topics**: `rtx-spark`, `basalt`, `local-llm`, `llm-inference`, `inference-server`,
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
  -f description='Run Basalt on RTX Spark and RTX Blackwell. Load on demand, model swap, OpenAI and Anthropic APIs. Windows 11 on Arm and Linux x86-64.' \
  -f homepage='https://rtxspork.com' \
  -F has_issues=true -F has_wiki=false -F has_projects=false -F has_discussions=false \
  -F allow_squash_merge=true -F allow_merge_commit=false -F allow_rebase_merge=false \
  -f squash_merge_commit_title=PR_TITLE -f squash_merge_commit_message=PR_BODY \
  -F allow_update_branch=true -F delete_branch_on_merge=true -F allow_auto_merge=false \
  -F web_commit_signoff_required=false
gh api -X PUT repos/bambash/spork/topics \
  -f 'names[]=rtx-spark' -f 'names[]=basalt' -f 'names[]=local-llm' -f 'names[]=llm-inference' \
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

  Do not add a status of Varroa to the required checks: Varroa never builds a pull request
  from a fork, so such a check would block every outside contribution. Set this ruleset
  once. Every change then reaches `main` through a pull request.
- **Rulesets → New tag ruleset** named `release tags`, for `refs/tags/v*`: restrict updates
  and deletions, with the role **Repository admin** as the only bypass. Do not restrict
  creations: release-please makes the tag `v<version>` with the token of the workflow, and a
  creation rule blocks it.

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
  "rules": [{"type": "update"}, {"type": "deletion"}]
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
  `github/codeql-action/analyze`, `dorny/paths-filter`, `googleapis/release-please-action`,
  `actions/upload-artifact`, `actions/download-artifact`, `actions/attest-build-provenance`,
  `actions/attest`, `anchore/sbom-action`, `anchore/sbom-action/download-syft`. Turn on "Require actions to be pinned to a
  full-length commit SHA". When a workflow starts to use another action, the same change adds it
  to this list.
- **Approval for running fork pull request workflows from contributors**: "Require approval for
  first-time contributors".
- **Workflow permissions**: read access for the contents and packages permissions. Turn on
  "Allow GitHub Actions to create and approve pull requests". release-please opens its
  release pull request with the token of the workflow, and this setting lets it do so.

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
    "dorny/paths-filter@*",
    "googleapis/release-please-action@*",
    "actions/upload-artifact@*",
    "actions/download-artifact@*",
    "actions/attest-build-provenance@*",
    "actions/attest@*",
    "anchore/sbom-action@*",
    "anchore/sbom-action/download-syft@*"
  ]
}
EOF
gh api -X PUT repos/bambash/spork/actions/permissions/fork-pr-contributor-approval \
  -f approval_policy=first_time_contributors
gh api -X PUT repos/bambash/spork/actions/permissions/workflow \
  -f default_workflow_permissions=read -F can_approve_pull_request_reviews=true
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
| Secret | `PRIVATE_TERMS` | The private terms that no tracked file may hold, one per line: the addresses of the private servers of the project, the host names and the account names of the development machine. The `Private terms` job reads it. A term matches as a whole word: a letter, a digit or an underscore must not stand right before or after it. A term that is part of a longer name needs its own entry. |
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
