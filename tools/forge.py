#!/usr/bin/env python3
"""Issues, pull requests, milestones and CI status on the project's Forgejo server.

Standard library only. The server URL and token come from the environment
(FORGE_URL, FORGE_TOKEN) or from the tea CLI's config file. The token is never
printed. The repository is read from `git remote get-url origin` in the current
directory, so the tool works from a worktree. Set FORGE_REPO=owner/name to override.

  python tools/forge.py issue 18                    show an issue and its comments
  python tools/forge.py issues [--milestone M1] [--label area:engine] [--state open|closed|all]
  python tools/forge.py issue-create --title T --body-file F [--label L ...] [--milestone M1]
  python tools/forge.py issue-edit 18 [--title T] [--body-file F] [--milestone M1] [--add-label L ...]
  python tools/forge.py issue-close 18              close an issue (comment first to say why)
  python tools/forge.py comment 18 --body-file F    comment on an issue or a pull request
  python tools/forge.py labels                      list labels
  python tools/forge.py label-create --name N --color RRGGBB [--description D]
  python tools/forge.py milestones                  list milestones with open and closed counts
  python tools/forge.py milestone-create --title T [--description-file F]
  python tools/forge.py milestone-close M1
  python tools/forge.py pr-create --head BRANCH --title T --body-file F [--base main]
  python tools/forge.py pr 40                       show a pull request, its reviews and comments
  python tools/forge.py prs                         list open pull requests
  python tools/forge.py pr-merge 40 [--method squash|merge|rebase]
  python tools/forge.py ci REF [--wait] [--timeout 1800]   combined CI status of a branch, tag or commit
  python tools/forge.py pr-ci 40 [--wait]           combined CI status of a pull request head

Milestones match by prefix, so `--milestone M1` finds "M1 Machine".
`ci --wait` exits 0 on success, 1 on failure or error, 2 on timeout.
`pr-ci --wait` counts only the pull-request job, not the job of the branch.
"""

from __future__ import annotations

import argparse
import errno
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path


def _config() -> tuple[str, str]:
    """Return (base URL, token). The environment wins over tea's config."""
    url, token = os.environ.get("FORGE_URL"), os.environ.get("FORGE_TOKEN")
    if url and token:
        return url.rstrip("/"), token
    paths = [
        Path(os.environ.get("LOCALAPPDATA", "")) / "tea" / "config.yml",
        Path(os.environ.get("APPDATA", "")) / "tea" / "config.yml",
        Path.home() / ".config" / "tea" / "config.yml",
    ]
    for p in paths:
        if p.is_file():
            text = p.read_text(encoding="utf-8")
            u = re.search(r"^\s*url:\s*(\S+)", text, re.M)
            t = re.search(r"^\s*token:\s*(\S+)", text, re.M)
            if u and t:
                return u.group(1).rstrip("/"), t.group(1)
    sys.exit("forge: set FORGE_URL and FORGE_TOKEN, or log in with tea (no config found)")


def _repo() -> str:
    env = os.environ.get("FORGE_REPO")
    if env:
        return env
    try:
        url = subprocess.run(
            ["git", "remote", "get-url", "origin"], capture_output=True, text=True, check=True
        ).stdout.strip()
    except (OSError, subprocess.CalledProcessError):
        sys.exit("forge: not in a git checkout with an origin remote (or set FORGE_REPO)")
    m = re.search(r"[:/]([^/:]+/[^/]+?)(?:\.git)?$", url)
    if not m:
        sys.exit(f"forge: cannot read owner/repo from origin ({url})")
    return m.group(1)


BASE, TOKEN = _config()
REPO = _repo()


