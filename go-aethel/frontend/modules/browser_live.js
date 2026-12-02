// STATUS: DIAMANT VGT SUPREME
//
// ═══════════════════════════════════════════════════════════════════════════
// BROWSER SIDECAR
// ═══════════════════════════════════════════════════════════════════════════
//
// Shows what the agent's browser is doing, as a column beside the work surface.
//
// COMPOSITION. The view is a sidecar inspector, not a strip under the conversation. It
// occupies its own column and the conversation narrows but stays operable, so the operator
// can read and type while watching. A bottom strip made the two compete for the same
// vertical space, and the conversation always won because it is the taller element.
//
// SCOPING. The host is placed as a sibling of the view panels inside the view container,
// and that container is marked so only this module restyles it. Nineteen view panels live
// there; turning it into a flex row unconditionally would restyle all of them.
//
// POLLING. State and frame run on different clocks. State is small JSON on a timer; the
// frame is fetched only when `captured_at` reports a new capture. Polling the image on a
// timer would re-download an identical PNG several times a second for no new information.
//
// DETACHED. Opening the view in its own window leaves a stub rather than closing the
// column, and the main window stops polling: two windows polling one state would double
// the capture work and race each other's frames.
//
// SECURITY. The frame is an <img> source, so it is decoded as an image and never as
// markup. The popup is assembled with createElement — document.write is used nowhere. Page
// URLs and titles are written with textContent. There is no innerHTML in this file.

const POLL_INTERVAL_MS = 1200;
const REQUEST_TIMEOUT_MS = 6000;
const STALE_AFTER_SECONDS = 90;
const POPUP_NAME = "aethel-browser-live";
const POPUP_FEATURES = "width=1280,height=900,menubar=no,toolbar=no,location=no,status=no";

import { STATUS_LABEL, STATUS_TONE, element, formatAge, describeHost, buildViewport } from "./browser_live_view.js";

/**
 * mountBrowserView renders the viewport into a host and keeps it current.
 *
 * options.detachable adds the detach control; the detached window mounts with it disabled,
 * because a window cannot be detached from itself.
 */
