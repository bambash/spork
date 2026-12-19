import { useEffect } from "react";

import { Brand } from "./Brand";
import { Controls } from "./Controls";
import { Display } from "./Display";
import { Foundations } from "./Foundations";
import styles from "./Gallery.module.css";
import { Kitchen } from "./Kitchen";

const sections = [
  ["colour", "Colour"],
  ["contrast", "Contrast"],
  ["type", "Type"],
  ["measures", "Measures"],
  ["mark", "Mark"],
  ["icons", "Icons"],
  ["buttons", "Buttons and links"],
  ["fields", "Fields"],
  ["choices", "Choices"],
  ["labels", "Labels"],
  ["surfaces", "Surfaces and lists"],
  ["tables", "Tables and tabs"],
  ["notices", "Notices and dialogs"],
  ["pass", "The pass and tickets"],
  ["plate", "The plate and meters"],
  ["grade", "Grade card"],
] as const;

/**
 * The living reference of the design system: every token, the type scale,
 * the mark, the icons, and every component in every state, in the theme in
 * use. It is not in the navigation. Its address is /_gallery.
 *
 * It ships in the release, so its first lines say that its models, engines
 * and readings are sample data. The tables of tokens and icons show what
 * ships.
 */
export default function Gallery() {
  // The gallery loads after the address does, so the browser finds no target
  // for a link to a section. This takes the reader there once the page is up.
  useEffect(() => {
    const id = window.location.hash.slice(1);
    if (id) {
      document.getElementById(id)?.scrollIntoView();
    }
  }, []);

  return (
    <div className={styles.gallery}>
      <div className={styles.top}>
        <p className={styles.sample}>
          Every model, engine and reading on this page is sample data. Nothing here is read from
          this machine.
        </p>
        <nav aria-label="Sections of the gallery" className={styles.index}>
          <ul>
            {sections.map(([id, title]) => (
              <li key={id}>
                <a href={`#${id}`}>{title}</a>
              </li>
            ))}
          </ul>
        </nav>
      </div>
      <Foundations />
      <Brand />
      <Controls />
      <Display />
      <Kitchen />
    </div>
  );
}
