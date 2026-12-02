// STATUS: DIAMANT VGT SUPREME
// Overlay-aware placement for the shared 2D fallback banner.
//
// Global Watch stacks floating HUD / command-bar / feed panels above the globe
// canvas and Shadow adds telemetry/selection overlays plus a browser sidecar.
// The fallback canvas must stay BELOW those panels (they stay visible and
// interactive), while the diagnostic banner + retry must stay ABOVE them and,
// where the layout allows it, out of their way. This leaf module owns only that
// placement: it keeps `globe_fallback.js` (the class) and
// `globe_fallback_render.js` (canvas primitives + CSS) reviewable and below the
// 500-line budget.
//
// Stacking contract (injected CSS): the `.globe-fallback` wrapper creates no
// stacking context, `.globe-fallback-canvas` paints at z-index 20 (above the
// dead Cesium stage, below every floating panel) and `.globe-fallback-banner`
// paints at z-index 120 (above every floating panel).

const BANNER_MARGIN = 10;
const BANNER_MIN_WIDTH = 180;
const BANNER_MAX_WIDTH = 720;

// Panels that can overlap a globe host; absent selectors are simply skipped, so
// the same rule serves Global Watch and Shadow OSINT.
const OVERLAY_AVOID_SELECTORS = [
  '.gw-extended-commandbar', '#gw-risk-hud', '#gw-contact-hud', '#gw-selection-panel',
  '#gw-explain-drawer', '#gw-map-coords', '.gw-globe-footer',
  '.shadow-globe-telemetry', '.shadow-globe-selection', '#shadow-flash',
  '#browser-live-sidecar', '.browser-live-head',
];

function overlayOverlap(a, b) {
  const width = Math.min(a.right, b.right) - Math.max(a.left, b.left);
  const height = Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top);
  return width > 0 && height > 0 ? width * height : 0;
}

function fallbackAvoidRects(hostRect, viewportHeight) {
  const rects = [];
  for (const selector of OVERLAY_AVOID_SELECTORS) {
    const element = document.querySelector(selector);
    if (!element || !element.getClientRects || element.getClientRects().length === 0) continue;
    const rect = element.getBoundingClientRect();
    if (rect.width < 24 || rect.height < 18) continue;
    const mapped = {
      left: rect.left - hostRect.left,
      top: rect.top - hostRect.top,
      right: rect.right - hostRect.left,
      bottom: rect.bottom - hostRect.top,
    };
    if (mapped.bottom <= 0 || mapped.top >= viewportHeight) continue;
    rects.push(mapped);
  }
  return rects;
}

/**
 * Position banner + retry on the highest spot that does not overlap a floating
 * panel. If the host is too crowded (e.g. GW mobile, where the feed panel covers
 * most of the globe), pick the least-overlapping spot — stacking still guarantees
 * the banner stays readable and the retry clickable above the panels.
 */
export function layoutFallbackBanner(wrapper, banner, host) {
  if (!banner || !host || !document.body?.contains?.(host)) return null;
  const hostRect = host.getBoundingClientRect();
  const hostWidth = Math.round(hostRect.width);
  const hostHeight = Math.round(hostRect.height);
  if (hostWidth < 120 || hostHeight < 120) return null;
  // Only the visible part of the host can carry a usable banner (mobile layouts
  // place the Shadow globe partly below the fold).
  const visibleHeight = Math.max(80, Math.min(hostHeight, window.innerHeight - hostRect.top));
  const maxWidth = Math.max(BANNER_MIN_WIDTH, Math.min(BANNER_MAX_WIDTH, hostWidth - BANNER_MARGIN * 2));
  const avoids = fallbackAvoidRects(hostRect, visibleHeight);
  wrapper?.classList.toggle('globe-fallback--compact', hostWidth < 480);
  banner.style.transform = 'none';
  banner.style.right = 'auto';
  let bestClear = null; // highest intrusion-free spot (top priority: stay high)
  let bestAny = null; // least-overlap spot when the host is too crowded
  const isTactical = wrapper?.classList?.contains('globe-fallback--tactical');
  let widths = [];
  if (isTactical) {
    banner.style.width = 'max-content';
    const natural = Math.round(banner.getBoundingClientRect().width);
    if (natural > 0) widths = [Math.max(BANNER_MIN_WIDTH, Math.min(maxWidth, natural))];
  }
  if (!widths.length) {
    for (let width = maxWidth; width >= BANNER_MIN_WIDTH; width -= 40) widths.push(width);
  }
  for (const width of widths) {
    banner.style.width = width + 'px';
    const height = Math.round(banner.getBoundingClientRect().height) || 0;
    if (!height) continue;
    const maxTop = Math.max(0, Math.min(visibleHeight, hostHeight) - height - 6);
    const lefts = isTactical
      ? [Math.round((hostWidth - width) / 2), BANNER_MARGIN, hostWidth - width - BANNER_MARGIN]
      : [hostWidth - width - BANNER_MARGIN, BANNER_MARGIN, Math.round((hostWidth - width) / 2)];
    const tops = [BANNER_MARGIN, ...avoids.map((rect) => Math.round(rect.bottom + 8))].sort((a, b) => a - b);
    for (const left of lefts) {
      if (left < 6) continue;
      for (const top of tops) {
        if (top > maxTop) continue;
        const candidate = {
          left,
          top,
          width,
          height,
          overlap: avoids.reduce((sum, avoid) => sum + overlayOverlap(
            { left, top, right: left + width, bottom: top + height }, avoid), 0),
        };
        if (candidate.overlap === 0 && (!bestClear
          || candidate.top < bestClear.top
          || (candidate.top === bestClear.top && candidate.width > bestClear.width))) {
          bestClear = candidate;
        }
        if (!bestAny || candidate.overlap < bestAny.overlap
          || (candidate.overlap === bestAny.overlap && candidate.top < bestAny.top)) {
          bestAny = candidate;
        }
      }
    }
  }
  const best = bestClear || bestAny;
  if (!best) return null;
  banner.style.width = best.width + 'px';
  banner.style.left = best.left + 'px';
  banner.style.top = best.top + 'px';
  if (wrapper) {
    wrapper.dataset.bannerLayout = best.overlap === 0 ? 'clear' : 'overlap:' + best.overlap;
    const log = wrapper._fallbackBannerLog || (wrapper._fallbackBannerLog = []);
    log.push({
      host: [hostWidth, hostHeight, visibleHeight],
      avoids: avoids.map((rect) => [Math.round(rect.left), Math.round(rect.top), Math.round(rect.right), Math.round(rect.bottom)]),
      picked: [best.left, best.top, best.width, best.height, Math.round(best.overlap)],
    });
    if (log.length > 6) log.shift();
  }
  return best;
}

