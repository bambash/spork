// What the model list leaves out of the model folders, and a slow folder: one quiet line and one closed list.

import { UnlistedChanging, UnlistedIncomplete, UnlistedLink, UnlistedRedirect, UnlistedUnreadable, type UnlistedEntry } from "../../api/types.gen";
import { useT, type StringKey, type Translate } from "../../strings";
import { Disclosure } from "../../ui/Disclosure";
import { formatAmount } from "../../ui/format";
import { useLibraryNotes } from "./library";
import styles from "./LibraryNotes.module.css";

/** The text of each reason that the daemon names. A reason that is not here gets the general text. */
const REASON_KEYS: ReadonlyMap<string, StringKey> = new Map<string, StringKey>([
  [UnlistedLink, "models.unlisted.link"],
  [UnlistedRedirect, "models.unlisted.redirect"],
  [UnlistedChanging, "models.unlisted.changing"],
  [UnlistedIncomplete, "models.unlisted.incomplete"],
  [UnlistedUnreadable, "models.unlisted.unreadable"],
]);

/** Returns the text of the reason of an item. A reason that this page does not know reads as a general text. */
function reasonText(t: Translate, entry: UnlistedEntry): string {
  const key = REASON_KEYS.get(entry.reason);
  return key === undefined ? t("models.unlisted.unknown") : t(key);
}

/**
 * The notes under the library. It shows nothing while the notes are read,
 * when they cannot be read, and when there is nothing to say. The names are
 * text: a name of a file is never read as markup.
 */
export function LibraryNotes() {
  const t = useT();
  const notes = useLibraryNotes();
  if (!notes.isSuccess) {
    return null;
  }
  const { unlisted, unlisted_count: count, slow_folders: slow } = notes.data;
  if (slow.length === 0 && count === 0) {
    return null;
  }
  // The folder of an item shows only when the items come from more than one model folder.
  const folders = new Set(unlisted.map((entry) => entry.folder));
  const more = count - unlisted.length;
  const label = count === 1 ? t("models.unlisted.one") : t("models.unlisted.other", { count: formatAmount(count) });
  return (
    <div className={styles.notes}>
      {slow.length > 0 ? <p className={styles.quiet}>{t("models.slowFolder.line")}</p> : null}
      {count > 0 ? (
        <Disclosure label={label} lazy>
          <ul className={styles.list} aria-label={t("models.unlisted.caption")}>
            {unlisted.map((entry) => (
              <li key={`${entry.folder}\n${entry.name}`} className={styles.item}>
                <span className={styles.name}>{entry.name}</span>
                {folders.size > 1 ? (
                  <span className={styles.folder}>{t("models.unlisted.folder", { folder: entry.folder })}</span>
                ) : null}
                <span className={styles.reason}>{reasonText(t, entry)}</span>
              </li>
            ))}
          </ul>
          {more > 0 ? <p className={styles.quiet}>{t("models.unlisted.more", { count: formatAmount(more) })}</p> : null}
        </Disclosure>
      ) : null}
    </div>
  );
}
