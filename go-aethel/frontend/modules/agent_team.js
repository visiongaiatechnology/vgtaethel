// STATUS: DIAMANT VGT SUPREME
//
// ═══════════════════════════════════════════════════════════════════════════
// AGENTEN-ROSTER
// ═══════════════════════════════════════════════════════════════════════════
//
// Shows who is working: which sub-agents are active right now, and which ones worked on
// the run currently in view.
//
// The data already exists. AgentRun carries parent_run_id, delegation_depth and
// delegated_run_ids over /v1/runs, so this module derives the tree rather than asking the
// backend for a second representation of the same fact. Two representations drift; one
// cannot.
//
// PLACEMENT. The panel is inserted before the composer inside the chat column, not
// appended to the view. As the last child of the view it landed below the composer and
// was squeezed into a clipped strip, which is what made it read as broken. It describes
// the run the composer drives, so it sits directly above it.
//
// PRESENCE. With nothing running and no run in view the panel sets itself to the empty
// state and leaves the layout. A permanent "nothing here" strip trains the eye to ignore
// the region it occupies.
//
// SECURITY. Every string that reaches the DOM comes from a run record, which is model and
// operator input. Nothing here is interpolated into markup: each node is built with
// createElement and filled with textContent. There is no innerHTML in this file, and that
// is deliberate rather than incidental — an objective is a sentence a model wrote, and it
// is rendered as text.

const STATUS_ORDER = ["running", "waiting_approval", "queued", "paused", "completed", "failed", "cancelled"];

const STATUS_LABEL = {
  running: "arbeitet",
  waiting_approval: "wartet auf Freigabe",
  queued: "in Warteschlange",
  paused: "pausiert",
  completed: "abgeschlossen",
  failed: "fehlgeschlagen",
  cancelled: "abgebrochen",
};

// STATUS_TONE maps a run status to a semantic tone, not a colour. The tone is applied as
// a data attribute and a custom property, so the palette stays in CSS where it belongs
// and a change of palette cannot require a change here.
const STATUS_TONE = {
  running: "active",
  waiting_approval: "attention",
  queued: "idle",
  paused: "attention",
  completed: "done",
  failed: "fault",
  cancelled: "fault",
};

const TONE_COLOR = {
  active: "var(--a-cyan)",
  attention: "var(--a-gold)",
  done: "var(--a-mint)",
  fault: "var(--a-red)",
  idle: "var(--a-text-micro)",
};

const POLL_INTERVAL_MS = 4000;
const COLLAPSE_KEY = "aethel.agentTeam.collapsed";

function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined && text !== null && text !== "") node.textContent = String(text);
  return node;
}

function describeObjective(run) {
  const objective = String(run.objective || "").trim();
  if (!objective) return run.id || "ohne Beschreibung";
  const firstLine = objective.split(/\r?\n/, 1)[0].trim();
  return firstLine.length > 180 ? firstLine.slice(0, 180) + "…" : firstLine;
}

function formatCost(value) {
  const amount = Number(value);
  if (!Number.isFinite(amount) || amount <= 0) return "";
  return "$" + amount.toFixed(4);
}

function formatDuration(run) {
  const started = Date.parse(run.created_at);
  if (!Number.isFinite(started)) return "";
  const ended = run.completed_at ? Date.parse(run.completed_at) : Date.now();
  if (!Number.isFinite(ended)) return "";
  const seconds = Math.max(0, Math.round((ended - started) / 1000));
  if (seconds < 60) return seconds + " s";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return minutes + " min";
  return Math.floor(minutes / 60) + " h " + (minutes % 60) + " min";
}

/**
 * buildTeamIndex groups runs into a delegation tree.
 *
 * Exported so it can be tested without a DOM: the tree derivation is the part that can be
 * wrong, and the rendering is the part that is easy to see.
 */
