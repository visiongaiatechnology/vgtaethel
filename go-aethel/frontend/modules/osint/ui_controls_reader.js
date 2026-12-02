// VGT AETHEL - Global Watch UI controls: report reader actions and the Global Watch AI command box.
// Extracted verbatim from the pre-split ui_controls.js; the public entry is ./ui_controls.js.

import { activeFeedEvents, localGlobeSelectedIndex } from './state.js';
import { formatArticleDateTime } from './hazards.js';
import {
  refreshOSINTFeed,
  getGwTimeWindowHours,
  setGwTimeWindowHours,
  focusRegionByKey,
} from './feed_and_risks.js';
import {
  openGwReportReader,
  downloadTextFile,
} from './briefing_and_reader.js';
import { showAethelToast } from './ui_controls_toast.js';
import { showSelectionDetails } from './selection_and_chat.js';

export function wireGwReportReaderEvents() {
    const openBtn = document.getElementById('gw-open-report-reader');
    const closeBtn = document.getElementById('gw-report-close');
    const exportBtn = document.getElementById('gw-report-export');
    const panel = document.getElementById('gw-report-reader');
    if (openBtn && !openBtn._gwBound) {
        openBtn._gwBound = true;
        openBtn.addEventListener('click', () => {
            const hours = getGwTimeWindowHours();
            const filtered = activeFeedEvents;
            const lines = [
                `# Global Watch Report`,
                ``,
                `Zeitfenster: ${hours > 0 ? hours + 'h' : 'ALLE'} · Meldungen: ${filtered.length}`,
                ``,
                ...filtered.slice(0, 40).map((ev, i) => {
                    const dt = formatArticleDateTime(ev.timestamp || ev.observed_at);
                    return `## ${i + 1}. ${ev.title || 'Ohne Titel'}\n- Quelle: ${ev.source || '—'}\n- Domain: ${ev.domain || '—'}\n- Datum: ${dt.date}\n- Uhrzeit: ${dt.time}\n\n${ev.summary || ''}\n`;
                })
            ];
            openGwReportReader('Lagebericht Meldungsfeed', lines.join('\n'));
        });
    }
    const closeAll = () => panel?.classList.add('hidden');
    if (closeBtn && !closeBtn._gwBound) {
        closeBtn._gwBound = true;
        closeBtn.addEventListener('click', closeAll);
    }
    panel?.querySelectorAll('[data-gw-reader-close]').forEach((el) => {
        if (el._gwBound) return;
        el._gwBound = true;
        el.addEventListener('click', closeAll);
    });
    if (exportBtn && !exportBtn._gwBound) {
        exportBtn._gwBound = true;
        exportBtn.addEventListener('click', () => {
            const md = panel?.dataset.exportMd || (document.getElementById('gw-report-reader-body')?.innerText || '');
            downloadTextFile('aethel-global-watch-report.md', md, 'text/markdown');
        });
    }
    const selReader = document.getElementById('gw-selection-open-reader');
    if (selReader && !selReader._gwBound) {
        selReader._gwBound = true;
        selReader.addEventListener('click', () => {
            const idx = localGlobeSelectedIndex;
            const ev = (idx >= 0 && activeFeedEvents[idx]) ? activeFeedEvents[idx] : null;
            if (ev) openGwReportReader(ev);
            else showAethelToast('Keine Meldung ausgewählt', 'info');
        });
    }
}

export function wireGwAiCommand() {
    const input = document.getElementById('gw-ai-command');
    const send = document.getElementById('gw-ai-command-send');
    if (!input || !send || send._gwBound) return;
    send._gwBound = true;
    const submit = async () => {
        const text = input.value.trim();
        if (!text) return;
        const lower = text.toLowerCase();
        if (/\b(deutschland|germany|berlin)\b/.test(lower)) {
            focusRegionByKey('germany');
        } else if (/\beuropa|europe\b/.test(lower)) {
            focusRegionByKey('europe');
        } else if (/\b(global|welt)\b/.test(lower)) {
            focusRegionByKey('global');
        }
        if (/\b24\s*h|letzte 24|last 24\b/.test(lower)) setGwTimeWindowHours(24);
        else if (/\b6\s*h|letzte 6\b/.test(lower)) setGwTimeWindowHours(6);
        else if (/\b72\s*h|3\s*tage\b/.test(lower)) setGwTimeWindowHours(72);
        else if (/\b7\s*d|7\s*tage|woche\b/.test(lower)) setGwTimeWindowHours(168);

        const shared = document.getElementById('user-input');
        const wrapped = `[GLOBAL WATCH OPERATOR]\nZeitfenster: ${getGwTimeWindowHours()}h\nAnweisung: ${text}\n` +
            `Nutze global_watch_nexus_context sowie für sichtbare Steuerung global_watch_focus_region und global_watch_time_window. Behaupte keine Änderung ohne bestätigtes Tool-Ergebnis.`;
        if (shared) {
            shared.value = wrapped;
            try {
                const { sendMessage } = await import('../chat.js');
                await sendMessage();
            } catch (err) {
                console.warn('GW AI command send failed', err);
                showAethelToast('Anweisung konnte nicht gesendet werden', 'error');
            }
        }
        input.value = '';
        const active = document.querySelector('.gw-domain-filter.active');
        void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
    };
    send.addEventListener('click', () => { void submit(); });
    input.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') { e.preventDefault(); void submit(); }
    });
}
