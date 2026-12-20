# Security policy

## Supported versions

Spork has no release yet. Before version 1.0, only the latest release gets security fixes.

| Version | Supported |
|---|---|
| The latest release | Yes |
| Every older release | No |

## Report a vulnerability

Do not open a public issue, discussion or pull request for a vulnerability.

Report it in private through GitHub:

1. Open the [Security tab](https://github.com/bambash/spork/security) of this repository.
2. Select **Report a vulnerability**.
3. Fill in the form, and submit it.

GitHub opens a private security advisory that only you and the maintainer can read.
[Privately reporting a security vulnerability](https://docs.github.com/en/code-security/security-advisories/guidance-on-reporting-and-writing/privately-reporting-a-security-vulnerability)
in GitHub Docs describes the steps. Spork has no security mail address.

## What to include

- The version: the output of `spork version`.
- The part of Spork that is affected, and the settings it needs, such as the LAN mode of the
  gateway.
- The steps to reproduce the problem, or a proof of concept.
- What an attacker gains, and what the attacker needs first: a place on the network, an
  account on the machine, or a page open in the browser.

Replace every real token, API key and password in your report. Never send one.

## What to expect

Spork has one maintainer.

- You get a first answer within 7 days.
- You get an assessment within 30 days: whether the report is a vulnerability, and how
  severe it is.
- A fix ships in a new release. The advisory is published with the release, and it credits
  you if you want.
- Keep the report private until the fix is released, or for 90 days, whichever comes first.
  Tell the maintainer in the advisory if you need another date.

Spork pays no bounty.

## Scope

[docs/design.md](docs/design.md#7-security-and-privacy) describes the threats that Spork
defends against, and the ones that it does not.

In scope:

- The control API of the daemon and its sign-in: the admin token, the workbench password,
  the sessions, and the checks of the host and the origin of a request.
- The gateway: API keys, the LAN mode and the list of allowed paths.
- Downloads of engines, models and the catalog, and the checks before Spork unpacks or runs
  a download.
- The changes that Spork makes to the settings files of coding agents.
- A secret that shows in a log, an error, an API response or the workbench.
- The workbench: a script that a model name, a log line or a reply can inject.
- The release files on the Releases page of this repository.

Out of scope:

- The engines themselves: Basalt, llama.cpp and vLLM. Report a problem in an engine to its
  own project, through the security policy of its repository. How Spork starts an engine,
  and the keys that it gives the engine, are in scope.
- Models, and what a model writes.
- Windows, the NVIDIA driver and the firmware of the laptop. Report those to their makers.
- The limits that design.md section 7.2 names, such as software that already runs as your
  user, or a connection from another device on an untrusted network.