export function buildTeamIndex(runs) {
  const byId = new Map();
  const list = Array.isArray(runs) ? runs : [];
  for (const run of list) {
    if (run && typeof run.id === "string") byId.set(run.id, run);
  }

  const childrenOf = new Map();
  const roots = [];
  for (const run of byId.values()) {
    const parent = typeof run.parent_run_id === "string" ? run.parent_run_id : "";
    // A child whose parent is not in the payload is treated as a root rather than
    // dropped: showing it under the wrong heading is better than hiding that it ran.
    if (parent && byId.has(parent)) {
      if (!childrenOf.has(parent)) childrenOf.set(parent, []);
      childrenOf.get(parent).push(run);
    } else {
      roots.push(run);
    }
  }

  const sortRuns = (values) =>
    values.sort((left, right) => {
      const leftRank = STATUS_ORDER.indexOf(left.status);
      const rightRank = STATUS_ORDER.indexOf(right.status);
      if (leftRank !== rightRank) {
        return (leftRank < 0 ? STATUS_ORDER.length : leftRank) - (rightRank < 0 ? STATUS_ORDER.length : rightRank);
      }
      return String(left.created_at || "").localeCompare(String(right.created_at || ""));
    });

  for (const children of childrenOf.values()) sortRuns(children);
  sortRuns(roots);

  return { byId, childrenOf, roots };
}

/**
 * collectTeamFor gives the workers that belong to one run: its direct children, and
 * everything they in turn delegated.
 *
 * Delegation is one level deep by policy, but the walk does not assume that. A record
 * written by an older or a differently configured build must still be rendered truthfully
 * rather than truncated to what the current limit allows.
 */
export function collectTeamFor(index, runId) {
  const collected = [];
  const seen = new Set();
  const queue = [runId];
  while (queue.length > 0) {
    const current = queue.shift();
    for (const child of index.childrenOf.get(current) || []) {
      if (seen.has(child.id)) continue;
      seen.add(child.id);
      collected.push(child);
      queue.push(child.id);
    }
  }
  return collected;
}

function renderRunRow(run, options) {
  const tone = STATUS_TONE[run.status] || "idle";

  const row = element("li", "agent-team-row");
  row.dataset.status = String(run.status || "unknown");
  row.dataset.tone = tone;
  row.dataset.runId = run.id || "";
  row.style.setProperty("--row-tone", TONE_COLOR[tone] || TONE_COLOR.idle);

  const head = element("div", "agent-team-row-head");
  head.append(
    element("span", "agent-team-name", run.profile_id || "profil unbekannt"),
    element("span", "agent-team-state", STATUS_LABEL[run.status] || run.status || "unbekannt")
  );
  row.append(head);

  row.append(element("p", "agent-team-objective", describeObjective(run)));

  const facts = [];
  if (run.agent_turn || run.max_agent_turns) {
    facts.push("Zug " + (run.agent_turn || 0) + "/" + (run.max_agent_turns || "?"));
  }
  if (run.tool_calls) facts.push(run.tool_calls + " Werkzeuge");
  const duration = formatDuration(run);
  if (duration) facts.push(duration);
  const cost = formatCost(run.spent_usd || run.estimated_cost_usd);
  if (cost) facts.push(cost);
  if (run.failure_reason) facts.push(String(run.failure_reason).slice(0, 180));
  if (facts.length > 0) row.append(element("p", "agent-team-facts", facts.join(" · ")));

  // A button rather than a div, so the row is reachable by keyboard without inventing a
  // role for it.
  const open = element("button", "agent-team-open", "Lauf");
  open.type = "button";
  open.title = "Diesen Lauf öffnen";
  open.setAttribute("aria-label", "Lauf von " + (run.profile_id || run.id) + " öffnen");
  open.addEventListener("click", () => {
    if (typeof options.onSelect === "function" && run.id) options.onSelect(run.id);
  });
  row.append(open);

  return row;
}