export function mountBrowserView(host, options = {}) {
  if (!host) throw new Error("Browser-Ansicht: kein Ziel-Container");

  const settings = {
    apiBase: String(options.apiBase || (window.state && window.state.API_BASE) || ""),
    pollIntervalMs: Number(options.pollIntervalMs) || POLL_INTERVAL_MS,
    autoExpand: options.autoExpand !== false,
    detachable: options.detachable !== false,
    onDetach: typeof options.onDetach === "function" ? options.onDetach : null,
  };

  const ui = buildViewport();
  // Removed rather than hidden: the detached window does not load the stylesheet that
  // defines `.hidden`, so hiding it there would leave the control visible and inert.
  if (!settings.detachable) ui.detach.remove();
  host.replaceChildren(ui.head, ui.urlRow, ui.stage, ui.detachedNote, ui.foot);

  let destroyed = false;
  let inFlightState = null;
  let inFlightFrame = null;
  let timer = null;
  // Starts collapsed. It used to start expanded, so the panel opened itself before there
  // was anything to show and then closed again on the first idle poll — and opening it by
  // hand while idle was undone by that same rule on the next tick, because the rule only
  // asked whether the operator had *closed* it and never whether they had opened it.
  let expanded = options.startExpanded === true;
  let frameKey = "";
  let lastPayload = null;
  let consecutiveFailures = 0;
  let paused = false;
  // null until the operator touches the control, then "open" or "closed" and never reset.
  // While it is null the panel may reveal itself; once it is set, no automatic rule touches
  // the state again. A single record of the last explicit choice answers both failures the
  // earlier single-purpose flag caused.
  let userChoice = null;

  function applyExpanded() {
    host.dataset.expanded = expanded ? "true" : "false";
    ui.toggle.textContent = expanded ? "Einklappen" : "Anzeigen";
    ui.toggle.setAttribute("aria-expanded", expanded ? "true" : "false");
  }

  ui.toggle.addEventListener("click", () => {
    expanded = !expanded;
    // The choice is recorded, not just the state. Without it the next renderState treats a
    // deliberate collapse as "not yet revealed" and undoes it.
    userChoice = expanded ? "open" : "closed";
    applyExpanded();
    // Opening is the moment the frame matters, so it is fetched at once rather than at the
    // next poll.
    if (expanded && lastPayload && !paused) loadFrame(lastPayload);
  });

  if (settings.detachable) {
    ui.detach.addEventListener("click", () => {
      if (settings.onDetach) settings.onDetach();
    });
  }

  function renderState(payload) {
    lastPayload = payload;

    const status = String(payload.status || "idle");
    const tone = STATUS_TONE[status] || "idle";
    const age = Number(payload.age_seconds);

    host.dataset.tone = tone;
    host.dataset.status = status;

    ui.stateLabel.textContent = STATUS_LABEL[status] || status;
    ui.ageNode.textContent = formatAge(age);

    // A frame older than the freshness window is reported as stale rather than quietly
    // relabelled. The operator has to know the view is a memory, not a mirror.
    const stale = status === "ready" && Number.isFinite(age) && age > STALE_AFTER_SECONDS;
    host.dataset.stale = stale ? "true" : "false";
    if (stale) ui.ageNode.textContent = formatAge(age) + " · nicht aktuell";

    const title = String(payload.title || "").trim();
    const url = String(payload.url || "").trim();

    if (status === "idle" || (!url && !title)) {
      ui.titleNode.textContent = "Kein Browserzugriff in dieser Sitzung";
      ui.urlNode.textContent = "—";
      ui.urlNode.title = "";
      ui.placeholder.classList.remove("hidden");
      ui.frame.classList.add("hidden");
      ui.foot.textContent = "";
      frameKey = "";
      // The rail stays visible even with nothing to show; only the operator may open it.
      // This used to force it closed on every idle poll regardless of what the operator had
      // just done, so opening it by hand lasted about one second.
      if (userChoice === null) {
        expanded = false;
        applyExpanded();
      }
      return;
    }

    ui.titleNode.textContent = title || describeHost(url);
    ui.urlNode.textContent = describeHost(url);
    ui.urlNode.title = url;

    if (status === "failed") {
      const failure = String(payload.failure || "").trim();
      ui.placeholder.textContent = failure
        ? "Der letzte Aufruf ist fehlgeschlagen: " + failure
        : "Der letzte Browseraufruf ist fehlgeschlagen.";
      ui.placeholder.classList.remove("hidden");
      ui.frame.classList.add("hidden");
    } else {
      ui.placeholder.classList.add("hidden");
      ui.frame.classList.remove("hidden");
    }

    ui.foot.textContent = stale
      ? "Die Ansicht zeigt den letzten erfassten Stand. Aethel liest die Seite; der Screenshot entsteht bei jedem Aufruf neu."
      : "Aethel liest die Seite; der Screenshot entsteht bei jedem Aufruf neu.";

    // Reveal the first frame once. After the operator has made a choice, nothing here
    // touches the state at all — in either direction.
    if (settings.autoExpand && status !== "failed" && !expanded && userChoice === null) {
      expanded = true;
      applyExpanded();
    }
  }

  function loadFrame(payload) {
    const capturedAt = String(payload && payload.captured_at ? payload.captured_at : "");
    const status = String(payload && payload.status ? payload.status : "");
    if (!capturedAt || status === "idle") return;
    // The capture timestamp is the cache key: a new frame exists exactly when a new capture
    // happened, so the image is re-requested only then.
    if (capturedAt === frameKey) return;
    frameKey = capturedAt;

    if (inFlightFrame) inFlightFrame.abort();
    inFlightFrame = new AbortController();
    const url = settings.apiBase + "/v1/sphere/browser/screenshot?t=" + encodeURIComponent(capturedAt);

    fetch(url, { signal: inFlightFrame.signal, cache: "no-store" })
      .then((response) => {
        if (!response.ok) throw new Error("HTTP " + response.status);
        return response.blob();
      })
      .then((blob) => {
        if (destroyed) return;
        const objectURL = URL.createObjectURL(blob);
        const previous = ui.frame.dataset.objectUrl;
        ui.frame.src = objectURL;
        ui.frame.dataset.objectUrl = objectURL;
        // An object URL is a handle, not a value: without this the browser holds every
        // frame of the session in memory.
        if (previous) URL.revokeObjectURL(previous);
      })
      .catch((error) => {
        if (destroyed || (error && error.name === "AbortError")) return;
        frameKey = "";
      })
      .finally(() => {
        inFlightFrame = null;
      });
  }

  async function loadState() {
    if (destroyed || paused) return;
    inFlightState = new AbortController();
    const timeout = window.setTimeout(() => {
      if (inFlightState) inFlightState.abort();
    }, REQUEST_TIMEOUT_MS);
    try {
      const response = await fetch(settings.apiBase + "/v1/sphere/browser/view", {
        signal: inFlightState.signal,
        cache: "no-store",
      });
      if (!response.ok) throw new Error("HTTP " + response.status);
      const payload = await response.json();
      if (destroyed) return;
      consecutiveFailures = 0;
      host.dataset.reachable = "true";
      renderState(payload);
      loadFrame(payload);
    } catch (error) {
      if (destroyed) return;
      consecutiveFailures++;
      // Two misses before contact is reported lost: one dropped poll is noise, and a panel
      // that flickers to "unreachable" on noise teaches the operator to ignore it.
      if (consecutiveFailures >= 2) {
        host.dataset.reachable = "false";
        ui.stateLabel.textContent = "nicht erreichbar";
        host.dataset.tone = "fault";
        ui.ageNode.textContent = "";
        ui.foot.textContent = "Die Browser-Ansicht antwortet nicht. Der Agent läuft davon unabhängig weiter.";
      }
    } finally {
      window.clearTimeout(timeout);
      inFlightState = null;
    }
  }

  function schedule() {
    if (destroyed || settings.pollIntervalMs <= 0) return;
    timer = window.setTimeout(async () => {
      // Polling stops while the window is hidden: a background tab cannot be watched, and
      // the capture it would trigger on the server costs real work.
      if (!document.hidden) await loadState();
      schedule();
    }, settings.pollIntervalMs);
  }

  const onVisibility = () => {
    if (!document.hidden && !destroyed && !paused) void loadState();
  };
  document.addEventListener("visibilitychange", onVisibility);

  applyExpanded();
  host.dataset.reachable = "true";
  void loadState().then(schedule);

  return {
    refresh: loadState,
    setExpanded(value) {
      expanded = Boolean(value);
      applyExpanded();
      if (expanded && lastPayload && !paused) loadFrame(lastPayload);
    },
    setPaused(value) {
      paused = Boolean(value);
      if (paused) {
        if (inFlightState) inFlightState.abort();
        if (inFlightFrame) inFlightFrame.abort();
        if (timer) window.clearTimeout(timer);
      } else {
        void loadState();
      }
    },
    destroy() {
      destroyed = true;
      if (timer) window.clearTimeout(timer);
      if (inFlightState) inFlightState.abort();
      if (inFlightFrame) inFlightFrame.abort();
      document.removeEventListener("visibilitychange", onVisibility);
      if (ui.frame.dataset.objectUrl) URL.revokeObjectURL(ui.frame.dataset.objectUrl);
      host.replaceChildren();
    },
  };
}

