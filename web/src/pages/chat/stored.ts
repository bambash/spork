// The mapping between the exchanges of the page and the messages of a stored
// conversation. The raw text of a reply is stored, so a reload splits the
// thinking out of it again, exactly as the page did before the reload.

import {
  ConversationEndedCut,
  ConversationEndedDone,
  ConversationEndedFailed,
  ConversationEndedLength,
  ConversationEndedStopped,
  ConversationRoleAssistant,
  ConversationRoleUser,
  type Conversation,
  type ConversationMessage,
} from "../../api/types.gen";
import type { ChatOutcome } from "./chatStream";
import type { Exchange } from "./exchange";

/** The longest title that the page makes from a message, in characters. */
export const TITLE_LENGTH = 60;

/** The longest title that the daemon keeps, in code points. */
export const TITLE_LIMIT = 200;

/** Replaces each control character with a space, and trims both ends. A typed title becomes one that the daemon keeps. */
export function cleanTitle(title: string): string {
  return title.replace(/\p{Cc}/gu, " ").trim();
}

/** The reason a cleaned title cannot be saved, or null when it can. */
export function titleProblem(title: string): "empty" | "tooLong" | null {
  if (title === "") {
    return "empty";
  }
  return Array.from(title).length > TITLE_LIMIT ? "tooLong" : null;
}

const CONVERSATION_ID = /^c-[0-9a-f]{16}$/;

/** Reports whether an ID has the form that the daemon gives a conversation. Other IDs never reach a request. */
export function isConversationId(id: string): boolean {
  return CONVERSATION_ID.test(id);
}

/**
 * The title of a conversation, made from its first message. Line breaks and
 * control characters become spaces. A long title is cut at a word.
 */
export function titleOf(prompt: string, untitled: string): string {
  const flat = prompt.replace(/[\p{Cc}\s]+/gu, " ").trim();
  if (flat === "") {
    return untitled;
  }
  const chars = Array.from(flat);
  if (chars.length <= TITLE_LENGTH) {
    return flat;
  }
  // The mark of the cut takes one character, so the head keeps 59.
  const head = chars.slice(0, TITLE_LENGTH - 1);
  const space = head.lastIndexOf(" ");
  const kept = space >= 30 ? head.slice(0, space) : head;
  return `${kept.join("")}…`;
}

// How a reply ended, as the daemon stores it. A done reply that stopped at its
// token limit keeps that reason, and the other done replies share one name.
function endedOf(outcome: ChatOutcome): string {
  switch (outcome.kind) {
    case "done":
      return outcome.finishReason === "length" ? ConversationEndedLength : ConversationEndedDone;
    case "stopped":
      return ConversationEndedStopped;
    case "cut":
      return ConversationEndedCut;
    case "failed":
      return ConversationEndedFailed;
  }
}

// The outcome of a stored reply. The daemon keeps no speed and no reason of a failure.
function outcomeOf(ended: string): ChatOutcome {
  switch (ended) {
    case ConversationEndedLength:
      return { kind: "done", finishReason: "length", speed: null };
    case ConversationEndedStopped:
      return { kind: "stopped" };
    case ConversationEndedCut:
      return { kind: "cut" };
    case ConversationEndedFailed:
      return { kind: "failed", error: null };
    default:
      return { kind: "done", finishReason: null, speed: null };
  }
}

// Reports whether the reply of an exchange is stored. A reply that still streams is not.
// Neither is one that stopped before its first word: its prompt alone reads back the same.
// A stopped reply without a prompt stays, or a save would drop the message.
function storesReply(exchange: Exchange): exchange is Exchange & { readonly outcome: ChatOutcome } {
  const { outcome, prompt, text, thinking } = exchange;
  if (outcome === "streaming") {
    return false;
  }
  return outcome.kind !== "stopped" || prompt === "" || text !== "" || thinking !== "";
}

/**
 * The messages to store for the exchanges. A prompt goes in before its reply.
 * A reply that still streams is not stored yet, so its prompt goes in alone.
 * A reply that stopped before its first word is not stored either.
 */
export function messagesOf(exchanges: readonly Exchange[]): ConversationMessage[] {
  const messages: ConversationMessage[] = [];
  for (const exchange of exchanges) {
    if (exchange.prompt !== "") {
      messages.push({ role: ConversationRoleUser, content: exchange.prompt, thinking: "", ended: "" });
    }
    if (!storesReply(exchange)) {
      continue;
    }
    messages.push({
      role: ConversationRoleAssistant,
      content: exchange.text,
      thinking: exchange.thinking,
      ended: endedOf(exchange.outcome),
    });
  }
  return messages;
}

/**
 * The model of a conversation: the name of the last reply that has one, or
 * an empty string. The daemon keeps one model for the whole conversation.
 * It skips a reply that is not stored, so the name always belongs to a stored reply.
 */
export function modelOf(exchanges: readonly Exchange[]): string {
  for (let index = exchanges.length - 1; index >= 0; index -= 1) {
    const exchange = exchanges[index];
    if (exchange !== undefined && storesReply(exchange) && exchange.modelName !== "") {
      return exchange.modelName;
    }
  }
  return "";
}

// A prompt without a reply, as the page shows an unanswered message.
function unanswered(id: number, prompt: string): Exchange {
  return { id, prompt, modelName: "", thinking: "", text: "", outcome: { kind: "stopped" }, restored: true };
}

/**
 * The exchanges of a stored conversation, with the IDs from firstId on. A
 * prompt without a reply becomes an unanswered exchange. A reply without a
 * prompt gets an empty prompt. Only the last reply names the model: the daemon
 * keeps no model for the others.
 */
export function exchangesOf(conversation: Conversation, firstId: number): Exchange[] {
  const exchanges: Exchange[] = [];
  let open: string | null = null;
  let lastReply = -1;
  for (const message of conversation.messages) {
    if (message.role === ConversationRoleUser) {
      if (open !== null) {
        exchanges.push(unanswered(firstId + exchanges.length, open));
      }
      open = message.content;
      continue;
    }
    lastReply = exchanges.length;
    exchanges.push({
      id: firstId + exchanges.length,
      prompt: open ?? "",
      modelName: "",
      thinking: message.thinking,
      text: message.content,
      outcome: outcomeOf(message.ended),
      restored: true,
    });
    open = null;
  }
  if (open !== null) {
    exchanges.push(unanswered(firstId + exchanges.length, open));
  }
  return exchanges.map((exchange, index) =>
    index === lastReply && conversation.model !== "" ? { ...exchange, modelName: conversation.model } : exchange,
  );
}
