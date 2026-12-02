// Browser sidecar DOM helpers and viewport structure, moved verbatim from
// ./browser_live.js (repository 500-line rule). browser_live.js stays the public
// entry: it mounts the sidecar and re-exports the same two functions as before.
const STATUS_LABEL = {
  idle: "bereit",
  loading: "lädt",
  ready: "live",
  failed: "fehlgeschlagen",
};

// State is carried by the label word first; the tone only reinforces it, so the panel
// survives the grayscale test.
const STATUS_TONE = {
  idle: "idle",
  loading: "active",
  ready: "live",
  failed: "fault",
};

function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined && text !== null && text !== "") node.textContent = String(text);
  return node;
}

function formatAge(seconds) {
  const value = Number(seconds);
  if (!Number.isFinite(value) || value < 0) return "";
  if (value < 2) return "gerade eben";
  if (value < 60) return "vor " + value + " s";
  const minutes = Math.floor(value / 60);
  if (minutes < 60) return "vor " + minutes + " min";
  return "vor " + Math.floor(minutes / 60) + " h";
}

function describeHost(rawURL) {
  const value = String(rawURL || "").trim();
  if (!value) return "—";
  try {
    const parsed = new URL(value);
    return parsed.host + (parsed.pathname === "/" ? "" : parsed.pathname);
  } catch (error) {
    // A URL the browser cannot parse is still worth showing: it is what the agent reported.
    return value;
  }
}

/**
 * buildViewport assembles the viewport structure once.
 *
 * It is shared by the in-page sidecar and the detached window, so both render the same
 * component from the same code. Two copies of a panel drift; one cannot.
 */
function buildViewport() {
  const head = element("div", "browser-live-head");
  const identity = element("div", "browser-live-identity");
  const dot = element("span", "browser-live-dot");
  dot.setAttribute("aria-hidden", "true");
  const stateLabel = element("span", "browser-live-state", "bereit");
  const titleNode = element("span", "browser-live-title", "Kein Browserzugriff in dieser Sitzung");
  identity.append(dot, stateLabel, titleNode);

  const controls = element("div", "browser-live-controls");
  const ageNode = element("span", "browser-live-age", "");
  const detach = element("button", "browser-live-btn browser-live-detach", "Ablösen");
  detach.type = "button";
  detach.title = "In einem eigenen Fenster öffnen";
  const toggle = element("button", "browser-live-btn browser-live-toggle", "Einklappen");
  toggle.type = "button";
  controls.append(ageNode, detach, toggle);
  head.append(identity, controls);

  const urlRow = element("div", "browser-live-urlrow");
  const urlNode = element("span", "browser-live-url", "—");
  urlRow.append(urlNode);

  const stage = element("div", "browser-live-stage");
  const placeholder = element(
    "p",
    "browser-live-placeholder",
    "Noch kein Browserzugriff in dieser Sitzung. Sobald Aethel eine Seite aufruft, erscheint sie hier live. Alternativ ein Anliegen senden, zum Beispiel: Schau dir visiongaiatechnology.de an."
  );
  const frame = element("img", "browser-live-frame");
  frame.alt = "Live-Ansicht des Agenten-Browsers";
  frame.decoding = "async";
  stage.append(placeholder, frame);

  const detachedNote = element("div", "browser-live-detached-note hidden");
  const detachedText = element(
    "p",
    null,
    "Die Ansicht ist in einem eigenen Fenster geöffnet. Ziehe es auf einen zweiten Bildschirm oder schließe es, um sie hierher zurückzuholen."
  );
  const reattach = element("button", "browser-live-btn browser-live-reattach", "Zurückholen");
  reattach.type = "button";
  detachedNote.append(detachedText, reattach);

  const foot = element("p", "browser-live-foot", "");

  return { head, dot, stateLabel, titleNode, ageNode, toggle, detach, urlRow, urlNode, stage, placeholder, frame, detachedNote, reattach, foot };
}

export { STATUS_LABEL, STATUS_TONE, element, formatAge, describeHost, buildViewport };
