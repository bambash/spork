import type { ReactNode } from "react";
import { useLocation } from "wouter";

import { useRetry, useSessionState } from "../api/provider";
import { StartingFrame } from "../pages/session/SessionFrame";
import {
  CodeRefusedPage,
  HTTPSRequiredPage,
  NotSporkPage,
  SignedOutPage,
  UnreachablePage,
  UnsupportedPage,
} from "../pages/session/SessionPages";
import { useT } from "../strings";
import { routeById } from "./routes";

/** Props of the gate. */
export interface SessionGateProps {
  /** The workbench, shown while the browser holds a session. */
  readonly children: ReactNode;
  /** The address of the page, as the pages name it. A test gives its own. */
  readonly host?: string;
}

/**
 * Shows the workbench while the browser holds a session, and the page for
 * the state otherwise. A short break, such as a restart of the daemon, keeps
 * the workbench: the masthead says that live updates are paused.
 *
 * The gallery needs no session, so a contributor can open it without a
 * daemon.
 */
export function SessionGate({ children, host = window.location.host }: SessionGateProps) {
  const t = useT();
  const state = useSessionState();
  const retry = useRetry();
  const [location] = useLocation();

  if (location === routeById("gallery")?.path) {
    return children;
  }
  switch (state.kind) {
    case "signedIn":
      return children;
    case "starting":
      return <StartingFrame label={t("gate.checking")} />;
    case "signedOut":
      return state.reason === "codeRefused" ? <CodeRefusedPage /> : <SignedOutPage reason={state.reason} host={host} />;
    case "unreachable":
      return <UnreachablePage host={host} onRetry={retry} />;
    case "notSpork":
      return <NotSporkPage host={host} onRetry={retry} />;
    case "httpsRequired":
      return <HTTPSRequiredPage />;
    case "unsupported":
      return <UnsupportedPage />;
  }
}
