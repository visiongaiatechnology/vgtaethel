// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/mail.js
// Purpose: Sphere Mail Desk — message list, reading pane, encrypted-communication workflow.
//
// The app previously rendered a flat list and never fetched a body, so there was no
// conversation/reading view at all. It now reads `/v1/mail/message?folder=&uid=` and shows
// the full message in a detail pane.
//
// Two rules are non-negotiable here:
//
//   1. Every value from an IMAP envelope or body is inserted with textContent. A sender can
//      put a tag in a display name; that must never execute in the app's origin.
//   2. The HTML body is never rendered. If only an HTML body exists, its text is extracted
//      with DOMParser (scripts are inert there) and explicitly labelled as extracted, so the
//      operator knows they are not seeing the original formatting.

import { state } from '../../state.js';
import { contextBus } from '../context_bus.js';
import { extractHTMLText, formatDate, readErrorMessage, sectionHeading, spamLabel } from './mail_support.js';
import { buildMailAttachmentNodes } from './mail_attachments_panel.js';

const MESSAGES_PATH = '/v1/mail/messages';
const MESSAGE_PATH = '/v1/mail/message';
const DEFAULT_FOLDER = 'INBOX';

/**
 * Render Sphere Mail inside a window body.
 * @param {HTMLElement} body
 */
