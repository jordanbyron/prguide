// The prguide side of Hunk: a pane that shows where the walkthrough stands,
// a diff scoped to the current step, and keys that hand work back to prguide.
//
// prguide owns every decision. This file reads review.json, which prguide
// rewrites whole on each change, and runs the prguide binary for anything
// that changes it.
import { spawn } from "node:child_process";
import { readFileSync, watch } from "node:fs";
import { join } from "node:path";
import { useEffect, useSyncExternalStore } from "react";
import type {
  AgentAnnotation,
  ExtensionCommandContext,
  ExtensionDiffFile,
  ExtensionPaneProps,
  HunkExtensionAPI,
} from "hunkdiff/extension";

interface HunkRef {
  number: number;
  old: [number, number];
  new: [number, number];
}

interface StepContext {
  label: string;
  text: string;
}

interface StepChange {
  path: string;
  hunks?: HunkRef[];
  additions?: number;
  deletions?: number;
  test?: boolean;
}

interface Step {
  title: string;
  description: string;
  context?: StepContext[];
  changes: StepChange[];
}

interface Anchored {
  id: string;
  path: string;
  line: number;
  side: "LEFT" | "RIGHT";
  step?: number;
  noteId?: string;
}

interface ThreadComment {
  author: string;
  body: string;
  createdAt?: string;
}

interface ReviewThread {
  id: string;
  path: string;
  line?: number;
  startLine?: number;
  side?: "LEFT" | "RIGHT";
  resolved?: boolean;
  outdated?: boolean;
  comments: ThreadComment[];
}

interface Review {
  pr: {
    number: number;
    title: string;
    author: string;
    state?: string;
    isDraft?: boolean;
    viewer?: string;
    checks?: { name: string; state: string }[];
    approvedBy?: string[];
    mergeable?: boolean;
    threads?: ReviewThread[];
  };
  phase: "planning" | "reviewing" | "verifying" | "drafting" | "walkthrough" | "wrapup" | "submitted";
  overview: string;
  steps: Step[];
  current: number;
  concerns: (Anchored & {
    note: string;
    kind?: string;
    severity?: string;
    source?: string;
    dismissed?: string;
    kept?: boolean;
    verification?: {
      status: "pending" | "confirmed" | "refuted";
      evidence?: string;
      verifier?: string;
    };
  })[];
  nits?: boolean;
  comments: (Anchored & { body: string; author: string; approved?: boolean; offDiff?: boolean })[];
  reviewer: { harness?: string; done: boolean };
  lenses?: string[];
  depth?: string;
  summary: string;
  event?: string;
  reviewUrl?: string;
}

interface Snapshot {
  review: Review | null;
  files: readonly ExtensionDiffFile[];
  /** The step whose files are shown whole, other steps' hunks included. */
  wholeStep: number;
}

const reviewDir = process.env.PRGUIDE_REVIEW ?? "";
const prguide = process.env.PRGUIDE_BIN ?? "prguide";

let snapshot: Snapshot = { review: null, files: [], wholeStep: 0 };
const listeners = new Set<() => void>();

function publish(next: Partial<Snapshot>) {
  snapshot = { ...snapshot, ...next };
  for (const listener of listeners) listener();
}

function useSnapshot() {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    () => snapshot,
  );
}

function isBrowsing(phase: Review["phase"] | undefined) {
  return phase === "reviewing" || phase === "verifying" || phase === "drafting" || phase === "walkthrough";
}

function prepMessage(review: Review): string | null {
  switch (review.phase) {
    case "planning":
      return "The guide is reading the pull request and planning the steps.";
    case "reviewing":
      if (review.reviewer.harness && !review.reviewer.done) {
        return `${review.reviewer.harness} is reviewing the code for concerns.`;
      }
      return "The guide is looking for concerns.";
    case "verifying": {
      const candidates = review.concerns.filter((c) => c.verification);
      const settled = candidates.filter((c) => c.verification?.status !== "pending").length;
      if (candidates.length > 0) {
        return `Verifying concerns (${settled} of ${candidates.length} settled).`;
      }
      return "Verifying candidate concerns.";
    }
    case "drafting":
      return "The guide is drafting review comments.";
    case "submitted":
      return null;
    default:
      if (review.reviewer.harness && !review.reviewer.done) {
        return `${review.reviewer.harness} is still reviewing.`;
      }
      return null;
  }
}

function loadReview(): Review | null {
  try {
    return JSON.parse(readFileSync(join(reviewDir, "review.json"), "utf8")) as Review;
  } catch {
    // prguide replaces the file by rename, so a failed read is a review that
    // does not exist yet; the next change event reads it.
    return null;
  }
}

function readReview() {
  const review = loadReview();
  if (!review) return;
  // Showing files whole lasts until the person leaves the step.
  const stayed = isBrowsing(review.phase) && review.current === snapshot.wholeStep;
  publish({ review, wholeStep: stayed ? snapshot.wholeStep : 0 });
}

