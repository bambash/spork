import { useMeta } from "../../api/provider";
import { SporkUpdateLink } from "../../notify/SporkUpdateLink";
import { useT } from "../../strings";
import { LeaderList } from "../../ui/LeaderList";
import { Link } from "../../ui/Link";
import { Section } from "../../ui/Section";
import { Table, TBody, TD, TH, THead, TR } from "../../ui/Table";
import { cublas, engines, programComponents, spork, workbenchComponents, type Component } from "./notices";
import styles from "./About.module.css";

interface ComponentTableProps {
  readonly caption: string;
  readonly components: readonly Component[];
}

/** A table of components with their versions and licences. */
function ComponentTable({ caption, components }: ComponentTableProps) {
  const t = useT();
  return (
    <Table caption={caption} showCaption>
      <THead>
        <TR>
          <TH>{t("about.components.name")}</TH>
          <TH>{t("about.components.version")}</TH>
          <TH>{t("about.components.licence")}</TH>
        </TR>
      </THead>
      <TBody>
        {components.map((component) => (
          <TR key={`${component.name}@${component.version}`}>
            <TD mono>{component.name}</TD>
            <TD mono>{component.version}</TD>
            <TD mono>{component.licence}</TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}

/** The licence texts of the components, one disclosure each. */
function LicenceTexts({ components }: { readonly components: readonly Component[] }) {
  const t = useT();
  return (
    <>
      {components.map((component) => (
        <details key={`${component.name}@${component.version}`} className={styles.text}>
          <summary>{t("about.texts.of", { name: component.name })}</summary>
          {component.texts.length === 0 ? (
            <p>{t("about.texts.none")}</p>
          ) : (
            component.texts.map((text) => (
              <pre key={text.file} className={styles.pre}>
                {text.text}
              </pre>
            ))
          )}
        </details>
      ))}
    </>
  );
}

/** The engines that Spork works with: where each comes from and its licence. */
function EngineTable() {
  const t = useT();
  return (
    <Table caption={t("about.engines.caption")}>
      <THead>
        <TR>
          <TH>{t("about.engines.engine")}</TH>
          <TH>{t("about.engines.source")}</TH>
          <TH>{t("about.engines.licence")}</TH>
          <TH>{t("about.engines.how")}</TH>
        </TR>
      </THead>
      <TBody>
        {engines.map((engine) => (
          <TR key={engine.name}>
            <TD>{engine.name}</TD>
            <TD>
              {engine.source === null ? (
                t("about.engines.notRecorded")
              ) : (
                <Link href={engine.source} external>
                  {engine.source}
                </Link>
              )}
            </TD>
            <TD mono>{engine.licence ?? t("about.engines.notRecorded")}</TD>
            <TD>{t(engine.spork === "installs" ? "about.engines.installs" : "about.engines.adopts")}</TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}

/**
 * The About page: the licence of Spork, the statement on names, the sources
 * and licences of the engines, and the third-party components with their
 * licence texts. The texts must ship with every copy of the fonts and the
 * packages, so this page carries them inside the build.
 */
export function About() {
  const t = useT();
  const meta = useMeta();
  return (
    <div className={styles.about}>
      <Section title={t("about.spork.title")}>
        <LeaderList
          unknownText={t("reading.none")}
          items={[
            {
              label: t("about.spork.version"),
              value: meta.data ? (
                meta.data.spork_update ? (
                  <>
                    {meta.data.version} <SporkUpdateLink update={meta.data.spork_update} />
                  </>
                ) : (
                  meta.data.version
                )
              ) : null,
            },
            { label: t("about.spork.licence"), value: spork.licence },
            { label: t("about.spork.copyright"), value: spork.copyright },
          ]}
        />
        <details className={styles.text}>
          <summary>{t("about.spork.licenceText")}</summary>
          <pre className={styles.pre}>{spork.text}</pre>
        </details>
      </Section>
      <Section title={t("about.statement.title")}>
        <p className={styles.prose}>{spork.statement}</p>
      </Section>
      <Section id="engines" title={t("about.engines.title")}>
        <p className={styles.prose}>{t("about.engines.intro")}</p>
        <EngineTable />
        <p className={styles.prose}>
          {t("about.engines.cublas")}{" "}
          <Link href={cublas.licence} external>
            {t("about.engines.cublasLicence")}
          </Link>
        </p>
      </Section>
      <Section id="components" title={t("about.components.title")}>
        <p className={styles.prose}>{t("about.components.intro")}</p>
        <ComponentTable caption={t("about.components.program")} components={programComponents} />
        <ComponentTable caption={t("about.components.workbench")} components={workbenchComponents} />
      </Section>
      <Section title={t("about.texts.title")}>
        <LicenceTexts components={[...programComponents, ...workbenchComponents]} />
      </Section>
    </div>
  );
}

export default About;
