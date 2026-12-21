import { useLocation } from "wouter";

import { useT } from "../../strings";
import { Button } from "../../ui/Button";
import { Notice } from "../../ui/Notice";
import { Section } from "../../ui/Section";
import type { FirstStepsView } from "../home/firstStepsData";
import { messageOf } from "../serve/messages";
import { inviteShows, markDismissed, useSaveSetupState, useSetupState } from "./setupState";
import styles from "./Setup.module.css";

/**
 * The invite to setup on Home: a title, one line, Start setup and Not now.
 * Start setup is the one primary button of Home: the checklist below it has
 * links only. Not now saves the choice on the daemon, so the invite leaves
 * on every device. A failed save says so, and the invite stays.
 */
export function SetupInvite({ view }: { readonly view: FirstStepsView }) {
  const t = useT();
  const [, navigate] = useLocation();
  const saved = useSetupState();
  const save = useSaveSetupState();
  if (!inviteShows(view, saved.data)) {
    return null;
  }
  return (
    <Section title={t("setup.invite.title")}>
      <p className={styles.text}>{t("setup.invite.line")}</p>
      {save.isError ? (
        <Notice kind="failure" live title={t("setup.save.failed")}>
          {messageOf(t, save.error)}
        </Notice>
      ) : null}
      <div className={styles.actions}>
        <Button variant="primary" onClick={() => navigate("/setup")}>
          {t("setup.invite.start")}
        </Button>
        <Button onClick={() => save.mutate(markDismissed)}>{t("setup.invite.notNow")}</Button>
      </div>
    </Section>
  );
}