/** Turn an active GitHub review thread into a read-only inline Hunk annotation. */
function threadAnnotation(thread: ReviewThread): AgentAnnotation | null {
  if (thread.outdated || thread.resolved || !thread.line || thread.line <= 0 || thread.comments.length === 0) {
    return null;
  }
  const [root, ...rest] = thread.comments;
  const summary = root.body.trim();
  if (!summary) return null;
  const start =
    thread.startLine && thread.startLine > 0 && thread.startLine < thread.line
      ? thread.startLine
      : thread.line;
  const range: [number, number] = [start, thread.line];
  const replies = rest
    .map((reply) => ({ author: reply.author, body: reply.body.trim() }))
    .filter((reply) => reply.body !== "");
  const rationale =
    replies.length > 0
      ? `\n${replies.map((reply) => `@${reply.author}: ${reply.body}`).join("\n\n")}`
      : undefined;
  return {
    id: `gh-thread:${thread.id}`,
    ...(thread.side === "LEFT" ? { oldRange: range } : { newRange: range }),
    author: `GitHub thread · @${root.author}`,
    summary,
    ...(rationale ? { rationale } : {}),
    ...(root.createdAt ? { createdAt: root.createdAt } : {}),
    editable: false,
  };
}

function run(args: string[]): Promise<{ ok: boolean; message: string }> {
  return new Promise((resolve) => {
    const child = spawn(prguide, args, {
      env: { ...process.env, PRGUIDE_VIEWER: "1" },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let stderr = "";
    let stdout = "";
    child.stdout.on("data", (chunk) => (stdout += chunk));
    child.stderr.on("data", (chunk) => (stderr += chunk));
    child.on("error", (error) => resolve({ ok: false, message: String(error) }));
    child.on("close", (code) =>
      resolve({ ok: code === 0, message: (code === 0 ? stdout : stderr || stdout).trim() }),
    );
  });
}

async function runAndReport(ctx: { notify: ExtensionCommandContext["notify"] }, args: string[]) {
  const result = await run(args);
  if (!result.ok) ctx.notify(firstLine(result.message) || `prguide ${args[0]} failed`, "error");
  return result;
}

function firstLine(text: string) {
  return text.split("\n")[0] ?? "";
}

function overlaps(a: readonly [number, number] | undefined, b: [number, number]) {
  return a !== undefined && b[1] !== 0 && a[0] <= b[1] && b[0] <= a[1];
}

/** The files and hunks of the current step, or null when the whole diff should show. */
function stepScope(review: Review, files: readonly ExtensionDiffFile[], whole: boolean) {
  const step = isBrowsing(review.phase) ? review.steps[review.current - 1] : undefined;
  if (!step) return null;
  const scope: { fileId: string; hunkIndexes: number[] }[] = [];
  for (const change of step.changes) {
    const file = files.find((f) => f.path === change.path || f.previousPath === change.path);
    if (!file) continue;
    const hunks = file.hunks ?? [];
    const refs = whole ? [] : (change.hunks ?? []);
    const shown =
      refs.length === 0
        ? hunks
        : hunks.filter((h) =>
            refs.some((ref) => overlaps(h.newRange, ref.new) || overlaps(h.oldRange, ref.old)),
          );
    // Hunk refuses a whole scope when one file in it names no hunks, which is
    // every binary file and pure rename. The guide pane lists those by name.
    if (shown.length > 0) scope.push({ fileId: file.id, hunkIndexes: shown.map((h) => h.index) });
  }
  return scope;
}

function wrap(text: string, width: number): string[] {
  const lines: string[] = [];
  for (const paragraph of text.split("\n")) {
    let line = "";
    for (const word of paragraph.split(/\s+/).filter(Boolean)) {
      if (line && line.length + 1 + word.length > width) {
        lines.push(line);
        line = word;
      } else {
        line = line ? `${line} ${word}` : word;
      }
    }
    lines.push(line);
  }
  return lines;
}

function wrapHanging(text: string, firstWidth: number, restWidth: number): string[] {
  const lines: string[] = [];
  let first = true;
  for (const paragraph of text.split("\n")) {
    let line = "";
    for (const word of paragraph.split(/\s+/).filter(Boolean)) {
      const limit = Math.max(1, first ? firstWidth : restWidth);
      if (line && line.length + 1 + word.length > limit) {
        lines.push(line);
        line = word;
        first = false;
      } else {
        line = line ? `${line} ${word}` : word;
      }
    }
    lines.push(line);
    first = false;
  }
  return lines;
}

/** Shorten a path to fit max columns, dropping leading directories before truncating the filename. */
function shortenPath(path: string, max: number): string {
  if (path.length <= max) return path;
  const parts = path.split("/");
  for (let i = 1; i < parts.length; i++) {
    const candidate = `…/${parts.slice(i).join("/")}`;
    if (candidate.length <= max) return candidate;
  }
  const base = parts[parts.length - 1] ?? path;
  return base.length <= max ? base : truncate(base, Math.max(1, max));
}

function changeStats(change: StepChange, file: ExtensionDiffFile | undefined, whole: boolean) {
  const hasChangeStats = change.additions !== undefined || change.deletions !== undefined;
  const additions = whole
    ? (file?.stats?.additions ?? change.additions ?? 0)
    : hasChangeStats
      ? (change.additions ?? 0)
      : (file?.stats?.additions ?? 0);
  const deletions = whole
    ? (file?.stats?.deletions ?? change.deletions ?? 0)
    : hasChangeStats
      ? (change.deletions ?? 0)
      : (file?.stats?.deletions ?? 0);
  return { additions, deletions };
}

interface Span {
  content: string;
  fg: string;
}

interface Row {
  content?: string;
  fg?: string;
  spans?: Span[];
  bg?: string;
  onMouseDown?: () => void;
}

function where(item: Anchored) {
  return `${item.path.split("/").pop()}:${item.line}`;
}

/** The CI checks in a line, and whether any is failing or still running. */
function checksLine(checks: { name: string; state: string }[] | undefined) {
  const of = (state: string) => (checks ?? []).filter((c) => c.state === state);
  const failed = of("fail");
  const pending = of("pending");
  const parts: string[] = [];
  if (failed.length > 0) parts.push(`${failed.length} failing (${failed.map((c) => c.name).join(", ")})`);
  if (pending.length > 0) parts.push(`${pending.length} running`);
  if (of("pass").length > 0) parts.push(`${of("pass").length} passed`);
  if (of("skipped").length > 0) parts.push(`${of("skipped").length} skipped`);
  return {
    text: parts.length > 0 ? `Checks: ${parts.join(", ")}` : "Checks: none reported",
    failed: failed.length,
    pending: pending.length,
  };
}

/** Who has already approved the pull request, as prguide's status says it, or "" when no one has. */
function approvalLine(pr: Review["pr"]) {
  if (!pr.approvedBy?.length) return "";
  const who = pr.approvedBy.join(", ");
  return pr.mergeable ? `Already approved by ${who} and ready to merge.` : `Already approved by ${who}.`;
}

/** How each kind of concern is marked in the pane. */
const kindMarks: Record<string, string> = { design: "~", question: "?" };

/** The ways a review can conclude, safest first, by the name prguide takes for each. */
const decisions: Record<string, string> = {
  "Comment only": "comment",
  "Approve": "approve",
  "Request changes": "request-changes",
};

function isOwnPR(pr: Review["pr"]) {
  return Boolean(pr.viewer && pr.author.toLowerCase() === pr.viewer.toLowerCase());
}

function commentOnlyReason(pr: Review["pr"]) {
  if (isOwnPR(pr)) return "your own PR";
  if (pr.state === "MERGED") return "PR is merged";
  if (pr.state && pr.state !== "OPEN") return "PR is closed";
  return "";
}

function GuidePane({ width, theme, actions, keybindings, reviewGeneration, selectedFileId }: ExtensionPaneProps) {
  const { review, files, wholeStep } = useSnapshot();
  const current = review?.current ?? 0;
  const phase = review?.phase;

  // review.json is read afresh on every write, so the scope is compared by
  // value: a new comment must not move the reader back to the step's first file.
  const whole = wholeStep !== 0 && wholeStep === current;
  const scope = review ? stepScope(review, files, whole) : null;
  const scopeKey = JSON.stringify(scope);
  useEffect(() => {
    if (!review || reviewGeneration === null) return;
    if (scope === null || scope.length === 0) {
      actions.clearPresentationScope();
      return;
    }
    if (!actions.setPresentationScope({ generation: reviewGeneration, files: scope })) return;
    // Hunk only knows the new scope's files after it has drawn them.
    const first = scope[0].fileId;
    const timer = setTimeout(() => actions.selectFile(first), 0);
    return () => clearTimeout(timer);
  }, [scopeKey, reviewGeneration]);

  const text = Math.max(10, width - 2);
  const rows: Row[] = [];
  const add = (content: string, fg: string = theme.text, onMouseDown?: () => void) =>
    rows.push({ content: ` ${content}`, fg, onMouseDown });
  const addSpans = (spans: Span[], bg: string = theme.panel, onMouseDown?: () => void) =>
    rows.push({ spans: [{ content: " ", fg: theme.text }, ...spans], bg, onMouseDown });
  const addWrapped = (content: string, fg: string = theme.text, indent = "") => {
    for (const line of wrap(content, text - indent.length)) add(indent + line, fg);
  };
  const hunkKey = (id: string) => keybindings.getKeys(id)[0] ?? "unbound";
  const key = (command: string) => hunkKey(`prguide.${command}`);

  if (!review) {
    add("Waiting for the review…", theme.muted);
  } else {
    addWrapped(`#${review.pr.number} ${review.pr.title}`, theme.accent);
    const prTags: string[] = [];
    if (review.pr.isDraft) prTags.push("draft");
    if (review.pr.state && review.pr.state !== "OPEN") prTags.push(review.pr.state.toLowerCase());
    if (isOwnPR(review.pr)) prTags.push("your PR");
    addWrapped(`by ${review.pr.author}${prTags.length > 0 ? ` · ${prTags.join(" · ")}` : ""}`, theme.muted);
    const checks = checksLine(review.pr.checks);
    const checksColor = checks.failed > 0 ? theme.badgeRemoved : theme.muted;
    if (!isBrowsing(phase) || current === 0 || checks.failed > 0) addWrapped(checks.text, checksColor);
    // Someone else's approval may make this review unneeded, so it shows on
    // every screen until the review is posted.
    const approval = approvalLine(review.pr);
    if (approval && phase !== "submitted") addWrapped(approval, theme.badgeAdded);
    if (review.lenses && (phase === "planning" || (isBrowsing(phase) && current === 0))) {
      addWrapped(`Looking for ${review.lenses.join(", ")}, ${review.depth ?? "standard"} depth`, theme.muted);
    }
    add("");

    const step = review.steps[current - 1];
    const prep = prepMessage(review);
    let shownPrep = false;
    if (phase === "planning") {
      addWrapped(prep ?? "The guide is reading the pull request and planning the steps.", theme.muted);
      shownPrep = true;
    } else if (phase === "wrapup" || phase === "submitted") {
      add(phase === "submitted" ? `Submitted: ${review.event}` : "Final review", theme.accent);
      if (review.reviewUrl) addWrapped(review.reviewUrl, theme.muted);
      add("");
      addWrapped(review.summary || "The guide is writing the summary.", review.summary ? theme.text : theme.muted);
    } else if (step) {
      addWrapped(`Step ${current} of ${review.steps.length}: ${step.title}`, theme.accent);
      add("");
      addWrapped(step.description);
      if (step.context && step.context.length > 0) {
        add("");
        for (const entry of step.context) {
          const prefix = `${entry.label}: `;
          const firstWord = entry.text.trim().split(/\s+/)[0] ?? "";
          if (prefix.length <= text - 8 && firstWord.length <= text - prefix.length) {
            const lines = wrapHanging(entry.text, text - prefix.length, text - 2);
            lines.forEach((line, i) => {
              if (i === 0) {
                addSpans([
                  { content: prefix, fg: theme.muted },
                  { content: line, fg: theme.text },
                ]);
              } else {
                add(`  ${line}`, theme.text);
              }
            });
          } else {
            addWrapped(prefix.trimEnd(), theme.muted);
            addWrapped(entry.text, theme.text, "  ");
          }
        }
      }
      const shown = new Set((scope ?? []).map((entry) => entry.fileId));
      if (step.changes.length > 0) {
        add("");
        add(`Files (${step.changes.length})`, theme.accent);
        for (const change of step.changes) {
          const file = files.find((f) => f.path === change.path || f.previousPath === change.path);
          const inScope = file !== undefined && shown.has(file.id);
          const active = inScope && file.id === selectedFileId;
          const bg = active ? theme.panelAlt : theme.panel;
          const tag = change.test ? " (test)" : "";
          const statSpans: Span[] = [];
          if (!inScope) {
            statSpans.push({ content: "no lines", fg: theme.muted });
          } else {
            const { additions, deletions } = changeStats(change, file, whole);
            if (additions > 0) statSpans.push({ content: `+${additions}`, fg: theme.badgeAdded });
            if (deletions > 0) {
              if (statSpans.length > 0) statSpans.push({ content: " ", fg: theme.muted });
              statSpans.push({ content: `-${deletions}`, fg: theme.badgeRemoved });
            }
          }
          const statsWidth = statSpans.reduce((n, span) => n + span.content.length, 0);
          const reserve = 2 + tag.length + (statsWidth > 0 ? statsWidth + 1 : 0);
          const nameWidth = Math.max(4, text - reserve);
          const name = shortenPath(change.path, nameWidth);
          const gap = statsWidth > 0 ? " ".repeat(Math.max(1, text - 2 - name.length - tag.length - statsWidth)) : "";
          const spans: Span[] = [
            { content: active ? "▸ " : "  ", fg: active ? theme.accent : theme.muted },
            { content: name, fg: inScope ? theme.text : theme.muted },
          ];
          if (tag) spans.push({ content: tag, fg: theme.muted });
          if (gap) spans.push({ content: gap, fg: theme.muted });
          spans.push(...statSpans);
          addSpans(spans, bg, inScope ? () => actions.selectFile(file.id) : undefined);
        }
      }
      // Hunk only offers the unchanged lines between hunks when a file shows
      // whole, so a file split across steps needs a way to show the rest.
      if (whole) {
        add("");
        addWrapped(`Showing these files whole. ${key("wholeFiles")} goes back to this step's changes.`, theme.muted);
      } else if (step.changes.some((change) => (change.hunks ?? []).length > 0)) {
        add("");
        addWrapped(`Part of a file is in another step. ${key("wholeFiles")} shows these files whole.`, theme.muted);
      }
    } else {
      add("Overview", theme.accent);
      add("");
      addWrapped(review.overview);
      add("");
      if (prep) {
        addWrapped(prep, theme.muted);
        shownPrep = true;
      } else {
        addWrapped(`${key("next")} starts step 1 of ${review.steps.length}.`, theme.muted);
      }
    }

    // One step's worth at a time. The overview lists none, and the wrap-up
    // lists only what will be posted.
    const walking = isBrowsing(phase);
    const inStep = <T extends Anchored>(items: T[]) => items.filter((item) => walking && item.step === current && current > 0);
    const reveal = (item: Anchored) => {
      const file = files.find((f) => f.path === item.path);
      if (file) actions.revealLine(file.id, item.side === "LEFT" ? "old" : "new", item.line);
    };

    const isVisibleConcern = (c: Review["concerns"][number]) =>
      c.verification?.status !== "refuted" && (!c.dismissed || Boolean(c.kept));
    const visibleConcerns = review.concerns.filter(isVisibleConcern);
    const isNit = (c: { severity?: string }) => c.severity === "low" || c.severity === "nit";
    const stepConcerns = inStep(visibleConcerns);
    const nits = stepConcerns.filter(isNit);
    const concerns = review.nits ? stepConcerns : stepConcerns.filter((c) => !isNit(c));
    if (prep && !shownPrep) {
      add("");
      addWrapped(prep, theme.muted);
    }
    if (concerns.length > 0) {
      add("");
      add(`Concerns (${concerns.length})`, theme.accent);
      for (const concern of concerns) {
        const lines = wrap(`${where(concern)} ${concern.note}`, text - 2);
        lines.forEach((line, i) =>
          add(
            (i === 0 ? `${kindMarks[concern.kind ?? ""] ?? "!"} ` : "  ") + line,
            i === 0 ? (concern.kind ? theme.accent : theme.badgeRemoved) : theme.text,
            () => reveal(concern),
          ),
        );
      }
    }

    if (nits.length > 0) {
      const count = `${nits.length} nit${nits.length === 1 ? "" : "s"}`;
      if (concerns.length === 0 || !review.nits) add("");
      add(review.nits ? `${key("nits")} folds the ${count}` : `+ ${count}, ${key("nits")} to show`, theme.muted);
    }

    // Only approved comments are posted, so the two kinds never share a list.
    const comments = walking ? inStep(review.comments) : review.comments;
    const listComments = (title: string, mark: string, listed: typeof comments) => {
      if (listed.length === 0) return;
      add("");
      add(`${title} (${listed.length})`, theme.accent);
      for (const comment of listed) {
        const body = walking ? stripLeadingAlert(comment.body) : comment.body;
        const all = wrap(`${comment.id} ${where(comment)} ${body}`, text - 2);
        const lines = walking ? all.slice(0, 4) : all;
        lines.forEach((line, i) =>
          add((i === 0 ? `${mark} ` : "  ") + line, i === 0 ? theme.text : theme.muted, () => reveal(comment)),
        );
        if (comment.offDiff) {
          for (const line of wrap("off-diff · goes in summary", text - 2)) {
            add(`  ${line}`, theme.accent, () => reveal(comment));
          }
        }
      }
    };
    const pending = comments.filter((c) => !c.approved);
    listComments("Comments to post", "✓", comments.filter((c) => c.approved));
    listComments(phase === "submitted" ? "Drafts left behind" : "Pending, held back until approved", "·", pending);
    if (pending.length > 0 && phase !== "submitted") {
      addWrapped(`${key("approve")} approves a comment, ${key("dropComment")} drops it, or ask the guide.`, theme.muted);
    }

    if (phase === "wrapup") {
      add("");
      const onlyReason = commentOnlyReason(review.pr);
      const allowed = onlyReason ? ["Comment only"] : Object.keys(decisions);
      const decided = allowed.find((label) => decisions[label] === review.event);
      addWrapped(
        onlyReason
          ? `${key("wrapUp")} posts a comment review (${onlyReason}), then confirms before posting.`
          : decided
            ? `You asked for ${decided}. ${key("wrapUp")} offers it first, then confirms before posting.`
            : `${key("wrapUp")} posts it: choose comment only, approve or request changes, then confirm.`,
        theme.muted,
      );
    }

    if (review.steps.length > 0) {
      add("");
      add("Steps", theme.accent);
      const goTo = (target: string) => () => void run(["step", "show", target, "--quiet"]);
      add(`${current === 0 && isBrowsing(phase) ? "▸" : " "} Overview`, theme.text, goTo("overview"));
      review.steps.forEach((s, i) => {
        const marker = current === i + 1 && isBrowsing(phase) ? "▸" : " ";
        const notes =
          visibleConcerns.filter((c) => c.step === i + 1).length +
          review.comments.filter((c) => c.step === i + 1).length;
        const lines = wrap(`${i + 1}. ${s.title}${notes ? ` (${notes})` : ""}`, text - 2);
        lines.forEach((line, n) => add(`${n === 0 ? marker : " "} ${line}`, theme.text, goTo(String(i + 1))));
      });
    }

    add("");
    // Once posted there is nothing left to do here but read it on GitHub.
    if (phase === "submitted") {
      add(`${key("openPR")} open the review on GitHub`, theme.muted);
      add(`${hunkKey("hunk.app.quit")} quit prguide`, theme.muted);
    } else {
      add(`${key("previous")} back   ${key("next")} next   ${key("overview")} overview`, theme.muted);
      add(`${key("chat")} guide   ${key("askHere")} ask here   ${key("draftHere")} draft here`, theme.muted);
      add(`${hunkKey("hunk.review.previousNote")} ${hunkKey("hunk.review.nextNote")} previous or next comment`, theme.muted);
      add(`${key("editComment")} edit or add a comment`, theme.muted);
      add(`${key("approve")} approve a comment, or hold it back`, theme.muted);
      add(`${key("dropComment")} drop a comment`, theme.muted);
      add(`${key("openPR")} open on GitHub`, theme.muted);
      add("z more of the file around a change", theme.muted);
      if (phase === "wrapup") add(`${key("editSummary")} edit the summary`, theme.muted);
      add(`${key("wrapUp")} ${phase === "wrapup" ? "post the review" : "wrap up"}`, theme.muted);
    }
  }

  return (
    <scrollbox
      width="100%"
      height="100%"
      focused={false}
      scrollY={true}
      rootOptions={{ backgroundColor: theme.panel }}
      wrapperOptions={{ backgroundColor: theme.panel }}
      viewportOptions={{ backgroundColor: theme.panel }}
      contentOptions={{ backgroundColor: theme.panel }}
      verticalScrollbarOptions={{ visible: false }}
      horizontalScrollbarOptions={{ visible: false }}
    >
      <box style={{ width: "100%", flexDirection: "column", backgroundColor: theme.panel }}>
        {rows.map((row, i) =>
          row.spans ? (
            <box
              key={i}
              style={{ width: "100%", height: 1, flexDirection: "row", backgroundColor: row.bg ?? theme.panel }}
              onMouseDown={row.onMouseDown}
            >
              {row.spans.map((span, j) => (
                <text key={j} content={span.content} style={{ fg: span.fg, bg: row.bg ?? theme.panel }} />
              ))}
            </box>
          ) : (
            <text
              key={i}
              content={row.content ?? ""}
              style={{ fg: row.fg ?? theme.text, bg: row.bg ?? theme.panel }}
              onMouseDown={row.onMouseDown}
            />
          ),
        )}
      </box>
    </scrollbox>
  );
}

type ReviewNote = NonNullable<ReturnType<ExtensionCommandContext["review"]["snapshot"]>>["notes"][number];

/** Remove a leading GitHub alert block (`> [!NOTE]\n> ...`) when body text follows it. */
function stripLeadingAlert(text: string): string {
  const lines = text.split("\n");
  let i = 0;
  while (i < lines.length && lines[i].trim() === "") i++;
  while (i < lines.length && /^>\s*\[![A-Za-z0-9_-]+\](?:\s|$)/i.test(lines[i].trim())) {
    let end = i + 1;
    while (end < lines.length && lines[end].trim().startsWith(">")) end++;
    while (end < lines.length && lines[end].trim() === "") end++;
    if (end >= lines.length) break;
    i = end;
  }
  return lines.slice(i).join("\n");
}

/** One-line preview of a note body, skipping GitHub alert headers and Markdown markers. */
function notePreview(text: string): string {
  const parts: string[] = [];
  for (const raw of stripLeadingAlert(text).split("\n")) {
    let line = raw.trim().replace(/^(?:>\s*)+/, "");
    if (!line || /^`{3,}|^~{3,}/.test(line) || /^[-*_]{3,}$/.test(line)) continue;
    line = line.replace(/^\[![A-Za-z0-9_-]+\]\s*/i, "");
    line = line.replace(/^#{1,6}\s+/, "");
    line = line.replace(/^[-*+]\s+/, "");
    line = line.replace(/\s+/g, " ").trim();
    if (line) parts.push(line);
  }
  return parts.join(" ") || firstLine(text.trim());
}

function truncate(text: string, max: number): string {
  if (text.length <= max) return text;
  return `${text.slice(0, Math.max(0, max - 1)).trimEnd()}…`;
}

function noteRange(note: ReviewNote): { side: "old" | "new"; start: number; end: number } | null {
  if (note.anchor.newRange) return { side: "new", start: note.anchor.newRange[0], end: note.anchor.newRange[1] };
  if (note.anchor.oldRange) return { side: "old", start: note.anchor.oldRange[0], end: note.anchor.oldRange[1] };
  return null;
}

function formatLine(side: "old" | "new", start: number, end: number): string {
  const lines = start < end ? `L${start}-${end}` : `L${end}`;
  return side === "old" ? `${lines} old` : lines;
}

function noteLabel(note: ReviewNote, review: Review | null, index: number): string {
  const comment = review?.comments.find((c) => c.noteId === note.id);
  const concern = review?.concerns.find((k) => k.noteId === note.id && k.verification?.status !== "refuted");
  const range = noteRange(note);
  const line = range
    ? formatLine(range.side, range.start, range.end)
    : comment
      ? formatLine(comment.side === "LEFT" ? "old" : "new", comment.line, comment.line)
      : concern
        ? formatLine(concern.side === "LEFT" ? "old" : "new", concern.line, concern.line)
        : "";
  let prefix: string;
  if (comment) {
    const status = comment.approved ? "approved" : "pending";
    const tags = [line, status, comment.offDiff ? "off-diff" : ""].filter(Boolean).join(", ");
    prefix = `${comment.id} (${tags})`;
  } else if (concern) {
    prefix = `${concern.id} (${[line, concern.kind || "concern"].filter(Boolean).join(", ")})`;
  } else {
    prefix = line ? `${index + 1}. (${line})` : `${index + 1}.`;
  }
  const preview = notePreview(comment?.body ?? concern?.note ?? note.summary);
  return truncate(`${prefix} ${preview}`, 66);
}

/** The note the reviewer is pointing at: on the current line, or in the current hunk when no line is selected. */
async function noteAtSelection(ctx: ExtensionCommandContext, wanted: (noteId: string) => boolean = () => true) {
  const { file, hunkIndex, currentLine } = ctx.selection;
  const review = ctx.review.snapshot();
  if (!file || !review) return null;
  const fileKey = review.files.find((f) => f.runtimeId === file.id)?.fileKey;
  const inFile = review.notes.filter(
    (note) => note.fileKey === fileKey && note.resolution === "active" && wanted(note.id),
  );
  const onLine = inFile.filter((note) => {
    const range = currentLine?.side === "old" ? note.anchor.oldRange : note.anchor.newRange;
    return currentLine && range && range[0] <= currentLine.line && currentLine.line <= range[1];
  });
  const candidates = currentLine ? onLine : inFile.filter((n) => n.anchor.ownerHunkIndex === hunkIndex);
  if (candidates.length <= 1) return candidates[0] ?? null;
  const ordered = [...candidates].sort((a, b) => {
    const ra = noteRange(a);
    const rb = noteRange(b);
    return (ra?.start ?? 0) - (rb?.start ?? 0) || (ra?.end ?? 0) - (rb?.end ?? 0);
  });
  const labels = ordered.map((n, i) => noteLabel(n, snapshot.review, i));
  const picked = await ctx.dialogs.select({ title: "Which comment?", options: labels });
  return picked === null ? undefined : ordered[labels.indexOf(picked)];
}

/** The comment note the reviewer is pointing at, ignoring concerns on the same line. */
async function commentNoteAtSelection(ctx: ExtensionCommandContext) {
  // A concern often shares its line with the comment drafted from it.
  const note = await noteAtSelection(ctx, (id) => snapshot.review?.comments.some((c) => c.noteId === id) ?? false);
  if (note === undefined) return undefined;
  if (!note) {
    ctx.notify("Move to a comment first", "warning");
    return undefined;
  }
  return note;
}

export default function registerGuide(hunk: HunkExtensionAPI) {
  if (!reviewDir) return;

  // Existing GitHub review threads render as read-only static annotations on
  // the changeset, so Hunk never treats them as editable or postable notes.
  hunk.transformChangeset((changeset) => {
    const review = loadReview() ?? snapshot.review;
    const threads = review?.pr.threads;
    if (!threads?.length) return changeset;
    const files = changeset.files.map((file) => {
      const matching = threads
        .filter((thread) => thread.path === file.path || (file.previousPath !== undefined && thread.path === file.previousPath))
        .map(threadAnnotation)
        .filter((annotation): annotation is AgentAnnotation => annotation !== null);
      if (matching.length === 0) return file;
      const ids = new Set(matching.map((annotation) => annotation.id));
      const existing = (file.agent?.annotations ?? []).filter((annotation) => !ids.has(annotation.id));
      return {
        ...file,
        agent: {
          ...(file.agent ?? { path: file.path }),
          annotations: [...existing, ...matching],
        },
      };
    });
    return { ...changeset, files };
  });

  const mobile = process.env.PRGUIDE_MOBILE === "1";
  const placement = hunk.config.placement === "left" ? "left" : "right";
  hunk.registerPane({
    id: "guide",
    title: "Review guide",
    placement,
    defaultOpen: !mobile,
    width: { preferred: 44, min: 28, fraction: 0.3 },
    component: GuidePane,
  });

  hunk.registerCommand(
    { id: "togglePane", title: mobile ? "Read the review guide" : "Toggle the review guide", key: "P" },
    (ctx) => {
      if (mobile) void runAndReport(ctx, ["plan", "current", "--pane"]);
      else ctx.panes.toggle("guide");
    },
  );
  hunk.registerCommand({ id: "next", title: "Next review step", key: ">" }, (ctx) => {
    void runAndReport(ctx, ["step", "show", "next", "--quiet"]);
  });
  hunk.registerCommand({ id: "previous", title: "Previous review step", key: "<" }, (ctx) => {
    void runAndReport(ctx, ["step", "show", "prev", "--quiet"]);
  });
  hunk.registerCommand({ id: "overview", title: "Review overview", key: "O" }, (ctx) => {
    void runAndReport(ctx, ["step", "show", "overview", "--quiet"]);
  });

  hunk.registerCommand(
    { id: "editComment", title: "Edit or add a comment in your editor", key: "ctrl+e" },
    async (ctx) => {
      const note = await noteAtSelection(ctx);
      if (note === undefined) return;
      if (note) {
        await runAndReport(ctx, ["comment", "edit", "--note", note.id]);
        return;
      }
      const { file, currentLine } = ctx.selection;
      if (!file || !currentLine) {
        ctx.notify("Move to a line or a comment first", "warning");
        return;
      }
      await runAndReport(ctx, [
        "comment", "add", "--edit", "--author", "user",
        "--file", file.path, "--line", String(currentLine.line), "--side", currentLine.side,
      ]);
    },
  );

  hunk.registerCommand({ id: "approve", title: "Approve the comment, or hold it back", key: "Y" }, async (ctx) => {
    const note = await commentNoteAtSelection(ctx);
    if (!note) return;
    const result = await runAndReport(ctx, ["comment", "approve", "--toggle", note.id]);
    if (result.ok) ctx.notify(firstLine(result.message));
  });

  hunk.registerCommand({ id: "dropComment", title: "Drop the comment", key: "-" }, async (ctx) => {
    const note = await commentNoteAtSelection(ctx);
    if (!note) return;
    const result = await runAndReport(ctx, ["comment", "rm", note.id]);
    if (result.ok) ctx.notify(firstLine(result.message));
  });

  hunk.registerCommand({ id: "chat", title: "Summon or dismiss the guide", key: "A" }, (ctx) => {
    void runAndReport(ctx, ["chat"]);
  });

  hunk.registerCommand({ id: "draftHere", title: "Ask the guide to draft a comment on this line", key: "C" }, (ctx) => {
    const { file, currentLine } = ctx.selection;
    if (!file || !currentLine) {
      ctx.notify("Move to a line first", "warning");
      return;
    }
    void runAndReport(ctx, [
      "chat", "show", "--draft",
      "--file", file.path, "--line", String(currentLine.line), "--side", currentLine.side,
    ]);
  });

  hunk.registerCommand({ id: "askHere", title: "Ask the guide about this line", key: "@" }, (ctx) => {
    const { file, currentLine } = ctx.selection;
    if (!file) {
      ctx.notify("Move to a file or line first", "warning");
      return;
    }
    const args = ["chat", "show", "--file", file.path];
    if (currentLine) {
      args.push("--line", String(currentLine.line), "--side", currentLine.side);
    }
    void runAndReport(ctx, args);
  });

  hunk.registerCommand({ id: "nits", title: "Show or fold this step's nits", key: "x" }, (ctx) => {
    void runAndReport(ctx, ["nits"]);
  });

  hunk.registerCommand({ id: "openPR", title: "Open the pull request, or the posted review, on GitHub", key: "o" }, (ctx) => {
    void runAndReport(ctx, ["web"]);
  });

  hunk.registerCommand({ id: "wholeFiles", title: "Show this step's files whole", key: "Z" }, (ctx) => {
    const current = snapshot.review && isBrowsing(snapshot.review.phase) ? snapshot.review.current : 0;
    if (current === 0) {
      ctx.notify("The whole diff is already showing");
      return;
    }
    publish({ wholeStep: snapshot.wholeStep === current ? 0 : current });
  });

  hunk.registerCommand({ id: "editSummary", title: "Edit the review summary in your editor", key: "S" }, async (ctx) => {
    if (snapshot.review?.phase !== "wrapup") {
      ctx.notify("The summary is written at the wrap-up", "warning");
      return;
    }
    await runAndReport(ctx, ["summary", "edit"]);
  });

  hunk.registerCommand({ id: "wrapUp", title: "Wrap up or submit the review", key: "W" }, async (ctx) => {
    if (snapshot.review?.phase === "submitted") {
      ctx.notify("This review is already submitted");
      return;
    }
    // CI may have finished since the review began, and the final screen
    // should say how it stands now.
    const checked = run(["checks", "--quiet"]);
    if (snapshot.review?.phase !== "wrapup") {
      const result = await runAndReport(ctx, ["wrapup", "--quiet"]);
      if (result.ok) ctx.notify("Wrapping up: the guide is writing the summary");
      return;
    }
    // One menu chooses how the review concludes, and a confirm that says
    // exactly what goes out posts it. A decision the guide recorded when the
    // person asked for one comes first, so Return takes it.
    const review = snapshot.review;
    const editSummary = "Edit the summary";
    const goBack = "Back to the walkthrough";
    const onlyReason = commentOnlyReason(review.pr);
    const allowed = onlyReason ? ["Comment only"] : Object.keys(decisions);
    const labels = allowed.sort(
      (a, b) => Number(decisions[b] === review.event) - Number(decisions[a] === review.event),
    );
    const approval = approvalLine(review.pr);
    const choice = await ctx.dialogs.select({
      title: `${approval ? `${approval} ` : ""}How should your review of #${review.pr.number} conclude?`,
      options: [...labels, editSummary, goBack],
    });
    if (choice === null) return;
    if (choice === editSummary) {
      await runAndReport(ctx, ["summary", "edit"]);
      return;
    }
    if (choice === goBack) {
      await runAndReport(ctx, ["step", "show", "overview", "--quiet"]);
      return;
    }
    const event = decisions[choice];
    // The menu may have been open a while, so what is about to go out is
    // read again, once the checks are in.
    await checked;
    // The watcher may not have fired yet for what the check just saved.
    readReview();
    const latest = snapshot.review ?? review;
    if (latest.phase !== "wrapup") {
      ctx.notify("The review changed while the menu was open. Press again to post it.", "warning");
      return;
    }
    const latestOnly = commentOnlyReason(latest.pr);
    if (event !== "comment" && latestOnly) {
      ctx.notify(`Only a comment review is allowed (${latestOnly}). Press again to post.`, "warning");
      return;
    }
    const approved = latest.comments.filter((c) => c.approved);
    const total = approved.length;
    const offDiff = approved.filter((c) => c.offDiff).length;
    const held = latest.comments.length - total;
    const checks = checksLine(latest.pr.checks);
    const warning =
      (checks.failed + checks.pending > 0 ? `${checks.text}. ` : "") +
      (offDiff > 0 ? `${offDiff} off-diff comment${offDiff === 1 ? "" : "s"} will be added to the summary. ` : "") +
      (held > 0 ? `${held} pending comment${held === 1 ? " is" : "s are"} not approved and will stay behind. ` : "");
    const confirmed = await ctx.dialogs.confirm({
      title: `${choice}: post the summary and ${total} comment${total === 1 ? "" : "s"} to #${review.pr.number}?`,
      body: `${warning}This posts to GitHub and cannot be taken back from here.`,
      confirmLabel: "post",
    });
    if (!confirmed) return;
    // The guide can change the review while the dialog is up. What posts is
    // what the dialog described, or nothing.
    readReview();
    const now = snapshot.review ?? latest;
    const going = latest.comments.filter((c) => c.approved);
    const same =
      now.phase === "wrapup" &&
      now.summary === latest.summary &&
      JSON.stringify(now.comments.filter((c) => c.approved)) === JSON.stringify(going);
    if (!same) {
      ctx.notify("The review changed while you were confirming. Nothing was posted. Press again.", "warning");
      return;
    }
    const result = await runAndReport(ctx, [
      "submit", "--yes", "--event", event, "--only", going.map((c) => c.id).join(","),
    ]);
    if (result.ok) ctx.notify(firstLine(result.message));
  });

  hunk.on("startup", (_event, ctx) => {
    readReview();
    // Hunk announces startup before its session can be reached from outside,
    // so the sync that shows the saved comments again has to wait for it.
    void run(["sync", "--quiet", "--wait", "20s"]);
    void run(["checks", "--quiet"]);
    try {
      // A watcher that is not unref'd keeps Hunk's process alive after the
      // person quits, with the screen already gone.
      watch(reviewDir, (_change, name) => {
        if (name === "review.json") readReview();
      }).unref();
    } catch (error) {
      ctx.notify(`prguide cannot watch ${reviewDir}: ${error}`, "error");
    }
  });
  hunk.on("changeset_loaded", ({ changeset }) => publish({ files: changeset.files }));
  hunk.on("session_reload", ({ changeset }) => publish({ files: changeset.files }));
  hunk.on("note_changed", ({ kind, note }) => {
    if (kind === "removed") void run(["note", "forget", note.id]);
    else if (note.source === "user") void run(["sync", "--quiet"]);
  });
}
