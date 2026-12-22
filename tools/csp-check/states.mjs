// The sign-in states of the browser check. Each state opens the workbench in
// one way that the page shows a sign-in screen or a refusal, and names what
// the page must show. The data is here. check.mjs runs each state, and the
// decisions are in classify.mjs.
//
// A state holds a path, its ready check and the network errors that it
// expects. Its path is relative to the origin of the check. The query holds
// the theme and the state name, so that every open is a new document.

import { isPolicyFailure } from "./classify.mjs";

// The password of the check. It is invented, and it is not a secret.
export const PASSWORD = "invented-password-of-the-check";

/** A JavaScript check that the first heading of the page has the text. */
export const heading = (text) => `document.querySelector("h1")?.textContent.trim() === ${JSON.stringify(text)}`;

/** A JavaScript check that the page shows the password form. */
export const PASSWORD_FORM = `document.querySelector('form input[type="password"]') !== null`;

/**
 * The states, in the order that the check runs them. The rail is the
 * JavaScript check of the signed-in workbench, which check.mjs passes in.
 *
 * The order matters. The password state stores a session in the browser.
 * The second-run and ended states need that session, and their ready checks
 * fail without it. The code-refused and code states have no before, so they
 * see the fake as the states before them left it. The code state comes last
 * and leaves the browser signed in for the page checks.
 */
export function signInStates(rail) {
  return [
    {
      name: "signed-out",
      path: "/models",
      before: (fake) => {
        fake.password = null;
      },
      ready: `${heading("This browser is not signed in")} && !${PASSWORD_FORM} && location.pathname === "/models"`,
      expects: null,
    },
    {
      name: "code-refused",
      path: "/#code=not-a-code",
      ready: `${heading("This sign-in link did not work")} && location.hash === ""`,
      expects: /status of 401 /,
    },
    {
      name: "https-required",
      path: "/#code=not-a-code",
      before: (fake) => {
        fake.mode = "plainHttp";
      },
      ready: heading("Open Spork over HTTPS"),
      expects: /status of 403 /,
    },
    {
      name: "password",
      path: "/",
      before: (fake) => {
        fake.mode = "spork";
        fake.password = PASSWORD;
      },
      ready: PASSWORD_FORM,
      // One refused try, then the right one. The page signs in with the second.
      act: async (browser) => {
        await typePassword(browser, "invented-wrong-password");
        await browser.waitFor(`document.body.innerText.includes("Password refused")`, 10000);
        await typePassword(browser, PASSWORD);
        // A refused right password must fail this state, not a later one.
        await browser.waitFor(rail, 10000);
      },
      expects: /status of 401 /,
    },
    {
      name: "second-run",
      path: "/",
      before: (fake) => {
        fake.restart();
      },
      ready: rail,
      expects: /status of 401 /,
    },
    {
      name: "unreachable",
      path: "/",
      before: (fake) => {
        fake.mode = "down";
      },
      ready: heading("Spork does not answer"),
      // The fake answers no request, so the browser logs an empty response.
      expects: /net::ERR_EMPTY_RESPONSE/,
    },
    {
      name: "not-spork",
      path: "/",
      before: (fake) => {
        fake.mode = "impostor";
      },
      ready: heading("Another program answers at this address"),
      expects: null,
    },
    {
      name: "ended",
      path: "/",
      before: (fake) => {
        fake.mode = "spork";
        fake.sessions.clear();
      },
      ready: heading("Your session ended"),
      expects: /status of 401 /,
    },
    {
      name: "code",
      path: (fake) => `/#code=${fake.newCode()}`,
      ready: `${rail} && location.hash === ""`,
      expects: null,
    },
  ];
}

/**
 * The states of a daemon that is not a demo. Its sign-in has no password, so
 * the page is the signed-out page, and no state sets a fake. The code-refused
 * state sends a code that the daemon does not know. The login address of the
 * daemon is opened by check.mjs, after these states.
 */
export function realDaemonStates() {
  return [
    {
      name: "signed-out",
      path: "/models",
      ready: `${heading("This browser is not signed in")} && !${PASSWORD_FORM} && location.pathname === "/models"`,
      expects: null,
    },
    {
      name: "code-refused",
      path: "/#code=not-a-code",
      ready: `${heading("This sign-in link did not work")} && location.hash === ""`,
      expects: /status of 401 /,
    },
  ];
}

/**
 * Types the password into the sign-in form, and submits it. The native value
 * setter is the one that React reads. The text and the submit are two calls,
 * so that the page renders between them.
 */
async function typePassword(browser, text) {
  await browser.evaluate(`(() => {
    const input = document.querySelector('form input[type="password"]');
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(input, ${JSON.stringify(text)});
    input.dispatchEvent(new Event("input", { bubbles: true }));
    return true;
  })()`);
  await browser.evaluate(`(() => {
    document.querySelector('form input[type="password"]').form.requestSubmit();
    return true;
  })()`);
}

/** The address of a state: the origin, the path with the query before the fragment, and the state name in the query. */
export function stateAddress(origin, state, fake = null) {
  const raw = typeof state.path === "function" ? state.path(fake) : state.path;
  const [path, fragment] = raw.split("#", 2);
  const separator = path.includes("?") ? "&" : "?";
  const query = `${path}${separator}theme=linen&state=${state.name}`;
  return fragment === undefined ? `${origin}${query}` : `${origin}${query}#${fragment}`;
}

/**
 * Drops the network errors that the state expects, and nothing else. A policy
 * violation is never dropped, even when its text matches. Exceptions and
 * console errors are kept. With no expectation, nothing is dropped.
 */
export function stateFailures(failures, expects) {
  if (expects === null) return [...failures];
  return failures.filter((failure) => {
    if (isPolicyFailure(failure)) return true;
    if (failure.kind !== "log" || failure.source !== "network") return true;
    return !expects.test(String(failure.text ?? ""));
  });
}