/**
 * openDetachedWindow opens the view in its own window.
 *
 * The document is assembled with createElement. document.write is not used: it replaces the
 * document it is called on, which is exactly the primitive a hostile string would want, and
 * it is on the forbidden list for that reason.
 */
function openDetachedWindow(apiBase) {
  const popup = window.open("", POPUP_NAME, POPUP_FEATURES);
  if (!popup) return null;

  const doc = popup.document;
  doc.title = "Aethel — Browser";
  while (doc.head.firstChild) doc.head.removeChild(doc.head.firstChild);
  while (doc.body.firstChild) doc.body.removeChild(doc.body.firstChild);

  const meta = doc.createElement("meta");
  meta.setAttribute("charset", "utf-8");
  doc.head.append(meta);

  // The same stylesheets the main window uses, so the detached view is the same component
  // rather than a lookalike. Same origin, so they come from the cache.
  for (const href of ["styles/tokens.css", "styles/browser-live.css"]) {
    const link = doc.createElement("link");
    link.rel = "stylesheet";
    link.href = href;
    doc.head.append(link);
  }

  const host = doc.createElement("section");
  host.id = "browser-live-detached";
  host.className = "browser-live";
  doc.body.append(host);
  doc.documentElement.style.cssText = "height:100%;background:#05090d";
  doc.body.style.cssText = "margin:0;height:100%;background:#05090d;display:flex";
  host.style.width = "100%";
  host.style.borderLeft = "none";

  const view = mountBrowserView(host, { apiBase, autoExpand: true, detachable: false });
  popup.focus();
  return { popup, view };
}

