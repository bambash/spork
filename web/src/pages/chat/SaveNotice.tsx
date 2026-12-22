import type { ReactNode } from "react";

import { useT, type StringKey } from "../../strings";
import { Button } from "../../ui/Button";
import { Link } from "../../ui/Link";
import { Notice, type NoticeKind } from "../../ui/Notice";
import type { SaveTrouble } from "./chatSession";

/** Props of the notice of a save that did not go through. */
export interface SaveNoticeProps {
  readonly trouble: SaveTrouble;
  /** True while a reply streams: the buttons wait until it ends. */
  readonly streaming: boolean;
  /** True while the conversation loads again: the load button shows it is busy. */
  readonly reloading: boolean;
  /** True while a write runs. Loading again waits for it. */
  readonly writing: boolean;
  readonly onLoadAgain: () => void;
  readonly onSaveAgain: () => void;
  readonly onKeepAsNew: () => void;
}

// The kind of the notice, and its two lines, by the kind of the trouble.
const texts: Record<SaveTrouble["kind"], { kind: NoticeKind; title: StringKey; body?: StringKey }> = {
  changed: { kind: "caution", title: "chat.save.changed.title", body: "chat.save.changed.body" },
  deleted: { kind: "caution", title: "chat.save.deleted.title", body: "chat.save.deleted.body" },
  full: { kind: "failure", title: "chat.save.full.title", body: "chat.save.full.body" },
  tooLarge: { kind: "caution", title: "chat.save.tooLarge.title", body: "chat.save.tooLarge.body" },
  off: { kind: "info", title: "chat.save.off.title", body: "chat.save.off.body" },
  failed: { kind: "failure", title: "chat.save.failed.title" },
};

/** The notice of a refused save. The messages stay on the page; the buttons say what the person can do next. */
export function SaveNotice({
  trouble,
  streaming,
  reloading,
  writing,
  onLoadAgain,
  onSaveAgain,
  onKeepAsNew,
}: SaveNoticeProps) {
  const t = useT();
  const text = texts[trouble.kind];
  let actions: ReactNode = null;
  switch (trouble.kind) {
    case "changed":
      // Keeping the page as a new conversation saves the newest reply, which loading again would drop.
      actions = (
        <>
          <Button size="small" disabled={streaming || writing} busy={reloading} onClick={onLoadAgain}>
            {t("action.loadConversationAgain")}
          </Button>
          <Button size="small" disabled={streaming || reloading} onClick={onKeepAsNew}>
            {t("action.keepAsNew")}
          </Button>
        </>
      );
      break;
    case "deleted":
      actions = (
        <Button size="small" disabled={streaming} onClick={onKeepAsNew}>
          {t("action.keepAsNew")}
        </Button>
      );
      break;
    case "full":
    case "failed":
      actions = (
        <Button size="small" disabled={streaming} onClick={onSaveAgain}>
          {t("action.saveAgain")}
        </Button>
      );
      break;
    case "off":
      actions = <Link href="/settings">{t("action.openSettings")}</Link>;
      break;
    case "tooLarge":
      actions = null;
      break;
  }
  return (
    <Notice kind={text.kind} live title={t(text.title)} actions={actions}>
      {text.body === undefined ? null : t(text.body)}
      {trouble.kind === "changed" && trouble.error !== null ? <p>{t("chat.save.loadFailed")}</p> : null}
    </Notice>
  );
}
