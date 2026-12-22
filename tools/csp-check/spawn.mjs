// Starts a daemon of a built spork binary for the browser check. The daemon
// runs in a temporary home of its own, with no demo, no engine, no model, and
// no update check. Its ports come from the system. The check reads the login
// code of the daemon in this process and never prints it.
//
// The check runs on Linux only. Other systems do not keep the daemon away from
// the profile of the user, the engines, or the tool settings, so the run
// refuses them before it starts anything. Nothing here looks a process up by
// name, by port or by process group. A stop signals the child that this module
// started, through its handle, and no other process.

import { spawn } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm } from "node:fs/promises";
import { rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

// The ports that other tools use, and the default port of Spork. A run never
// uses them. The daemon takes ports of the system, so a run that gets one fails.
export const RESERVED_PORTS = new Set([7775, 8000, 8001, 8765]);

const STARTUP_LIMIT_MS = 30000;
const STOP_LIMIT_MS = 20000;
const POLL_MS = 200;

// The signals that end the check, and the exit code that each one leaves with.
export const SIGNAL_EXIT_CODES = new Map([
  ["SIGINT", 130],
  ["SIGTERM", 143],
  ["SIGHUP", 129],
]);

// The message of a run on another system. The run refuses it before it starts anything.
export const PLATFORM_REFUSAL =
  "run this mode on Linux only: other systems do not keep the daemon away from the profile of the user, the engines and the tool settings. CI runs it.";

/** The refusal for a platform, or null when the run may start. Only Linux may start. */
export function platformRefusal(platform) {
  return platform === "linux" ? null : PLATFORM_REFUSAL;
}

/**
 * The environment of the daemon and of its config commands. It holds five
 * names and nothing else: no token and no setting of the runner reaches the
 * daemon. The function reads no process variable, so a secret of the runner
 * cannot enter it.
 */
export function childEnv(root) {
  return {
    HOME: join(root, "user"),
    SPORK_HOME: join(root, "home"),
    TMPDIR: join(root, "tmp"),
    PATH: "/usr/bin:/bin",
    LANG: "C.UTF-8",
  };
}

/**
 * Reads the run file of the daemon, and returns its origin. It refuses a host
 * other than 127.0.0.1, a reserved port, and text that is not JSON. No error
 * quotes the file.
 */
export function parseRunFile(text) {
  let info;
  try {
    info = JSON.parse(String(text));
  } catch {
    throw new Error("the run file of the daemon is not JSON");
  }
  const match = /^127\.0\.0\.1:(\d{1,5})$/.exec(String(info?.control_addr ?? ""));
  if (match === null) throw new Error("the run file names no 127.0.0.1 address with a port");
  const port = Number(match[1]);
  if (port < 1 || port > 65535) throw new Error("the run file names a port outside 1 to 65535");
  if (RESERVED_PORTS.has(port)) throw new Error(`the system gave the reserved port ${port}: run again`);
  return { origin: `http://127.0.0.1:${port}` };
}

/**
 * The last lines of a text, for an error. A login code in a fragment is
 * removed, so no error can print one.
 */
export function lastLines(text, count = 10) {
  return String(text)
    .split(/\r?\n/)
    .filter((line) => line.trim() !== "")
    .slice(-count)
    .map((line) => line.replace(/#code=\S*/g, "#code=[removed]"))
    .join("\n");
}

/**
 * Guards the child of a run against the end of the check. A signal, or an
 * exit of Node, kills the child through its handle, removes the folder of the
 * run, and leaves with a code other than 0. `release` removes every handler.
 * The process and the removal are parameters, so a test can use fakes.
 */
export function guardRun({ getChild, root, proc = process, remove = rmSync, leave = (code) => proc.exit(code) }) {
  const killChild = () => {
    const child = getChild();
    if (child !== null && child.exitCode === null && child.signalCode === null) child.kill("SIGKILL");
  };
  const removeRoot = () => {
    if (root !== null) remove(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  };
  const onExit = () => {
    killChild();
    removeRoot();
  };
  const handlers = [...SIGNAL_EXIT_CODES].map(([signal, code]) => {
    const handler = () => {
      killChild();
      removeRoot();
      leave(code);
    };
    proc.on(signal, handler);
    return [signal, handler];
  });
  proc.on("exit", onExit);
  return {
    release() {
      for (const [signal, handler] of handlers) proc.off(signal, handler);
      proc.off("exit", onExit);
    },
  };
}

/** Runs a promise with a time limit. The limit rejects with the message. */
async function within(promise, ms, message) {
  let timer;
  const limit = new Promise((_, fail) => {
    timer = setTimeout(() => fail(new Error(message)), ms);
  });
  try {
    return await Promise.race([promise, limit]);
  } finally {
    clearTimeout(timer);
  }
}

/**
 * Runs one config command of the daemon's binary, with the environment of the
 * run. The command's output is kept for the error only. The child is handed to
 * `track`, so a signal can stop it too.
 */
function runConfig(binary, args, env, cwd, track) {
  return new Promise((done, fail) => {
    const child = spawn(binary, ["config", "set", ...args], { env, cwd, stdio: ["ignore", "ignore", "pipe"] });
    track(child);
    let stderr = "";
    child.stderr.on("data", (chunk) => {
      stderr += chunk;
    });
    const limit = setTimeout(() => child.kill("SIGKILL"), STARTUP_LIMIT_MS);
    child.once("error", (error) => {
      clearTimeout(limit);
      fail(error);
    });
    child.once("close", (code) => {
      clearTimeout(limit);
      if (code === 0) done();
      else fail(new Error(`config set ${args[0]} ended with exit code ${code}: ${lastLines(stderr)}`));
    });
  });
}

/**
 * Starts the daemon of the binary. It returns the origin, a function that
 * makes a login address for the browser, and a stop function. The login
 * address holds a code that lasts 60 seconds, so the caller asks for it just
 * before it uses it. Until the stop, a signal or an exit of Node stops the
 * child and removes the folder.
 */
export async function startDaemon(binary) {
  const root = await mkdtemp(join(tmpdir(), "spork-csp-run-"));
  const env = childEnv(root);
  const models = join(root, "models");
  // The child of the run: the config command, then the daemon.
  let current = null;
  let child = null;
  let exited = null;
  let closed = null;
  let stderrTail = [];
  // The error lines of the log of the daemon. A run that logs one fails at the stop.
  let errorLines = [];
  const guard = guardRun({ getChild: () => current, root });

  const stop = async () => {
    try {
      if (child !== null && exited === null) {
        child.kill("SIGTERM");
        const timer = setTimeout(() => child.kill("SIGKILL"), STOP_LIMIT_MS);
        try {
          await within(closed, STOP_LIMIT_MS + 5000, "the daemon did not close after the kill");
        } finally {
          clearTimeout(timer);
        }
      } else if (child !== null) {
        await within(closed, STOP_LIMIT_MS, "the daemon did not close after its exit");
      }
      if (exited !== null && exited.code !== 0) {
        throw new Error(`the daemon did not end with exit code 0 after the stop: exit code ${exited.code}, signal ${exited.signal}`);
      }
      if (errorLines.length > 0) {
        throw new Error(`the daemon logged ${errorLines.length} error(s): ${lastLines(errorLines.join("\n"), 5)}`);
      }
    } finally {
      // The guard stays until the child has closed, so a signal during the stop still stops it.
      guard.release();
      rmSync(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
    }
  };

  try {
    await mkdir(join(root, "user"), { recursive: true });
    await mkdir(join(root, "tmp"), { recursive: true });
    await mkdir(models, { recursive: true });
    // The updates check reads the release feeds of the publisher. It is off here.
    await runConfig(binary, ["updates.check", "false"], env, root, (c) => {
      current = c;
    });
    // An empty folder: the pages show a main folder with no model.
    await runConfig(binary, ["models.dir", models], env, root, (c) => {
      current = c;
    });

    child = spawn(binary, ["serve", "--control-port", "0", "--gateway-port", "0"], {
      env,
      cwd: root,
      stdio: ["ignore", "ignore", "pipe"],
    });
    current = child;
    closed = new Promise((done) => {
      child.once("close", () => done());
    });
    child.once("exit", (code, signal) => {
      exited = { code, signal };
    });
    // A line can be split across two chunks, so the pending part waits for its end.
    let pending = "";
    child.stderr.on("data", (chunk) => {
      const lines = (pending + String(chunk)).split(/\r?\n/);
      pending = lines.pop() ?? "";
      stderrTail = [...stderrTail, ...lines].slice(-40);
      errorLines = [...errorLines, ...lines.filter((line) => /level=ERROR/.test(line))];
    });
    child.stderr.on("end", () => {
      if (pending !== "") {
        stderrTail = [...stderrTail, pending].slice(-40);
        if (/level=ERROR/.test(pending)) errorLines = [...errorLines, pending];
        pending = "";
      }
    });

    const runFile = join(root, "home", "run", "daemon.json");
    const deadline = Date.now() + STARTUP_LIMIT_MS;
    let origin = null;
    while (origin === null) {
      if (exited !== null) {
        throw new Error(`the daemon ended before it answered: exit code ${exited.code}: ${lastLines(stderrTail.join("\n"))}`);
      }
      if (Date.now() > deadline) throw new Error("the daemon did not write its run file in 30 seconds");
      // Only a missing or a partial file waits. A refusal of the file ends the start here.
      let text = null;
      try {
        text = await readFile(runFile, "utf8");
      } catch (error) {
        if (error?.code !== "ENOENT") throw error;
      }
      let complete = false;
      if (text !== null) {
        try {
          const info = JSON.parse(text);
          complete = typeof info?.control_addr === "string" && info.control_addr !== "";
        } catch {
          complete = false;
        }
      }
      if (complete) {
        origin = parseRunFile(text).origin;
      } else {
        await sleep(POLL_MS);
      }
    }

    const loginAddress = async () => {
      // The admin token is read here, sent once as a bearer header, and dropped.
      const token = (await readFile(join(root, "home", "run", "admin.token"), "utf8")).trim();
      const answer = await fetch(`${origin}/api/v1/auth/nonce`, {
        method: "POST",
        headers: { Authorization: `Bearer ${token}` },
      });
      if (!answer.ok) throw new Error(`the login route answered ${answer.status}`);
      const body = await answer.json();
      const login = String(body?.login_url ?? "");
      if (!login.startsWith(`${origin}/#`)) throw new Error("the login address does not name the daemon");
      return login;
    };

    return { origin, loginAddress, stop };
  } catch (error) {
    await stop().catch(() => {});
    throw error;
  }
}