/**
 * mountBrowserSidecar places the sidecar beside the work surface and returns its handle.
 *
 * The host is a sibling of the view panels inside the view container, and the container is
 * marked so only this module restyles it.
 *
 * Idempotent. Calling it a second time returns the handle of the instance already
 * mounted instead of attaching another view to the same host. Two views on one host is not
 * a theoretical concern: each installs its own control into the same element, and both keep
 * polling and writing `data-expanded`, so the label the operator clicks belongs to one
 * instance while the state the stylesheet reads is being overwritten by the other. The
 * result is a control whose label and effect disagree by one step, which is precisely the
 * fault this guard removes.
 */
const sidecarHandles = new WeakMap();

export function mountBrowserSidecar(options = {}) {
  const hostId = "browser-live-sidecar";
  let host = document.getElementById(hostId);
  let container = null;
  let addedMarker = false;

  if (host) {
    const existing = sidecarHandles.get(host);
    if (existing) return existing;
  }

  if (!host) {
    const anchorView = document.getElementById(options.anchorId || "view-chat");
    if (!anchorView) return null;
    container = anchorView.parentElement;
    if (!container) return null;

    host = element("aside", "browser-live");
    host.id = hostId;
    host.setAttribute("aria-label", "Live-Ansicht des Agenten-Browsers");
    container.append(host);
    container.classList.add("has-browser-sidecar");
    addedMarker = true;
  } else {
    container = host.parentElement;
  }

  let detached = null;
  let watcher = null;

  function reattach() {
    if (watcher) {
      window.clearInterval(watcher);
      watcher = null;
    }
    if (detached) {
      detached.view.destroy();
      detached = null;
    }
    host.dataset.detached = "false";
    host.querySelector(".browser-live-detached-note")?.classList.add("hidden");
    view.setPaused(false);
  }

  const view = mountBrowserView(host, {
    ...options,
    detachable: true,
    onDetach() {
      if (detached && !detached.popup.closed) {
        detached.popup.focus();
        return;
      }
      const opened = openDetachedWindow(options.apiBase || (window.state && window.state.API_BASE) || "");
      if (!opened) {
        // A blocked popup is a normal browser outcome, so it is reported rather than
        // treated as a fault: the in-page view keeps working.
        host.dataset.detachBlocked = "true";
        return;
      }
      detached = opened;
      host.dataset.detached = "true";
      host.querySelector(".browser-live-detached-note")?.classList.remove("hidden");
      // One poller, one state. Two windows polling would double the capture work and race
      // each other's frames.
      view.setPaused(true);

      host.querySelector(".browser-live-reattach")?.addEventListener("click", () => {
        if (detached && !detached.popup.closed) detached.popup.close();
        reattach();
      });
      watcher = window.setInterval(() => {
        if (detached && detached.popup.closed) reattach();
      }, 1000);
    },
  });

  const handle = {
    refresh: view.refresh,
    setExpanded: view.setExpanded,
    destroy() {
      view.destroy();
      if (detached) {
        if (!detached.popup.closed) detached.popup.close();
        detached.view.destroy();
        detached = null;
      }
      if (watcher) window.clearInterval(watcher);
      if (addedMarker && container) container.classList.remove("has-browser-sidecar");
      // Released on destroy, so a deliberate teardown followed by a fresh mount works
      // rather than silently returning the disposed handle.
      sidecarHandles.delete(host);
    },
  };
  sidecarHandles.set(host, handle);
  return handle;
}

if (typeof window !== "undefined") {
  window.mountBrowserSidecar = mountBrowserSidecar;

  const startBrowserLive = () => {
    try {
      mountBrowserSidecar({ anchorId: "view-chat" });
    } catch (error) {
      // A panel that fails to mount reports it where the operator can see it. Swallowing
      // this into console.warn is how the sidecar was reported missing while the code was
      // present and no screen showed it.
      const fallback = document.querySelector(".console-container") || document.body;
      const report = document.createElement("pre");
      report.id = "browser-live-mount-error";
      report.style.cssText = "margin:10px 18px;padding:10px;border:1px solid #e08a8a;border-radius:8px;color:#e08a8a;font:10px/1.5 monospace;white-space:pre-wrap";
      report.textContent = "BROWSER-SIDECAR MOUNT FAILED: " + (error && error.message ? error.message : String(error));
      fallback.append(report);
    }
  };
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", startBrowserLive, { once: true });
  } else {
    startBrowserLive();
  }
}
