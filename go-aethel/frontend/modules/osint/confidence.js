// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/osint/confidence.js
// Purpose: One spelling for confidence across the Global Watch / GEOINT surface.
//
// Two units exist in this product and they were mixed at almost every call site:
//
//   - OSINT feed collectors emit a fraction (0..1): `Confidence: 0.9`.
//   - The intelligence core, SHADOW OSINT and the case workspace emit integer
//     percentages (0..100).
//
// In both, 0 and "absent" mean "nobody assessed this". The UI used to turn that into
// plausible numbers (`|| 0.75`, `|| 80`, a literal `100` for a local city label), which is
// how an unassessed contact came to look like an assessed one.
//
// This module never guesses: a missing or non-positive value normalizes to `null`, and
// `formatConfidence` renders it as NICHT BEWERTET instead of a number.

export const UNASSESSED_LABEL = 'NICHT BEWERTET';

function numeric(value) {
    if (value === null || value === undefined || value === '') return null;
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : null;
}

function positivePercent(parsed) {
    if (parsed === null || parsed <= 0) return null;
    return Math.max(1, Math.min(100, Math.round(parsed)));
}

/** Fraction (0..1, OSINT collectors) → integer percent, or null when unassessed. */
export function percentFromFraction(value) {
    const parsed = numeric(value);
    return positivePercent(parsed === null ? null : parsed * 100);
}

/** Integer percent (0..100, intelligence core / SHADOW) → percent, or null. */
export function percentFromInteger(value) {
    return positivePercent(numeric(value));
}

/**
 * Display-only normalizer for surfaces that receive both units. Values <= 1 are treated
 * as a fraction (the collectors never emit exactly 100%), values > 1 as percent. This
 * heuristic exists because the selection panel shows feed events and geoint entities in
 * one place; anything that writes data must use the explicit helpers above.
 */
export function percentFromUnknownUnit(value) {
    const parsed = numeric(value);
    if (parsed === null) return null;
    return parsed <= 1 ? percentFromFraction(parsed) : percentFromInteger(parsed);
}

/** Render an already-normalized percent, or the honest "not assessed" label. */
export function formatPercent(percent) {
    return percent === null || percent === undefined ? UNASSESSED_LABEL : `${percent} %`;
}

/** Render a mixed-unit value for display. */
export function formatConfidence(value) {
    return formatPercent(percentFromUnknownUnit(value));
}
