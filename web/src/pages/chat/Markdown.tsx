import { Fragment, memo, useMemo, useState, type CSSProperties, type ReactNode } from "react";

import { useT } from "../../strings";
import { Link } from "../../ui/Link";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { CodeBlock } from "./CodeBlock";
import { parseInline, type Align, type Block, type Inline } from "./markdownParser";
import { ReplyReader } from "./replyReader";
import styles from "./Markdown.module.css";

/** Props of a reply drawn from its Markdown. */
export interface MarkdownProps {
  /** The text of the reply. It may still stream. */
  readonly text: string;
}

/**
 * A reply drawn from its Markdown, with React elements only. Raw HTML in the
 * reply stays text. A link opens in a new tab without the opener, and only
 * an http, https or mailto address becomes a link.
 */
export function Markdown({ text }: MarkdownProps) {
  // The reader keeps the blocks that cannot change, so a growing reply is read
  // again only from its open block on.
  const [reader] = useState(() => new ReplyReader());
  const blocks = useMemo(() => reader.update(text), [reader, text]);
  return (
    <div className={styles.markdown}>
      {blocks.map((block, index) => (
        <BlockView key={index} block={block} />
      ))}
    </div>
  );
}

/**
 * One top-level block. A block that does not change keeps its object, so the
 * memo skips it, and its inline text is not parsed again.
 */
const BlockView = memo(function BlockView({ block }: { readonly block: Block }) {
  return <>{blocksOf([block])}</>;
});

// The page title is the h1 and the reply sits under it, so a heading of the
// reply starts at h3.
function headingTag(level: number): "h3" | "h4" | "h5" | "h6" {
  return level <= 1 ? "h3" : level === 2 ? "h4" : level === 3 ? "h5" : "h6";
}

function blocksOf(blocks: readonly Block[]): ReactNode[] {
  return blocks.map((block, index) => {
    switch (block.kind) {
      case "heading": {
        const Tag = headingTag(block.level);
        return (
          <Tag key={index} className={styles.heading}>
            {inlineOf(parseInline(block.text))}
          </Tag>
        );
      }
      case "paragraph":
        return <p key={index}>{inlineOf(parseInline(block.text))}</p>;
      case "code":
        return <CodeBlock key={index} code={block.text} language={block.lang} />;
      case "quote":
        return (
          <blockquote key={index} className={styles.quote}>
            {blocksOf(block.children)}
          </blockquote>
        );
      case "list": {
        const items = block.items.map((item, at) => <li key={at}>{blocksOf(item)}</li>);
        return block.ordered ? (
          <ol key={index} className={styles.list} start={block.start}>
            {items}
          </ol>
        ) : (
          <ul key={index} className={styles.list}>
            {items}
          </ul>
        );
      }
      case "table":
        return <ReplyTable key={index} align={block.align} head={block.head} rows={block.rows} />;
      case "rule":
        return <hr key={index} className={styles.rule} />;
    }
  });
}

function inlineOf(parts: readonly Inline[]): ReactNode[] {
  return parts.map((part, index) => {
    switch (part.kind) {
      case "text":
        return <Fragment key={index}>{part.text}</Fragment>;
      case "code":
        return (
          <code key={index} className={styles.code}>
            {part.text}
          </code>
        );
      case "strong":
        return <strong key={index}>{inlineOf(part.children)}</strong>;
      case "em":
        return <em key={index}>{inlineOf(part.children)}</em>;
      case "del":
        return <del key={index}>{inlineOf(part.children)}</del>;
      case "link":
        return (
          <Link key={index} href={part.href} external>
            {inlineOf(part.children)}
          </Link>
        );
    }
  });
}

interface ReplyTableProps {
  readonly align: readonly Align[];
  readonly head: readonly string[];
  readonly rows: readonly (readonly string[])[];
}

// The alignment of a column, as a style. A column without one keeps the table's own.
function alignStyle(align: Align | undefined): CSSProperties {
  return align ? { textAlign: align } : {};
}

function ReplyTable({ align, head, rows }: ReplyTableProps) {
  const t = useT();
  return (
    <Table caption={t("chat.reply.table")}>
      <THead>
        <TR>
          {head.map((cell, column) => (
            <TH key={column} style={alignStyle(align[column])}>
              {inlineOf(parseInline(cell))}
            </TH>
          ))}
        </TR>
      </THead>
      <TBody>
        {rows.map((row, at) => (
          <TR key={at}>
            {row.map((cell, column) => (
              <TD key={column} style={alignStyle(align[column])}>
                {inlineOf(parseInline(cell))}
              </TD>
            ))}
          </TR>
        ))}
      </TBody>
    </Table>
  );
}
