// Starts a daemon of a built spork binary for the browser check. The daemon
// runs in a temporary home of its own, with no demo, no engine, no model, and
// no update check. Its ports come from the system. The check reads the login
// code of the daemon in this process and never prints it.
//
// The check runs on Linux only: on Windows, the home folder does not keep the
// daemon away from the profile of the user, the engines, or the tool settings.
// Nothing here looks a process up by name or by port. A stop signals the
// process that this module started, and no other.

import { spawn } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

// The ports that other tools use, and the default port of Spork. A run never
// uses them. The daemon takes ports of the system, so a run that gets one fails.
export const RESERVED_PORTS = new Set([7775, 8000, 8001, 8765]);

const STARTUP_LIMIT_MS = 30000;
const STOP_LIMIT_MS = 20000;
const POLL_MS = 200;

// The message of a run on Windows. The run refuses that platform before it does anything.
export const WINDOWS_REFUSAL =
  "run this mode on Linux: on Windows the home folder does not keep the daemon away from the profile of the user, the engines and the tool settings. CI runs it.";

/** The refusal for a platform, or null when the run may start. */
export function platformRefusal(platform) {
  return platform === "win32" ? WINDOWS_REFUSAL : null;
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
 * Runs one config command of the daemon's binary, with the environment of the
 * run. The command's output is kept for the error only.
 */
function runConfig(binary, args, env, cwd) {
  return new Promise((done, fail) => {
    const child = spawn(binary, ["config", "set", ...args], { env, cwd, stdio: ["ignore", "ignore", "pipe"] });
    let stderr = "";
    child.stderr.on("data", (chunk) => {
      stderr += chunk;
    });
    const limit = setTimeout(() => child.kill("SIGKILL"), STARTUP_LIMIT_MS);
    child.once("error", (error) => {
      clearTimeout(limit);
      fail(error);
    });
    child.once("exit", (code) => {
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
 * before it uses it.
 */
export async function startDaemon(binary) {
  const root = await mkdtemp(join(tmpdir(), "spork-csp-run-"));
  const env = childEnv(root);
  const models = join(root, "models");
  let child = null;
  let exited = null;
  let stderrTail = [];
  // The error lines of the log of the daemon. A run that logs one fails at the stop.
  let errorLines = [];
  const stop = async () => {
    try {
      if (child !== null && exited === null) {
        child.kill("SIGTERM");
        const timer = setTimeout(() => child.kill("SIGKILL"), STOP_LIMIT_MS);
        await new Promise((done) => {
          child.once("exit", done);
          if (exited !== null) done();
        });
        clearTimeout(timer);
      }
      if (exited !== null && exited.code !== 0) {
        throw new Error(`the daemon did not end with exit code 0 after the stop: exit code ${exited.code}, signal ${exited.signal}`);
      }
      if (errorLines.length > 0) {
        throw new Error(`the daemon logged ${errorLines.length} error(s): ${lastLines(errorLines.join("\n"), 5)}`);
      }
    } finally {
      await rm(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
    }
  };

  try {
    await mkdir(join(root, "user"), { recursive: true });
    await mkdir(join(root, "tmp"), { recursive: true });
    await mkdir(models, { recursive: true });
    // The updates check reads the release feeds of the publisher. It is off here.
    await runConfig(binary, ["updates.check", "false"], env, root);
    // An empty folder: the pages show a main folder with no model.
    await runConfig(binary, ["models.dir", models], env, root);

    child = spawn(binary, ["serve", "--control-port", "0", "--gateway-port", "0"], {
      env,
      cwd: root,
      stdio: ["ignore", "ignore", "pipe"],
    });
    child.stderr.on("data", (chunk) => {
      const lines = String(chunk).split(/\r?\n/);
      stderrTail = [...stderrTail, ...lines].slice(-40);
      errorLines = [...errorLines, ...lines.filter((line) => /level=ERROR/.test(line))];
    });
    child.once("exit", (code, signal) => {
      exited = { code, signal };
    });

    const runFile = join(root, "home", "run", "daemon.json");
    const deadline = Date.now() + STARTUP_LIMIT_MS;
    let origin = null;
    while (origin === null) {
      if (exited !== null) {
        throw new Error(`the daemon ended before it answered: exit code ${exited.code}: ${lastLines(stderrTail.join("\n"))}`);
      }
      if (Date.now() > deadline) throw new Error("the daemon did not write its run file in 30 seconds");
      try {
        origin = parseRunFile(await readFile(runFile, "utf8")).origin;
      } catch {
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