export async function renderMailApp(body) {
    if (!body) return;
    body.replaceChildren();

    const container = document.createElement('div');
    container.className = 'sphere-mail-container font-mono';
    container.style.cssText = 'display:flex; flex-direction:column; height:100%; gap:8px; color:#fff;';

    const header = document.createElement('div');
    header.style.cssText = 'display:flex; justify-content:space-between; align-items:center; border-bottom:1px solid rgba(255,123,0,0.2); padding-bottom:6px;';

    const kicker = document.createElement('span');
    kicker.style.cssText = 'font-size:11px; color:var(--vgt-orange); font-weight:bold;';
    kicker.textContent = '✉ SPHERE MAIL // ENCRYPTED INBOX';

    const syncButton = document.createElement('button');
    syncButton.type = 'button';
    syncButton.id = 'sphere-mail-sync';
    syncButton.className = 'cyber-button';
    syncButton.style.cssText = 'font-size:9px; padding:3px 8px; background:rgba(255,123,0,0.15); border:1px solid var(--vgt-orange); color:var(--vgt-orange); cursor:pointer; width:auto;';
    syncButton.textContent = 'SYNCHRONISIEREN';

    header.append(kicker, syncButton);

    const panes = document.createElement('div');
    panes.style.cssText = 'display:flex; gap:8px; flex:1; min-height:0;';

    const list = document.createElement('div');
    list.className = 'sphere-mail-list';
    list.setAttribute('aria-label', 'Nachrichtenliste');
    list.style.cssText = 'flex:1.05; min-width:0; overflow-y:auto; display:flex; flex-direction:column; gap:8px; padding-right:4px;';

    const detail = document.createElement('section');
    detail.className = 'sphere-mail-detail';
    detail.setAttribute('aria-label', 'Nachricht');
    detail.style.cssText = 'flex:1.4; min-width:0; overflow-y:auto; display:flex; flex-direction:column; gap:8px; background:rgba(0,0,0,0.35); border:1px solid rgba(255,255,255,0.08); border-radius:8px; padding:12px;';

    const detailPlaceholder = document.createElement('div');
    detailPlaceholder.style.cssText = 'color:var(--vgt-text-dim); font-size:11px;';
    detailPlaceholder.textContent = 'Wähle eine Nachricht aus der Liste, um sie zu lesen.';
    detail.appendChild(detailPlaceholder);

    panes.append(list, detail);
    container.append(header, panes);
    body.appendChild(container);

    const setDetail = (...nodes) => {
        detail.replaceChildren(...nodes);
    };

    const renderMessageDetail = async (message, calendarCandidates) => {
        const head = document.createElement('article');
        head.style.cssText = 'display:flex; flex-direction:column; gap:4px; border-bottom:1px solid rgba(255,255,255,0.08); padding-bottom:8px;';

        const subject = document.createElement('strong');
        subject.style.cssText = 'font-size:13px; color:var(--vgt-cyan);';
        subject.textContent = message.subject || 'Ohne Betreff';

        const from = document.createElement('div');
        from.style.cssText = 'font-size:10px; color:rgba(255,255,255,0.85);';
        from.textContent = `Von: ${message.from || 'Unbekannt'}`;

        const to = document.createElement('div');
        to.style.cssText = 'font-size:10px; color:var(--vgt-text-dim);';
        const recipients = Array.isArray(message.to) ? message.to.join(', ') : '';
        to.textContent = recipients ? `An: ${recipients}` : 'An: —';

        const date = document.createElement('div');
        date.style.cssText = 'font-size:10px; color:var(--vgt-text-dim);';
        date.textContent = `Datum: ${formatDate(message.date)}`;

        head.append(subject, from, to, date);

        const spam = spamLabel(message);
        if (spam) {
            const spamEl = document.createElement('div');
            spamEl.style.cssText = 'font-size:9px; color:var(--vgt-orange);';
            spamEl.textContent = spam;
            head.appendChild(spamEl);
        }

        const textBody = typeof message.text_body === 'string' ? message.text_body.trim() : '';
        const htmlBody = typeof message.html_body === 'string' ? message.html_body : '';
        const bodyText = textBody || extractHTMLText(htmlBody);

        const bodyHeading = sectionHeading('INHALT', 'var(--vgt-cyan)');
        const bodyEl = document.createElement('pre');
        bodyEl.style.cssText = 'margin:0; white-space:pre-wrap; word-break:break-word; font-family:var(--font-mono); font-size:11px; line-height:1.5; color:rgba(255,255,255,0.88);';
        if (bodyText) {
            bodyEl.textContent = bodyText;
        } else {
            bodyEl.style.color = 'var(--vgt-text-dim)';
            bodyEl.textContent = 'Kein Textinhalt verfügbar.';
        }

        const nodes = [head, bodyHeading, bodyEl];
        if (!textBody && htmlBody && bodyText) {
            const extracted = document.createElement('div');
            extracted.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';
            extracted.textContent = 'Hinweis: Aus dem HTML-Body als Text extrahiert; Formatierung wird bewusst nicht gerendert.';
            nodes.push(extracted);
        }

        const candidates = Array.isArray(calendarCandidates) ? calendarCandidates : [];
        if (candidates.length > 0) {
            nodes.push(sectionHeading('ERKANNTE FRISTEN (HEURISTIK)', 'var(--vgt-orange)'));
            const candidateList = document.createElement('div');
            candidateList.style.cssText = 'display:flex; flex-direction:column; gap:3px;';
            for (const candidate of candidates) {
                const row = document.createElement('div');
                row.style.cssText = 'font-size:10px; color:rgba(255,255,255,0.82);';
                const due = candidate.due_at ? formatDate(candidate.due_at) : 'ohne Datum';
                row.textContent = `${candidate.title || 'Frist'} · ${due} · ${candidate.reason || 'Regel erkannt'}`;
                candidateList.appendChild(row);
            }
            nodes.push(candidateList);
        }

        const actions = document.createElement('div');
        actions.style.cssText = 'display:flex; gap:6px; justify-content:flex-end; margin-top:4px;';
        const toTask = document.createElement('button');
        toTask.type = 'button';
        toTask.className = 'cyber-button';
        toTask.style.cssText = 'font-size:9px; padding:3px 8px; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer; width:auto;';
        toTask.textContent = '➔ IN TASK UMWANDELN';
        toTask.addEventListener('click', () => {
            contextBus.openSendToDialog({
                sourceApp: 'mail',
                targetApp: 'task',
                title: `Aufgabe aus Mail: ${message.subject || 'Ohne Betreff'}`,
                content: bodyText
            });
        });
        actions.appendChild(toTask);
        nodes.push(actions);

        nodes.push(...await buildMailAttachmentNodes(message));
        setDetail(...nodes);
    };

    const openMessage = async (message) => {
        const loading = document.createElement('div');
        loading.style.cssText = 'font-size:11px; color:var(--vgt-text-dim);';
        loading.textContent = 'LADE NACHRICHT …';
        setDetail(loading);

        const folder = message.folder || DEFAULT_FOLDER;
        const uid = Number(message.uid);
        if (!Number.isFinite(uid) || uid <= 0) {
            const invalid = document.createElement('div');
            invalid.style.cssText = 'font-size:11px; color:var(--vgt-red);';
            invalid.textContent = 'NACHRICHT NICHT LADBAR: Diese Nachricht hat keine gültige UID.';
            setDetail(invalid);
            return;
        }

        try {
            const response = await fetch(`${state.API_BASE}${MESSAGE_PATH}?folder=${encodeURIComponent(folder)}&uid=${encodeURIComponent(uid)}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const payload = await response.json();
            if (!payload || !payload.message) throw new Error('Antwort enthält keine Nachricht');
            await renderMessageDetail(payload.message, payload.calendar_candidates);
        } catch (error) {
            const failure = document.createElement('div');
            failure.style.cssText = 'font-size:11px; color:var(--vgt-red);';
            failure.textContent = `NACHRICHT NICHT LADBAR: ${error.message}`;
            setDetail(failure);
        }
    };

    const renderThreadMessageRow = (message, isLatest) => {
        const row = document.createElement('div');
        row.style.cssText = 'display:flex; justify-content:space-between; gap:8px; font-size:10px; color:var(--vgt-text-dim); padding:3px 0; border-bottom:1px solid rgba(255,255,255,0.05); cursor:pointer;';
        row.setAttribute('role', 'button');
        row.setAttribute('tabindex', '0');

        const from = document.createElement('span');
        const fromName = document.createElement('b');
        fromName.style.color = isLatest ? '#fff' : 'rgba(255,255,255,0.8)';
        fromName.textContent = message.from || 'Unbekannt';
        from.append(document.createTextNode('Von: '), fromName);

        const date = document.createElement('span');
        date.style.whiteSpace = 'nowrap';
        date.textContent = formatDate(message.date);

        row.append(from, date);
        const open = () => void openMessage(message);
        row.addEventListener('click', open);
        row.addEventListener('keydown', (event) => {
            if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                open();
            }
        });
        return row;
    };

    // A thread is a conversation only when the backend proved it: mailbox.GroupThreads links
    // messages by In-Reply-To/Message-ID. Messages without that evidence are single-message
    // threads; this list never merges them by subject.
    const renderThread = (thread) => {
        const threadMessages = Array.isArray(thread.messages) ? thread.messages : [];
        if (threadMessages.length === 0) return;
        const latest = threadMessages[threadMessages.length - 1];

        const card = document.createElement('article');
        card.className = 'glass-card';
        card.style.cssText = 'background:rgba(0,0,0,0.35); border:1px solid rgba(255,255,255,0.06); border-radius:6px; padding:10px; display:flex; flex-direction:column; gap:4px;';

        const top = document.createElement('div');
        top.style.cssText = 'display:flex; justify-content:space-between; gap:8px; align-items:center;';

        const subject = document.createElement('strong');
        subject.style.cssText = 'font-size:11px; color:var(--vgt-cyan);';
        subject.textContent = thread.subject || latest.subject || 'Ohne Betreff';

        const count = document.createElement('span');
        count.style.cssText = 'font-size:8px; color:var(--vgt-text-dim); white-space:nowrap;';
        const unreadCount = Number(thread.unread) || 0;
        count.textContent = `${threadMessages.length} ${threadMessages.length === 1 ? 'NACHRICHT' : 'NACHRICHTEN'}${unreadCount > 0 ? ` · ${unreadCount} UNGELESEN` : ''}`;

        top.append(subject, count);
        card.appendChild(top);

        const preview = typeof latest.preview === 'string' ? latest.preview.trim() : '';
        const snippet = document.createElement('p');
        snippet.style.cssText = 'margin:0; font-size:10px; color:rgba(255,255,255,0.7); line-height:1.4;';
        snippet.textContent = preview
            ? (preview.length > 140 ? `${preview.slice(0, 140)}…` : preview)
            : 'Keine Textvorschau verfügbar.';
        card.appendChild(snippet);

        for (const message of threadMessages) {
            card.appendChild(renderThreadMessageRow(message, message === latest));
        }
        list.appendChild(card);
    };

    // Fallback for a response without grouped threads: every message is its own thread. This
    // keeps the list honest instead of regrouping by subject on the client.
    const fallbackThreads = (flatMessages) => flatMessages.map(message => ({
        key: message.message_id || `uid:${message.folder}:${message.uid}`,
        subject: message.subject || '',
        messages: [message],
        unread: message.unread ? 1 : 0
    }));

    const loadMessages = async () => {
        list.replaceChildren();
        setDetail(detailPlaceholder);
        try {
            const response = await fetch(`${state.API_BASE}${MESSAGES_PATH}?folder=${DEFAULT_FOLDER}`);
            if (!response.ok) throw new Error(await readErrorMessage(response));
            const data = await response.json();
            const messages = Array.isArray(data.messages) ? data.messages : [];
            const threads = Array.isArray(data.threads) && data.threads.length > 0 ? data.threads : fallbackThreads(messages);
            if (threads.length === 0) {
                const empty = document.createElement('div');
                empty.style.cssText = 'text-align:center; padding:30px 10px; color:var(--vgt-text-dim); font-size:11px;';
                empty.textContent = 'Keine neuen verschlüsselten E-Mails im Postfach.';
                list.appendChild(empty);
                return;
            }
            for (const thread of threads) {
                renderThread(thread);
            }
        } catch (error) {
            const failure = document.createElement('div');
            failure.style.cssText = 'color:var(--vgt-red); font-size:11px; padding:10px;';
            // The old version swallowed the distinction between "not configured" and a
            // provider failure. The state is named now.
            failure.textContent = `POSTFACH NICHT VERFÜGBAR: ${error.message}`;
            list.appendChild(failure);
        }
    };

    syncButton.addEventListener('click', () => void loadMessages());
    void loadMessages();
}
