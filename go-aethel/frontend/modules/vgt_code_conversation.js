// Split from frontend/modules/vgt_code.js (mechanical move; behaviour unchanged).
// Coder conversation pane: current work, timeline and operator-facing event text.
import { element, TERMINAL, textBlock, formatDuration } from './vgt_code_core.js';

export function initializeSessionConversation(session) {
	const messages = element('vgt-code-chat-messages');
	if (!messages) return;
	const task = document.createElement('div');
	task.className = 'vgt-code-message user';
	task.textContent = session.user_request || 'Coding task';
	const activity = document.createElement('section');
	activity.id = 'vgt-code-conversation-activity';
	activity.className = 'vgt-code-conversation-activity';
	messages.replaceChildren(task, activity);
}

export function renderConversationActivity(session) {
	const activity = element('vgt-code-conversation-activity');
	if (!activity) return;
	const messages = element('vgt-code-chat-messages');
	const nearBottom = messages ? messages.scrollHeight - messages.scrollTop - messages.clientHeight < 72 : false;
	const preservedTop = messages?.scrollTop || 0;
	const events = session.events || [];
	const reverseEvents = [...events].reverse();
	const current = TERMINAL.has(session.status)
		? events.at(-1)
		: (reverseEvents.find(event => event.status === 'RUNNING') || reverseEvents.find(event => event.status === 'QUEUED' && event.type !== 'PLAN') || events.at(-1));
	const header = document.createElement('header');
	const pulse = document.createElement('span');
	pulse.className = `vgt-code-work-pulse ${TERMINAL.has(session.status) ? 'terminal' : ''}`;
	const heading = document.createElement('div');
	const title = document.createElement('strong');
	title.textContent = `VGT CODER · ${session.status}`;
	const models = document.createElement('small');
	models.textContent = `${session.worker_model} · tools: ${session.orchestrator_model} · ${formatDuration(session.duration_ms || 0)}`;
	heading.append(title, models);
	header.append(pulse, heading);

	const now = document.createElement('div');
	now.className = 'vgt-code-current-work';
	const phase = document.createElement('span');
	phase.textContent = current?.type || (TERMINAL.has(session.status) ? 'RESULT' : 'PREPARING');
	const currentText = document.createElement('div');
	const currentTitle = document.createElement('strong');
	currentTitle.textContent = operatorFacingTitle(current, session);
	const currentDetail = document.createElement('small');
	currentDetail.textContent = operatorFacingDetail(current);
	currentText.append(currentTitle, currentDetail);
	now.append(phase, currentText);

	const timeline = document.createElement('div');
	timeline.className = 'vgt-code-work-timeline';
	for (const event of events.slice(-80)) timeline.appendChild(renderConversationEvent(event));
	if (!events.length) timeline.appendChild(textBlock('', 'Session wird initialisiert…'));

	const result = document.createElement('div');
	result.className = 'vgt-code-conversation-result';
	if (session.agent_summary) {
		const resultTitle = document.createElement('strong');
		resultTitle.textContent = TERMINAL.has(session.status) ? 'ERGEBNIS' : 'LETZTES AGENT-UPDATE';
		const resultText = document.createElement('div');
		resultText.textContent = session.agent_summary;
		result.append(resultTitle, resultText);
	} else {
		result.classList.add('hidden');
	}
	activity.replaceChildren(header, now, timeline, result);
	window.requestAnimationFrame(() => {
		if (!messages) return;
		messages.scrollTop = nearBottom ? messages.scrollHeight : preservedTop;
	});
}

export function renderConversationEvent(event) {
	const row = document.createElement('details');
	row.className = `vgt-code-work-event ${String(event.status || '').toLowerCase()}`;
	const summary = document.createElement('summary');
	const marker = document.createElement('span');
	marker.className = 'marker';
	marker.textContent = workEventGlyph(event.type);
	const body = document.createElement('div');
	const title = document.createElement('strong');
	title.textContent = humanizeWorkEvent(event);
	const detail = document.createElement('small');
	detail.textContent = event.path || event.command || event.summary || event.status || '';
	body.append(title, detail);
	const duration = document.createElement('time');
	duration.textContent = event.duration_ms ? `${event.duration_ms}ms` : event.status || '';
	summary.append(marker, body, duration);
	const evidence = document.createElement('pre');
	evidence.textContent = [event.summary, event.path && `File: ${event.path}`, event.command && `Command: ${event.command}`].filter(Boolean).join('\n');
	row.append(summary, evidence);
	return row;
}

export function operatorFacingTitle(event, session) {
	if (!event) return TERMINAL.has(session.status) ? 'Coding session abgeschlossen' : 'Arbeitskontext wird vorbereitet';
	if (event.type === 'ANALYSIS') return 'Repository-Evidenz wird ausgewertet und der nächste prüfbare Schritt gewählt';
	if (event.path) return `${humanizeWorkEvent(event)} · ${event.path}`;
	if (event.command) return `${humanizeWorkEvent(event)} · ${event.command}`;
	return humanizeWorkEvent(event);
}

export function operatorFacingDetail(event) {
	if (!event) return 'Projektgrenze, Modelle und Änderungsbaseline werden geladen.';
	if (event.type === 'ANALYSIS') return 'Sichtbar sind überprüfbare Entscheidungen und Tool-Aktionen – keine verborgenen internen Gedankengänge.';
	return event.summary || event.path || event.command || event.status || '';
}

export function humanizeWorkEvent(event) {
	const names = {
		ANALYSIS: 'Analysiert nächsten Arbeitsschritt', DECISION: 'Entscheidung des Coding-Modells', READ_FILE: 'Inspiziert Datei',
		CREATE_FILE: 'Erstellt Datei', EDIT_FILE: 'Bearbeitet Datei', COMMAND: 'Führt Prüfung aus', APPROVAL: 'Wartet auf Freigabe',
		CHECKPOINT: 'Verifiziert Änderung', FINAL: 'Erstellt Abschlussbericht', ERROR: 'Arbeitsschritt fehlgeschlagen', PLAN: 'Plant Umsetzung', SEARCH: 'Untersucht Projekt',
	};
	return names[event?.type] || event?.title || event?.type || 'Agent-Aktivität';
}

export function workEventGlyph(type) {
	return ({ ANALYSIS: '◌', DECISION: '◆', READ_FILE: '↗', CREATE_FILE: '+', EDIT_FILE: '∆', COMMAND: '›_', APPROVAL: '!', CHECKPOINT: '✓', FINAL: '■', ERROR: '×', PLAN: '◇' })[type] || '·';
}