/** Watch the host and the floating panels: they grow as feed/risk data arrives. */
function observeBannerContext(wrapper, banner, host) {
  if (wrapper._fallbackBannerObserver || typeof ResizeObserver !== 'function') return;
  const targets = [host];
  for (const selector of OVERLAY_AVOID_SELECTORS) {
    const element = document.querySelector(selector);
    if (element && element !== host && element.getClientRects().length > 0) targets.push(element);
  }
  // Relayout on the next frame, never inside the observer delivery: writing banner
  // styles while notifications are being delivered trips Chrome's
  // "ResizeObserver loop completed with undelivered notifications" page error.
  const observer = new ResizeObserver(() => {
    if (wrapper._fallbackBannerObservedFrame) return;
    wrapper._fallbackBannerObservedFrame = window.requestAnimationFrame(() => {
      wrapper._fallbackBannerObservedFrame = 0;
      layoutFallbackBanner(wrapper, banner, host);
    });
  });
  for (const target of targets) observer.observe(target);
  wrapper._fallbackBannerObserver = observer;
}

/** Coalesce banner relayouts (reason text, status, resize) onto one frame. */
export function scheduleFallbackBannerLayout(wrapper, banner, host) {
  if (!wrapper || !banner || !host || typeof window.requestAnimationFrame !== 'function') return;
  // Do NOT recreate the context observer here: this is also called from the product's
  // own ResizeObserver callback, and observing new targets inside a delivery makes
  // Chrome report "ResizeObserver loop completed with undelivered notifications".
  if (wrapper._fallbackBannerFrame) window.cancelAnimationFrame(wrapper._fallbackBannerFrame);
  for (const timer of wrapper._fallbackBannerTimers || []) window.clearTimeout(timer);
  wrapper._fallbackBannerTimers = [];
  observeBannerContext(wrapper, banner, host);
  const run = () => layoutFallbackBanner(wrapper, banner, host);
  wrapper._fallbackBannerFrame = window.requestAnimationFrame(() => {
    wrapper._fallbackBannerFrame = 0;
    run();
    // Extra settle passes: floating panels may finish their first layout after the
    // first painted frame even without a size change the observer can see yet.
    wrapper._fallbackBannerTimers = [350, 1200, 3000, 6000].map((delay) => window.setTimeout(run, delay));
  });
}

export function cancelFallbackBannerLayout(wrapper) {
  if (!wrapper) return;
  if (wrapper._fallbackBannerFrame) window.cancelAnimationFrame(wrapper._fallbackBannerFrame);
  wrapper._fallbackBannerFrame = 0;
  if (wrapper._fallbackBannerObservedFrame) window.cancelAnimationFrame(wrapper._fallbackBannerObservedFrame);
  wrapper._fallbackBannerObservedFrame = 0;
  for (const timer of wrapper._fallbackBannerTimers || []) window.clearTimeout(timer);
  wrapper._fallbackBannerTimers = [];
  wrapper._fallbackBannerObserver?.disconnect?.();
  wrapper._fallbackBannerObserver = null;
}
