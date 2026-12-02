// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/mail_support.js
// Purpose: Shared display helpers for the mail app and its attachment panel.
//
// These helpers existed in mail.js. The attachment panel needs three of them, so they live here
// once instead of being copied (one location, one spelling).

export function formatDate(value) {
    if (!value) return '—';
    const parsed = new Date(value);
    if (Number.isNaN(parsed.getTime())) return String(value);
    return parsed.toLocaleString('de-DE', { dateStyle: 'medium', timeStyle: 'short' });
}

export function humanBytes(bytes) {
    const size = Number(bytes);
    if (!Number.isFinite(size) || size <= 0) return '0 B';
    if (size < 1024) return `${size} B`;
    const units = ['KB', 'MB', 'GB'];
    let value = size / 1024;
    let unit = 0;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit += 1;
    }
    return `${value.toFixed(1)} ${units[unit]}`;
}

/** Extract readable text from an HTML mail body without rendering it. */
export function extractHTMLText(html) {
    if (!html) return '';
    try {
        const document = new DOMParser().parseFromString(String(html), 'text/html');
        const text = document.body ? document.body.textContent || '' : '';
        return text.replace(/[ \t]+\n/g, '\n').replace(/\n{3,}/g, '\n\n').trim();
    } catch {
        return '';
    }
}

export function spamLabel(message) {
    const score = Number(message.spam_score);
    if (!Number.isFinite(score)) return null;
    const classLabel = message.spam_class ? ` · ${message.spam_class}` : '';
    return `SPAM-SCORE ${score}${classLabel}`;
}

export async function readErrorMessage(response) {
    try {
        const body = await response.json();
        if (body && (body.error || body.message)) return body.error || body.message;
    } catch {
        // A non-JSON error body leaves the status line, which is still true.
    }
    return `HTTP ${response.status}`;
}

export function sectionHeading(text, color) {
    const heading = document.createElement('div');
    heading.style.cssText = `font-size:10px; letter-spacing:0.05em; font-weight:bold; color:${color};`;
    heading.textContent = text;
    return heading;
}
