import { useRef, useState, type FormEvent } from "react";

import type { PasswordOutcome } from "../../api/session";
import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Notice } from "../../ui/Notice";
import { TextField } from "../../ui/TextField";
import { isLoopbackHost, usePasswordSignInOn, useSignInWithPassword } from "./signIn";
import styles from "./SessionPages.module.css";

/** Why the last try did not sign in. */
type Problem = Exclude<PasswordOutcome, { kind: "signedIn" }> | { readonly kind: "empty" };

/** Props of the form. */
export interface SignInFormProps {
  /** The address of the page, such as "192.0.2.10:7776". */
  readonly host: string;
}

/**
 * The password form of the sign-in page. It shows only when the daemon takes
 * a password. On an address of the network it says first that the
 * connection is not encrypted. The field is emptied after each try, so the
 * password stays on the page no longer than needed.
 */
export function SignInForm({ host }: SignInFormProps) {
  const t = useT();
  const on = usePasswordSignInOn();
  const signIn = useSignInWithPassword();
  const [password, setPassword] = useState("");
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<Problem | null>(null);
  // A second submit in the same turn finds this set, before the state renders.
  const inFlight = useRef(false);

  if (!on) {
    return null;
  }

  const onSubmit = (event: FormEvent<HTMLFormElement>): void => {
    event.preventDefault();
    if (pending || inFlight.current) {
      return;
    }
    if (password === "") {
      setProblem({ kind: "empty" });
      return;
    }
    inFlight.current = true;
    setPending(true);
    setProblem(null);
    void signIn(password).then((outcome) => {
      inFlight.current = false;
      setPending(false);
      setPassword("");
      if (outcome.kind !== "signedIn") {
        setProblem(outcome);
      }
    });
  };

  let message: string | undefined;
  switch (problem?.kind) {
    case "empty":
      message = t("gate.password.empty");
      break;
    case "refused":
      message = t("gate.password.refused");
      break;
    case "tooMany":
      message = t("gate.password.tooMany", { seconds: String(problem.retryAfterSeconds) });
      break;
    case "busy":
      message = t("gate.password.busy");
      break;
    case "noAnswer":
      message = t("gate.password.noAnswer");
      break;
    case "notSpork":
      message = t("gate.password.notSpork");
      break;
    default:
      message = undefined;
  }

  return (
    <form className={styles.signIn} onSubmit={onSubmit} noValidate>
      {isLoopbackHost(host) ? null : (
        <Notice kind="caution" title={t("gate.password.plainHttp.title")}>
          {t("gate.password.plainHttp.body")}
        </Notice>
      )}
      <TextField
        label={t("gate.password.label")}
        type="password"
        autoComplete="current-password"
        value={password}
        onChange={(event) => setPassword(event.target.value)}
      />
      {message !== undefined ? <Notice kind="failure" live title={message} /> : null}
      <div className={styles.retry}>
        <Button type="submit" variant="primary" busy={pending}>
          {t("action.signIn")}
        </Button>
      </div>
    </form>
  );
}
