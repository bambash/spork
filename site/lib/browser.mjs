// A headless Edge or Chrome, driven over the DevTools protocol with the
// WebSocket of Node. It runs with a fresh profile in a temporary folder, so it
// never touches the user's browser. The debugging port is picked by the system.

import { spawn } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";

function candidates() {
  const list = [process.env.SITE_BROWSER];
  for (const base of [process.env["ProgramFiles(x86)"], process.env.ProgramFiles, process.env.LOCALAPPDATA]) {
    if (base) {
      list.push(join(base, "Microsoft", "Edge", "Application", "msedge.exe"));
      list.push(join(base, "Google", "Chrome", "Application", "chrome.exe"));
    }
  }
  list.push("/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/microsoft-edge");
  return list.filter(Boolean);
}

/** Returns the path of a Chromium browser, or throws. */
export function findBrowser() {
  const found = candidates().find((path) => existsSync(path));
  if (!found) throw new Error("no Edge or Chrome found: set SITE_BROWSER to the path of the program");
  return found;
}

/** Opens a WebSocket to the address and resolves when it is open. */
function openSocket(url) {
  const socket = new WebSocket(url);
  return new Promise((done, fail) => {
    socket.onopen = () => done(socket);
    socket.onerror = () => fail(new Error("cannot connect to the browser"));
  });
}

/**
 * Ends the browser process, if it still runs, and removes the profile folder.
 * The helper made the folder, so it is the only one that removes it.
 */
async function endBrowser(child, profile) {
  // A process that never started has no pid, and it emits no exit event.
  if (child.pid !== undefined && child.exitCode === null && child.signalCode === null) {
    const exited = once(child, "exit");
    child.kill();
    await exited;
  }
  rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
}

/**
 * Opens a headless browser with one page. Close it when done.
 *
 * The `browser`, `start` and `connect` parameters let a test replace the
 * program, the process start and the connection. They default to the real ones.
 */
export async function openBrowser({ browser = findBrowser(), start = spawn, connect = openSocket } = {}) {
  const profile = mkdtempSync(join(tmpdir(), "spork-site-browser-"));
  const child = start(
    browser,
    [
      "--headless",
      "--remote-debugging-port=0",
      `--user-data-dir=${profile}`,
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-extensions",
      "--disable-sync",
      "--disable-background-networking",
      "--disable-component-update",
      "--hide-scrollbars",
      "--mute-audio",
      "about:blank",
    ],
    { stdio: ["ignore", "ignore", "pipe"] },
  );
  // Once the browser started, every failure below ends it and removes the
  // profile before the error goes on. The first error is the one thrown.
  let stop = null;
  const shutdown = () => (stop ??= endBrowser(child, profile));
  let socket = null;
  try {
    // The last lines of the browser's stderr. They say why the port did not open.
    let tail = "";
    child.stderr.setEncoding("utf8");
    child.stderr.on("data", (chunk) => {
      tail = (tail + chunk).slice(-2000);
    });
    const portFile = join(profile, "DevToolsActivePort");
    let lines = null;
    for (let i = 0; i < 150 && lines === null; i++) {
      if (existsSync(portFile)) {
        const parts = readFileSync(portFile, "utf8").trim().split(/\r?\n/);
        if (parts.length >= 2) lines = parts;
      }
      if (lines === null) await sleep(100);
    }
    if (lines === null) {
      throw new Error(
        `the browser ${browser} did not open its debugging port` + (tail.trim() ? `:\n${tail.trim()}` : ""),
      );
    }
    socket = await connect(`ws://127.0.0.1:${lines[0].trim()}${lines[1].trim()}`);
    let next = 1;
    const waiting = new Map();
    socket.onmessage = (event) => {
      const message = JSON.parse(String(event.data));
      const entry = message.id ? waiting.get(message.id) : undefined;
      if (!entry) return;
      waiting.delete(message.id);
      if (message.error) entry.fail(new Error(message.error.message));
      else entry.done(message.result);
    };
    const send = (method, params = {}, sessionId = undefined) =>
      new Promise((done, fail) => {
        const id = next++;
        waiting.set(id, { done, fail });
        socket.send(JSON.stringify({ id, method, params, ...(sessionId ? { sessionId } : {}) }));
      });
    const { targetId } = await send("Target.createTarget", { url: "about:blank" });
    const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
    const page = (method, params = {}) => send(method, params, sessionId);
    await page("Page.enable");
    await page("Runtime.enable");

    const evaluate = async (expression, awaitPromise = false) => {
      const answer = await page("Runtime.evaluate", { expression, returnByValue: true, awaitPromise });
      if (answer.exceptionDetails) throw new Error(`the page script failed: ${answer.exceptionDetails.text}`);
      return answer.result.value;
    };

    return {
      evaluate,
      /** Sets the window and the media features, then loads the address. */
      async open(url, { width, height, scale = 1, scheme = "light", reducedMotion = true }) {
        await page("Emulation.setDeviceMetricsOverride", { width, height, deviceScaleFactor: scale, mobile: false });
        await page("Emulation.setEmulatedMedia", {
          media: "screen",
          features: [
            { name: "prefers-color-scheme", value: scheme },
            { name: "prefers-reduced-motion", value: reducedMotion ? "reduce" : "no-preference" },
          ],
        });
        // Marks the old page, so a wait never reads it after the navigation.
        await evaluate("document.documentElement.setAttribute('data-stale', ''), true").catch(() => {});
        await page("Page.navigate", { url });
      },
      /** Waits until the expression is true on the new page. */
      async waitFor(expression, limitMs = 20000) {
        const guarded = `!document.documentElement.hasAttribute("data-stale") && (${expression})`;
        const start = Date.now();
        while (Date.now() - start < limitMs) {
          try {
            if (await evaluate(guarded)) return;
          } catch {
            // The page is still loading.
          }
          await sleep(200);
        }
        throw new Error(`timed out waiting for: ${expression}`);
      },
      /** Writes a PNG of the window, or of the whole page. */
      async screenshot(path, { fullPage = false } = {}) {
        const params = { format: "png" };
        if (fullPage) {
          const metrics = await page("Page.getLayoutMetrics");
          const size = metrics.cssContentSize ?? metrics.contentSize;
          params.clip = { x: 0, y: 0, width: Math.ceil(size.width), height: Math.ceil(size.height), scale: 1 };
          params.captureBeyondViewport = true;
        }
        const shot = await page("Page.captureScreenshot", params);
        writeFileSync(path, Buffer.from(shot.data, "base64"));
      },
      async close() {
        await send("Browser.close").catch(() => {});
        socket.close();
        await sleep(500);
        await shutdown();
      },
    };
  } catch (error) {
    socket?.close();
    // A failed clean-up does not hide the error that started it.
    await shutdown().catch(() => {});
    throw error;
  }
}
