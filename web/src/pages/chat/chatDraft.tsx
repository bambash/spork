import { createContext, useContext, useMemo, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";

import type { ConversationSettings } from "../../api/types.gen";
import { NO_SETTINGS } from "./chatSettings";
import type { ChosenModel } from "./ModelChoice";

/** The draft of the chat box and the setter that changes it. */
export interface ChatDraft {
  readonly draft: string;
  readonly setDraft: (draft: string) => void;
  /** What a person set in a conversation that has no message yet. */
  readonly newChat: NewChat;
  readonly setNewChat: Dispatch<SetStateAction<NewChat>>;
}

/** What a person set in a conversation that has no message yet. The daemon does not hold it. */
export interface NewChat {
  readonly settings: ConversationSettings;
  /** The model that the person chose, or null for the choice of the page. */
  readonly chosen: ChosenModel | null;
}

/** A conversation without a message in which nothing was set. */
export const NO_NEW_CHAT: NewChat = { settings: NO_SETTINGS, chosen: null };

const DraftContext = createContext<ChatDraft | null>(null);

/** Props of the draft provider. */
export interface ChatDraftProviderProps {
  /**
   * True while the session has ended. The draft is then emptied. The page is
   * not drawn while the session has ended, so the draft must not wait there.
   */
  readonly ended: boolean;
  readonly children: ReactNode;
}

/**
 * Holds the draft of the chat box for the life of the tab, so a change of page
 * keeps it. The draft lives in React state only. It is never written to
 * storage, the URL or a request. A reload starts with an empty draft.
 * The settings and the model of a new conversation live in React state only, too.
 */
export function ChatDraftProvider({ ended, children }: ChatDraftProviderProps) {
  const [draft, setDraft] = useState("");
  const [newChat, setNewChat] = useState(NO_NEW_CHAT);
  // While the session has ended, both values stay empty. A page that unmounts in the same update may
  // write them in its cleanup, and this check then empties them again. NO_NEW_CHAT is compared by identity.
  if (ended && (draft !== "" || newChat !== NO_NEW_CHAT)) {
    setDraft("");
    setNewChat(NO_NEW_CHAT);
  }
  const value = useMemo(() => ({ draft, setDraft, newChat, setNewChat }), [draft, newChat]);
  return <DraftContext.Provider value={value}>{children}</DraftContext.Provider>;
}

/**
 * Returns the draft of the chat box. Without a provider above it, the draft
 * lives in the component and is lost when the component unmounts.
 */
export function useChatDraft(): ChatDraft {
  const shared = useContext(DraftContext);
  const [local, setLocal] = useState("");
  const [localNewChat, setLocalNewChat] = useState(NO_NEW_CHAT);
  if (shared !== null) {
    return shared;
  }
  return { draft: local, setDraft: setLocal, newChat: localNewChat, setNewChat: setLocalNewChat };
}
