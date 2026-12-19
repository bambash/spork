import { describe, expect, test } from "vitest";

import { translate, type Translate } from "../../strings";
import { fakeDownload, fakeHubRepo } from "../../test/fakeDaemon";
import {
  actionsOf,
  DOWNLOADS_POLL_MS,
  downloadRequest,
  downloadsPollMs,
  inList,
  nameOf,
  ordered,
  progressText,
  speedText,
  timeLeftText,
} from "./downloadData";

describe("the poll of the download list", () => {
  const listOf = (...states: string[]) => ({
    downloads: states.map((state, index) => fakeDownload({ id: `d-${index}`, state })),
  });

  test("reads the list each 2 seconds while a download is queued or running", () => {
    expect(downloadsPollMs(listOf("queued"))).toBe(DOWNLOADS_POLL_MS);
    expect(downloadsPollMs(listOf("done", "running"))).toBe(2000);
  });

  test("stops reading the list when no download waits or runs", () => {
    expect(downloadsPollMs(undefined)).toBe(false);
    expect(downloadsPollMs({ downloads: [] })).toBe(false);
    expect(downloadsPollMs(listOf("paused", "done", "failed", "cancelled"))).toBe(false);
  });

  test("names a download as the list shows it", () => {
    expect(nameOf(literal, fakeDownload({ label: "Q4_K_M" }))).toBe("mapleworks/heron-7b-gguf, Q4_K_M");
    expect(nameOf(literal, fakeDownload({ kind: "checkpoint", label: "" }))).toBe(
      "mapleworks/heron-7b-gguf, Whole checkpoint",
    );
  });
});

const literal: Translate = (key, vars) => translate(key, true, vars);
const plain = (value: string) => value.replaceAll("\u00a0", " ");
const GB = 2 ** 30;
const MB = 2 ** 20;

describe("the text of a download", () => {
  test("gives the progress with both sizes and the percentage", () => {
    expect(plain(progressText(literal, fakeDownload({ total_bytes: 4 * GB, done_bytes: GB })))).toBe("1 GB of 4 GB (25%)");
  });

  test("gives the speed and the time left only while it runs", () => {
    const running = fakeDownload({ state: "running", total_bytes: 4 * GB, done_bytes: GB, bytes_per_second: 10 * MB });
    expect(plain(speedText(literal, running))).toBe("10 MB/s");
    expect(timeLeftText(literal, running)).toBe("About 5 min left");
    expect(timeLeftText(literal, { ...running, bytes_per_second: 100 * MB })).toBe("Less than a minute left");
    expect(timeLeftText(literal, { ...running, total_bytes: 400 * GB })).toBe("About 11 h 21 min left");
    expect(speedText(literal, { ...running, state: "paused" })).toBe("");
    expect(timeLeftText(literal, { ...running, bytes_per_second: 0 })).toBe("");
  });
});

describe("the list of downloads", () => {
  test("puts the one that runs first and the ended ones last, newest first", () => {
    const list = [
      fakeDownload({ id: "d-1", state: "done" }),
      fakeDownload({ id: "d-2", state: "queued" }),
      fakeDownload({ id: "d-3", state: "running" }),
      fakeDownload({ id: "d-4", state: "cancelled" }),
      fakeDownload({ id: "d-5", state: "failed" }),
    ];
    expect(ordered(list).map((job) => job.id)).toEqual(["d-3", "d-2", "d-5", "d-4", "d-1"]);
  });

  test("offers the actions of each state", () => {
    expect(actionsOf("running")).toEqual(["pause", "cancel"]);
    expect(actionsOf("queued")).toEqual(["pause", "cancel"]);
    expect(actionsOf("paused")).toEqual(["resume", "cancel"]);
    expect(actionsOf("failed")).toEqual(["retry", "cancel"]);
    expect(actionsOf("cancelled")).toEqual(["retry"]);
    expect(actionsOf("done")).toEqual([]);
  });

  test("pins a download to the commit that the user saw", () => {
    expect(downloadRequest(fakeHubRepo, "checkpoint")).toEqual({
      repo: fakeHubRepo.id,
      revision: fakeHubRepo.commit,
      choice: "checkpoint",
    });
    expect(downloadRequest({ ...fakeHubRepo, commit: "" }, "checkpoint").revision).toBe("main");
  });

  test("finds a choice in the list until it is done or cancelled", () => {
    const job = fakeDownload({ repo: "MapleWorks/Heron-7B-GGUF", state: "paused" });
    expect(inList({ downloads: [job] }, fakeHubRepo, job.choice)).toBe(true);
    expect(inList({ downloads: [{ ...job, state: "done" }] }, fakeHubRepo, job.choice)).toBe(false);
    expect(inList(undefined, fakeHubRepo, job.choice)).toBe(false);
  });
});
