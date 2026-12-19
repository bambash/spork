import { Fragment, useMemo, type ReactNode } from "react";

import { useT, type Translate } from "../../strings";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { parseBlocks, parseInline, type Block, type Inline } from "../chat/markdownParser";
import { cardSource, limitCard } from "./discoverData";
import styles from "./Discover.module.css";

/** Props of a model card. */
export interface ModelCardProps {
  /** The Markdown of the card, as the daemon passes it: text from the internet. */
  readonly text: string;
}

/**
 * A model card drawn from its Markdown with React elements only. The card is
 * text from the internet, so the renderer keeps to a safe subset: headings,
 * paragraphs, lists, quotes, code, tables, emphasis and rules.
 *
 * Nothing in a card can run or load. HTML is never read: a tag is dropped
 * and the text around it stays. An image shows as its alt text. A link
 * shows its text and its address as plain text, with no element that opens
 * it.
 */
export function ModelCard({ text }: ModelCardProps) {
  const t = useT();
  // The card is cut before any regular expression or parser reads it.
  const limited = useMemo(() => limitCard(text), [text]);
  const blocks = useMemo(() => parseBlocks(cardSource(limited.text)), [limited.text]);
  return (
    <>
      {limited.shortened ? <p className={styles.hint}>{t("discover.card.shortened")}</p> : null}
      <div className={styles.card}>{blocksOf(blocks, t)}</div>
    </>
  );
}

// The page title is the h1 and the section heading the h2, so a heading of
// the card starts at h3.
function headingTag(level: number): "h3" | "h4" | "h5" | "h6" {
  return level <= 1 ? "h3" : level === 2 ? "h4" : level === 3 ? "h5" : "h6";
}

function blocksOf(blocks: readonly Block[], t: Translate): ReactNode[] {
  return blocks.map((block, index) => {
    switch (block.kind) {
      case "heading": {
        const Tag = headingTag(block.level);
        return (
          <Tag key={index} className={styles.cardHeading}>
            {inlineOf(parseInline(block.text), t)}
          </Tag>
        );
      }
      case "paragraph":
        return <p key={index}>{inlineOf(parseInline(block.text), t)}</p>;
      case "code":
        return (
          <pre key={index} className={styles.cardCode}>
            <code>{block.text}</code>
          </pre>
        );
      case "quote":
        return (
          <blockquote key={index} className={styles.cardQuote}>
            {blocksOf(block.children, t)}
          </blockquote>
        );
      case "list": {
        const items = block.items.map((item, at) => <li key={at}>{blocksOf(item, t)}</li>);
        return block.ordered ? (
          <ol key={index} className={styles.cardList} start={block.start}>
            {items}
          </ol>
        ) : (
          <ul key={index} className={styles.cardList}>
            {items}
          </ul>
        );
      }
      case "table":
        return (
          <Table key={index} caption={t("discover.card.table")}>
            <THead>
              <TR>
                {block.head.map((cell, column) => (
                  <TH key={column}>{inlineOf(parseInline(cell), t)}</TH>
                ))}
              </TR>
            </THead>
            <TBody>
              {block.rows.map((row, at) => (
                <TR key={at}>
                  {row.map((cell, column) => (
                    <TD key={column}>{inlineOf(parseInline(cell), t)}</TD>
                  ))}
                </TR>
              ))}
            </TBody>
          </Table>
        );
      case "rule":
        return <hr key={index} className={styles.cardRule} />;
    }
  });
}

function inlineOf(parts: readonly Inline[], t: Translate): ReactNode[] {
  return parts.map((part, index) => {
    switch (part.kind) {
      case "text":
        return <Fragment key={index}>{part.text}</Fragment>;
      case "code":
        return (
          <code key={index} className={styles.cardInlineCode}>
            {part.text}
          </code>
        );
      case "strong":
        return <strong key={index}>{inlineOf(part.children, t)}</strong>;
      case "em":
        return <em key={index}>{inlineOf(part.children, t)}</em>;
      case "del":
        return <del key={index}>{inlineOf(part.children, t)}</del>;
      case "link":
        // A link stays text: the reader sees where it goes, and nothing opens it.
        return (
          <span key={index}>
            {inlineOf(part.children, t)}{" "}
            <span className={styles.cardAddress}>{t("discover.card.address", { address: part.href })}</span>
          </span>
        );
    }
  });
}
