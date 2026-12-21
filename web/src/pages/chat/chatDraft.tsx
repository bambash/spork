import { createContext, useContext, useMemo, useState, type ReactNode } from "react";

/** The draft of the chat box and the setter that changes it. */
export interface ChatDraft {
  readonly draft: string;
  readonly setDraft: (draft: string) => void;
}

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
 */
export function ChatDraftProvider({ ended, children }: ChatDraftProviderProps) {
  const [draft, setDraft] = useState("");
  // The change is taken during the render, so the page never draws the old draft
  // after the session has ended.
  const [seenEnded, setSeenEnded] = useState(ended);
  if (seenEnded !== ended) {
    setSeenEnded(ended);
    if (ended) {
      setDraft("");
    }
  }
  const value = useMemo(() => ({ draft, setDraft }), [draft]);
  return <DraftContext.Provider value={value}>{children}</DraftContext.Provider>;
}

/**
 * Returns the draft of the chat box. Without a provider above it, the draft
 * lives in the component and is lost when the component unmounts.
 */
export function useChatDraft(): ChatDraft {
  const shared = useContext(DraftContext);
  const [local, setLocal] = useState("");
  if (shared !== null) {
    return shared;
  }
  return { draft: local, setDraft: setLocal };
}