function renderZone(title, runs, options) {
  const zone = element("div", "agent-team-zone");
  zone.append(element("h3", "agent-team-zone-title", title));
  const list = element("ul", "agent-team-list");
  list.setAttribute("aria-label", title);
  for (const run of runs) list.append(renderRunRow(run, options));
  zone.append(list);
  return zone;
}

function renderInto(container, runs, options) {
  const body = container.querySelector(".agent-team-body");
  const countNode = container.querySelector(".agent-team-count");
  if (!body) return;

  body.replaceChildren();

  const index = buildTeamIndex(runs);
  const activeRunId = String(options.activeRunId || "");
  const focusRun = activeRunId && index.byId.has(activeRunId) ? index.byId.get(activeRunId) : null;

  // Who is working right now, across every run. This is the question an operator asks
  // first, so it is answered before anything is filtered by run.
  const activeWorkers = [];
  for (const run of index.byId.values()) {
    if ((run.status === "running" || run.status === "waiting_approval") && (run.delegation_depth || 0) > 0) {
      activeWorkers.push(run);
    }
  }

  const team = focusRun ? collectTeamFor(index, focusRun.id) : [];

  // Nothing running and nothing to show for the current run: the panel leaves rather than
  // holding the region open with an apology.
  if (activeWorkers.length === 0 && team.length === 0) {
    container.dataset.state = "empty";
    if (countNode) countNode.textContent = "";
    return;
  }
  container.dataset.state = "ready";

  // The count is the headline fact: how many workers are alive right now, falling back to
  // how many worked on the run in view.
  if (countNode) {
    countNode.textContent = activeWorkers.length > 0
      ? activeWorkers.length + " aktiv"
      : team.length + " in diesem Lauf";
  }

  if (activeWorkers.length > 0) {
    body.append(renderZone("Jetzt aktiv", activeWorkers, options));
  }

  if (focusRun) {
    const zone = element("div", "agent-team-zone");
    zone.append(element("h3", "agent-team-zone-title", "Unteragenten dieses Laufs"));
    if (team.length === 0) {
      zone.append(
        element("p", "agent-team-summary", "Dieser Lauf hat nichts delegiert — die Arbeit lief im Hauptlauf.")
      );
    } else {
      const done = team.filter((run) => run.status === "completed").length;
      const lost = team.filter((run) => run.status === "failed" || run.status === "cancelled").length;
      const summary = [team.length + (team.length === 1 ? " Unteragent" : " Unteragenten")];
      if (done) summary.push(done + " abgeschlossen");
      if (lost) summary.push(lost + " ohne Ergebnis");
      zone.append(element("p", "agent-team-summary", summary.join(" · ")));
      const list = element("ul", "agent-team-list");
      list.setAttribute("aria-label", "Unteragenten des angezeigten Laufs");
      for (const run of team) list.append(renderRunRow(run, options));
      zone.append(list);
    }
    body.append(zone);
  }
}

/**
 * mountAgentTeam attaches the roster to a host element and keeps it current.
 *
 * Returns a handle with refresh(), setActiveRun() and destroy(). destroy() clears the
 * interval and aborts any in-flight poll: a panel that keeps fetching after it was
 * removed is a leak, and it is the kind that only shows up after a long session.
 */
