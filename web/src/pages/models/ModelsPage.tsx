import type { ReactElement } from "react";
import { useLocation } from "wouter";

import { useT } from "../../strings";
import { PageBoundary } from "../../shell/PageBoundary";
import { Tabs, type TabChange } from "../../ui/Tabs";
import { Discover } from "../discover/Discover";
import { Engines } from "../engines/Engines";
import { Models } from "./Models";
import styles from "./ModelsPage.module.css";
import { modelsTabOf, modelsTabs, type ModelsTabId } from "./tabs";

/** The Models page: its three tabs, each with its own address. The route says which one is open. */
export function ModelsPage({ tab }: { readonly tab: ModelsTabId }) {
  const t = useT();
  const [, navigate] = useLocation();
  const views: Readonly<Record<ModelsTabId, ReactElement>> = {
    models: <Models />,
    discover: <Discover />,
    engines: <Engines />,
  };
  // An arrow key replaces the entry: one Back after a run of keys leaves the page.
  const open = (id: string, by: TabChange): void => {
    const next = modelsTabOf(id);
    if (next !== undefined && next.id !== tab) {
      navigate(next.path, { replace: by === "key" });
    }
  };
  return (
    <Tabs
      label={t("models.tabs.label")}
      className={styles.tabs}
      value={tab}
      onChange={open}
      tabs={modelsTabs.map(({ id, label }) => ({
        id,
        label: t(label),
        // Each tab has its own boundary: a view that fails leaves the tabs, and another tab starts clean.
        content: <PageBoundary>{views[id]}</PageBoundary>,
      }))}
    />
  );
}