def api(method: str, path: str, body=None):
    url = path if path.startswith("http") else f"{BASE}/api/v1/repos/{REPO}{path}"
    req = urllib.request.Request(
        url,
        method=method,
        data=None if body is None else json.dumps(body).encode(),
        headers={"Authorization": "token " + TOKEN, "Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            data = r.read()
    except urllib.error.HTTPError as e:
        detail = e.read().decode("utf-8", "replace")[:400]
        sys.exit(f"forge: {method} {path} -> {e.code} {detail}")
    except urllib.error.URLError as e:
        sys.exit(f"forge: {method} {path} -> {e.reason}")
    return json.loads(data) if data else None


def pages(path: str) -> list:
    out, page = [], 1
    while True:
        sep = "&" if "?" in path else "?"
        chunk = api("GET", f"{path}{sep}limit=50&page={page}")
        out += chunk
        if len(chunk) < 50:
            return out
        page += 1


def _text(path: str) -> str:
    return Path(path).read_text(encoding="utf-8")


def _milestone(prefix: str) -> dict:
    for m in pages("/milestones?state=all"):
        if m["title"].lower().startswith(prefix.lower()):
            return m
    sys.exit(f"forge: no milestone starts with {prefix!r}")


def _labels(names: list[str]) -> list[int]:
    have = {label["name"]: label["id"] for label in pages("/labels")}
    missing = [n for n in names if n not in have]
    if missing:
        sys.exit(f"forge: unknown label(s) {missing}; have {sorted(have)}")
    return [have[n] for n in names]


def _show(i: dict) -> None:
    kind = "PR" if "head" in i else "Issue"
    print(f"{kind} #{i['number']}: {i['title']}  [{i['state']}]")
    meta = []
    if i.get("milestone"):
        meta.append(i["milestone"]["title"])
    if i.get("labels"):
        meta.append("labels: " + ", ".join(label["name"] for label in i["labels"]))
    if "head" in i:
        meta.append(f"{i['head']['ref']} -> {i['base']['ref']}")
        meta.append(f"head {i['head']['sha'][:10]}")
        meta.append("merged" if i.get("merged") else f"mergeable: {i.get('mergeable')}")
    print(" | ".join(meta))
    print(i["html_url"])
    print()
    print(i.get("body") or "(no description)")


def _comments(n: int) -> None:
    for c in pages(f"/issues/{n}/comments"):
        print(f"\n--- comment by {c['user']['login']} at {c['created_at']}\n{c['body']}")


def cmd_issue(a):
    _show(api("GET", f"/issues/{a.number}"))
    _comments(a.number)


def cmd_issues(a):
    q = f"/issues?state={a.state}&type=issues"
    if a.milestone:
        q += "&milestones=" + urllib.parse.quote(_milestone(a.milestone)["title"])
    if a.label:
        q += "&labels=" + urllib.parse.quote(",".join(a.label))
    for i in sorted(pages(q), key=lambda i: i["number"]):
        ms = (i.get("milestone") or {}).get("title", "").split(" ")[0]
        labels = ", ".join(label["name"] for label in i["labels"])
        print(f"#{i['number']:<4} {ms:4} {i['state']:6} {i['title']}  [{labels}]")


def cmd_issue_create(a):
    body = {"title": a.title, "body": _text(a.body_file), "labels": _labels(a.label or [])}
    if a.milestone:
        body["milestone"] = _milestone(a.milestone)["id"]
    i = api("POST", "/issues", body)
    print(f"#{i['number']} {i['html_url']}")


def cmd_issue_edit(a):
    body = {}
    if a.title:
        body["title"] = a.title
    if a.body_file:
        body["body"] = _text(a.body_file)
    if a.milestone:
        body["milestone"] = _milestone(a.milestone)["id"]
    if body:
        api("PATCH", f"/issues/{a.number}", body)
    if a.add_label:
        api("POST", f"/issues/{a.number}/labels", {"labels": _labels(a.add_label)})
    i = api("GET", f"/issues/{a.number}")
    print(f"#{i['number']} {i['html_url']}")


def cmd_issue_close(a):
    i = api("PATCH", f"/issues/{a.number}", {"state": "closed"})
    print(f"#{i['number']} {i['state']}")


def cmd_comment(a):
    c = api("POST", f"/issues/{a.number}/comments", {"body": _text(a.body_file)})
    print(c["html_url"])


def cmd_labels(a):
    for label in sorted(pages("/labels"), key=lambda x: x["name"]):
        print(f"{label['name']:22} #{label['color']}  {label.get('description', '')}")


def cmd_label_create(a):
    label = api(
        "POST",
        "/labels",
        {"name": a.name, "color": "#" + a.color.lstrip("#"), "description": a.description or ""},
    )
    print(f"{label['name']} ({label['id']})")


def cmd_milestones(a):
    for m in sorted(pages("/milestones?state=all"), key=lambda m: m["title"]):
        print(f"{m['title']:34} {m['state']:6} open {m['open_issues']:<3} closed {m['closed_issues']}")


def cmd_milestone_create(a):
    body = {"title": a.title}
    if a.description_file:
        body["description"] = _text(a.description_file)
    m = api("POST", "/milestones", body)
    print(f"{m['title']} ({m['id']})")


def cmd_milestone_close(a):
    m = _milestone(a.prefix)
    api("PATCH", f"/milestones/{m['id']}", {"state": "closed"})
    print(f"{m['title']} closed")


def cmd_pr_create(a):
    p = api(
        "POST",
        "/pulls",
        {"head": a.head, "base": a.base, "title": a.title, "body": _text(a.body_file)},
    )
    print(f"PR #{p['number']} {p['html_url']}")


def cmd_pr(a):
    _show(api("GET", f"/pulls/{a.number}"))
    for r in pages(f"/pulls/{a.number}/reviews"):
        print(f"\n--- review by {r['user']['login']}: {r['state']}\n{r.get('body') or ''}")
    _comments(a.number)


def cmd_prs(a):
    for p in sorted(pages("/pulls?state=open"), key=lambda p: p["number"]):
        print(f"PR #{p['number']:<4} {p['head']['ref']:40} {p['title']}")


def cmd_pr_merge(a):
    p = api("GET", f"/pulls/{a.number}")
    body = {"Do": a.method, "delete_branch_after_merge": True}
    if a.method == "squash":
        body["MergeTitleField"] = f"{p['title']} (#{a.number})"
        body["MergeMessageField"] = (p.get("body") or "").strip()
    api("POST", f"/pulls/{a.number}/merge", body)
    p = api("GET", f"/pulls/{a.number}")
    print(f"PR #{a.number} merged: {p.get('merged')} ({p.get('merge_commit_sha')})")


def _status(ref: str) -> dict:
    return api("GET", f"/commits/{urllib.parse.quote(ref, safe='')}/status")


def _print_status(s: dict) -> None:
    print(f"{s.get('sha', '')[:10]}  {s.get('state') or 'none'}")
    for st in s.get("statuses") or []:
        print(f"  {st['status']:8} {st['context']}  {st.get('description', '')}\n           {st.get('target_url', '')}")


def _state(s: dict, need: str | None) -> str:
    """Return the state that counts: all statuses, or only those whose context holds `need`.

    A branch with an open pull request has two CI jobs. The branch job skips every
    stage and reports success in seconds. With `need`, the result waits for the job
    whose context holds that text, and is "pending" until that job has reported.
    """
    if not need:
        return s.get("state") or ""
    mine = [st["status"] for st in s.get("statuses") or [] if need in st["context"]]
    if not mine or "pending" in mine:
        return "pending"
    if any(x in ("failure", "error") for x in mine):
        return "failure"
    return "success" if all(x == "success" for x in mine) else "pending"


def _ci(ref: str, wait: bool, timeout: int, need: str | None = None) -> int:
    deadline = time.monotonic() + timeout
    while True:
        s = _status(ref)
        state = _state(s, need)
        settled = state in ("success", "failure", "error")
        if not wait or settled:
            _print_status(s)
            if not wait:
                return 0
            return 0 if state == "success" else 1
        if time.monotonic() > deadline:
            _print_status(s)
            print("forge: timed out while CI was still pending", file=sys.stderr)
            return 2
        time.sleep(20)


def cmd_ci(a):
    return _ci(a.ref, a.wait, a.timeout)


def cmd_pr_ci(a):
    p = api("GET", f"/pulls/{a.number}")
    return _ci(p["head"]["sha"], a.wait, a.timeout, need="/pr-")


class _PipeClosed(Exception):
    """The reader of standard output closed the pipe."""


class _Stdout:
    """Standard output that reports a closed pipe as _PipeClosed.

    Windows reports a closed pipe as EINVAL. A failed file open can give the
    same number, so the check sits at the write itself and nowhere else.
    """

    def __init__(self, stream):
        self._stream = stream

    def _guard(self, call, *args):
        try:
            return call(*args)
        except BrokenPipeError as e:
            raise _PipeClosed from e
        except OSError as e:
            if e.errno == errno.EINVAL:
                raise _PipeClosed from e
            raise

    def write(self, text):
        return self._guard(self._stream.write, text)

    def flush(self):
        return self._guard(self._stream.flush)

    def __getattr__(self, name):
        return getattr(self._stream, name)


def main(argv=None) -> int:
    for s in (sys.stdout, sys.stderr):  # issue text has non-ASCII; Windows consoles default to cp1252
        if hasattr(s, "reconfigure"):
            s.reconfigure(encoding="utf-8", errors="replace")
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)

    p = sub.add_parser("issue")
    p.add_argument("number", type=int)
    p.set_defaults(f=cmd_issue)

    p = sub.add_parser("issues")
    p.add_argument("--milestone")
    p.add_argument("--label", action="append")
    p.add_argument("--state", default="open", choices=["open", "closed", "all"])
    p.set_defaults(f=cmd_issues)

    p = sub.add_parser("issue-create")
    p.add_argument("--title", required=True)
    p.add_argument("--body-file", required=True)
    p.add_argument("--label", action="append")
    p.add_argument("--milestone")
    p.set_defaults(f=cmd_issue_create)

    p = sub.add_parser("issue-edit")
    p.add_argument("number", type=int)
    p.add_argument("--title")
    p.add_argument("--body-file")
    p.add_argument("--milestone")
    p.add_argument("--add-label", action="append")
    p.set_defaults(f=cmd_issue_edit)

    p = sub.add_parser("issue-close")
    p.add_argument("number", type=int)
    p.set_defaults(f=cmd_issue_close)

    p = sub.add_parser("comment")
    p.add_argument("number", type=int)
    p.add_argument("--body-file", required=True)
    p.set_defaults(f=cmd_comment)

    sub.add_parser("labels").set_defaults(f=cmd_labels)

    p = sub.add_parser("label-create")
    p.add_argument("--name", required=True)
    p.add_argument("--color", required=True)
    p.add_argument("--description")
    p.set_defaults(f=cmd_label_create)

    sub.add_parser("milestones").set_defaults(f=cmd_milestones)

    p = sub.add_parser("milestone-create")
    p.add_argument("--title", required=True)
    p.add_argument("--description-file")
    p.set_defaults(f=cmd_milestone_create)

    p = sub.add_parser("milestone-close")
    p.add_argument("prefix")
    p.set_defaults(f=cmd_milestone_close)

    p = sub.add_parser("pr-create")
    p.add_argument("--head", required=True)
    p.add_argument("--base", default="main")
    p.add_argument("--title", required=True)
    p.add_argument("--body-file", required=True)
    p.set_defaults(f=cmd_pr_create)

    p = sub.add_parser("pr")
    p.add_argument("number", type=int)
    p.set_defaults(f=cmd_pr)

    sub.add_parser("prs").set_defaults(f=cmd_prs)

    p = sub.add_parser("pr-merge")
    p.add_argument("number", type=int)
    p.add_argument("--method", default="squash", choices=["squash", "merge", "rebase"])
    p.set_defaults(f=cmd_pr_merge)

    p = sub.add_parser("ci")
    p.add_argument("ref")
    p.add_argument("--wait", action="store_true")
    p.add_argument("--timeout", type=int, default=1800)
    p.set_defaults(f=cmd_ci)

    p = sub.add_parser("pr-ci")
    p.add_argument("number", type=int)
    p.add_argument("--wait", action="store_true")
    p.add_argument("--timeout", type=int, default=1800)
    p.set_defaults(f=cmd_pr_ci)

    a = ap.parse_args(argv)
    real = sys.stdout
    if real is None:
        # No standard output at all (a detached run). Nothing can close.
        return a.f(a) or 0
    sys.stdout = _Stdout(real)
    code = None
    try:
        code = a.f(a) or 0
        sys.stdout.flush()
        return code
    except _PipeClosed:
        # The reader took what it wanted (`| head`). Point the stream at the
        # null device, so the interpreter has nothing left to flush at exit.
        try:
            os.dup2(os.open(os.devnull, os.O_WRONLY), real.fileno())
        except (OSError, ValueError):
            pass
        # Keep the command's own result. A command that the closed pipe cut
        # short did not finish, so it does not report success.
        return 1 if code is None else code
    finally:
        sys.stdout = real


if __name__ == "__main__":
    sys.exit(main())