export function mountAgentTeam(host, options = {}) {
  if (!host) throw new Error("Agententeam: kein Ziel-Container");

  const settings = {
    apiBase: String(options.apiBase || (window.state && window.state.API_BASE) || ""),
    activeRunId: String(options.activeRunId || ""),
    onSelect: options.onSelect,
    pollIntervalMs: Number(options.pollIntervalMs) || POLL_INTERVAL_MS,
  };

  // The header is built once and never replaced, so the collapse control keeps its focus
  // and its state across polls.
  const head = element("div", "agent-team-head");
  const title = element("div", "agent-team-title");
  title.append(element("span", null, "Agenten"), element("span", "agent-team-count", ""));

  const toggle = element("button", "agent-team-toggle", "Einklappen");
  toggle.type = "button";

  let collapsed = false;
  try {
    collapsed = window.localStorage.getItem(COLLAPSE_KEY) === "true";
  } catch (error) {
    // A blocked storage API is not a reason to break the panel.
    collapsed = false;
  }

  const applyCollapsed = () => {
    host.dataset.collapsed = collapsed ? "true" : "false";
    toggle.textContent = collapsed ? "Ausklappen" : "Einklappen";
    toggle.setAttribute("aria-expanded", collapsed ? "false" : "true");
  };
  toggle.addEventListener("click", () => {
    collapsed = !collapsed;
    applyCollapsed();
    try {
      window.localStorage.setItem(COLLAPSE_KEY, collapsed ? "true" : "false");
    } catch (error) {
      // Persistence is a convenience, not a requirement.
    }
  });

  head.append(title, toggle);
  const body = element("div", "agent-team-body");
  host.replaceChildren(head, body);
  applyCollapsed();

  let destroyed = false;
  let inFlight = null;
  let timer = null;

  async function load() {
    if (destroyed) return;
    inFlight = new AbortController();
    try {
      const response = await fetch(settings.apiBase + "/v1/runs", { signal: inFlight.signal });
      if (!response.ok) throw new Error("HTTP " + response.status);
      const payload = await response.json();
      if (destroyed) return;
      const runs = Array.isArray(payload) ? payload : Array.isArray(payload.runs) ? payload.runs : [];
      renderInto(host, runs, settings);
    } catch (error) {
      if (destroyed || (error && error.name === "AbortError")) return;
      // A failed poll must not blank the panel: the previous roster is still the best
      // information available. Only a panel that has never loaded reports the failure.
      if (host.dataset.state !== "ready") host.dataset.state = "empty";
    } finally {
      inFlight = null;
    }
  }

  function schedule() {
    if (destroyed || settings.pollIntervalMs <= 0) return;
    timer = window.setTimeout(async () => {
      await load();
      schedule();
    }, settings.pollIntervalMs);
  }

  host.dataset.state = "loading";
  load().then(schedule);

  return {
    refresh: load,
    setActiveRun(runId) {
      settings.activeRunId = String(runId || "");
      return load();
    },
    destroy() {
      destroyed = true;
      if (timer) window.clearTimeout(timer);
      if (inFlight) inFlight.abort();
      host.replaceChildren();
    },
  };
}

/**
 * mountAgentTeamPanel finds or creates the host and mounts the roster in it.
 *
 * It inserts ahead of the composer inside the chat column. Appending to the view instead
 * put the panel after the composer and clipped it, which is the defect this placement
 * corrects.
 */
export function mountAgentTeamPanel(options = {}) {
  const hostId = options.hostId || "agent-team-roster";
  let host = document.getElementById(hostId);
  if (!host) {
    const view = document.getElementById(options.anchorId || "view-chat");
    if (!view) return null;
    host = element("section", "agent-team-panel hidden");
    host.id = hostId;
    host.setAttribute("aria-label", "Unteragenten und Teamstatus");
    const composer = view.querySelector(".input-panel");
    if (composer && composer.parentElement === view) {
      view.insertBefore(host, composer);
    } else {
      view.append(host);
    }
  }
  return mountAgentTeam(host, options);
}

if (typeof window !== "undefined") {
  window.mountAgentTeamPanel = mountAgentTeamPanel;

  // Self-mounting keeps the chat view and the code workspace from each needing their own
  // wiring: both only have to provide a place for it, and neither has to know when the
  // other is present.
  const startRoster = () => {
    try {
      mountAgentTeamPanel({ anchorId: "view-chat" });
    } catch (error) {
      // A panel that cannot mount must not break the shell it mounts into.
      console.warn("Agententeam-Panel konnte nicht eingebunden werden", error);
    }
  };
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", startRoster, { once: true });
  } else {
    startRoster();
  }
}
