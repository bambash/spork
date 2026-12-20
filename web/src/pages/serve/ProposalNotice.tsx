import {
  ProposalMachineUnknown,
  ProposalModelUnreadable,
  ProposalNoRule,
  ProposalNotSpark,
  ProposalProposed,
  type ModelSettingsResponse,
} from "../../api/types.gen";
import { useT, type StringKey } from "../../strings";
import { Button } from "../../ui/Button";
import { Notice } from "../../ui/Notice";
import { useIgnoreProposal } from "./fleet";
import styles from "./SettingsPanel.module.css";

/** Props of the proposal of the settings panel. */
export interface ProposalNoticeProps {
  /** The settings of the model, with what Spork proposes. */
  readonly settings: ModelSettingsResponse;
  /** Returns the text of an error of the change, for people. */
  readonly describeError: (error: unknown) => string;
  /** Puts the proposed values into the fields of the form. It saves and loads nothing. */
  readonly onUse: () => void;
}

// Why Spork proposes nothing, by the status of the proposal.
const WHY_NONE: Readonly<Record<string, StringKey>> = {
  [ProposalNoRule]: "serve.proposal.noRule",
  [ProposalNotSpark]: "serve.proposal.notSpark",
  [ProposalMachineUnknown]: "serve.proposal.machineUnknown",
  [ProposalModelUnreadable]: "serve.proposal.modelUnreadable",
};

/**
 * What Spork proposes for the launch settings of a model on this machine:
 * whether a load uses it, one action that puts it into the fields and one
 * that ignores it; or one sentence that says why there is none. Each field
 * shows its own proposed value and the reason (hintOf).
 */
export function ProposalNotice({ settings, describeError, onUse }: ProposalNoticeProps) {
  const t = useT();
  const choose = useIgnoreProposal();
  const { proposal } = settings;
  const change = (ignored: boolean): void => {
    if (!choose.isPending) {
      choose.mutate({ model: settings.model, ignored });
    }
  };
  const failed = choose.isError ? (
    <Notice kind="failure" live title={t("serve.proposal.changeFailed")}>
      {describeError(choose.error)}
    </Notice>
  ) : null;

  if (proposal.status !== ProposalProposed) {
    const why = WHY_NONE[proposal.status];
    return why === undefined ? null : <p className={styles.quiet}>{t(why)}</p>;
  }
  if (proposal.ignored) {
    return (
      <div className={styles.proposal}>
        <Notice
          kind="info"
          title={t("serve.proposal.ignored")}
          actions={
            <Button variant="quiet" busy={choose.isPending} onClick={() => change(false)}>
              {t("serve.proposal.showAgain")}
            </Button>
          }
        >
          {t("serve.proposal.ignoredBody")}
        </Notice>
        {failed}
      </div>
    );
  }
  return (
    <div className={styles.proposal}>
      <Notice
        kind="info"
        title={t("serve.proposal.title")}
        actions={
          <>
            <Button variant="quiet" busy={choose.isPending} onClick={() => change(true)}>
              {t("serve.proposal.ignore")}
            </Button>
            <Button disabled={choose.isPending} onClick={onUse}>
              {t("serve.proposal.use")}
            </Button>
          </>
        }
      >
        {t(proposal.applies ? "serve.proposal.applies" : "serve.proposal.savedFirst")}
      </Notice>
      {failed}
    </div>
  );
}
