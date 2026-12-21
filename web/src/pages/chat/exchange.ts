import type { ChatMessage } from "../../api/types.gen";
import { splitThinking, type ChatOutcome } from "./chatStream";

/** One message of the user and the reply to it. */
export interface Exchange {
  readonly id: number;
  /** The message of the user. */
  readonly prompt: string;
  /** The name of the model that writes the reply. */
  readonly modelName: string;
  /** The thinking that came in its own field of the stream. */
  readonly thinking: string;
  /** The text of the reply as it came. It may start with a <think> block. */
  readonly text: string;
  readonly outcome: ChatOutcome | "streaming";
}

/**
 * The messages of the next request. An exchange goes in only when its reply
 * has text: a reply without text would leave an empty turn, or two user
 * messages in a row. Thinking never goes back to the model.
 */
export function historyOf(exchanges: readonly Exchange[], next: string): ChatMessage[] {
  const messages: ChatMessage[] = [];
  for (const exchange of exchanges) {
    const { reply } = splitThinking(exchange.text);
    if (exchange.outcome === "streaming" || reply.trim() === "") {
      continue;
    }
    messages.push({ role: "user", content: exchange.prompt }, { role: "assistant", content: reply });
  }
  messages.push({ role: "user", content: next });
  return messages;
}
