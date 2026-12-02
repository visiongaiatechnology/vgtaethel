// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — analysis pipeline progress UI (orbit, step rail, package cards).
// The progress display is explicitly labelled as simulated; it never claims to be a
// measurement of model progress.
import { el } from './space_dashboard_shared.js';
import {
    analysisState, packageVisual, PACKAGE_VISUALS, THINKING_TEMPLATES, overallPipelinePercent
} from './space_dashboard_analysis_state.js';

export function setOrbitVisual(packageId, spinning, pct) {
    const visual = packageVisual(packageId);
    const orbit = document.getElementById('space-analysis-orbit');
    const emoji = document.getElementById('space-analysis-orbit-emoji');
    const label = document.getElementById('space-analysis-orbit-label');
    const pctEl = document.getElementById('space-analysis-orbit-pct');
    if (emoji) emoji.textContent = visual.emoji;
    if (label) label.textContent = visual.short || visual.label;
    if (orbit) {
        orbit.style.setProperty('--orbit-hue', visual.hue);
        orbit.classList.toggle('is-spinning', !!spinning);
        orbit.classList.toggle('is-idle', !spinning);
    }
    if (typeof pct === 'number') {
        analysisState.currentPackageProgress = Math.max(0, Math.min(100, pct));
        if (pctEl) pctEl.textContent = `${Math.round(analysisState.currentPackageProgress)}% Fortschritt`;
        updateOrbitArc(analysisState.currentPackageProgress);
    }
}

export function updateOrbitArc(pct) {
    const arc = document.getElementById('space-orbit-arc-value');
    if (!arc) return;
    const radius = 52;
    const circumference = 2 * Math.PI * radius;
    const progress = Math.max(0, Math.min(100, pct)) / 100;
    arc.style.strokeDasharray = `${circumference}`;
    arc.style.strokeDashoffset = `${circumference * (1 - progress)}`;
}

export function stopThinkingSimulation() {
    if (analysisState.thinkingTimer) {
        clearInterval(analysisState.thinkingTimer);
        analysisState.thinkingTimer = null;
    }
    if (analysisState.progressTimer) {
        clearInterval(analysisState.progressTimer);
        analysisState.progressTimer = null;
    }
}

export function clearThinkingLog() {
    const log = document.getElementById('space-analysis-think-log');
    if (log) log.replaceChildren();
}

export function appendThinkLine(text, kind = 'sim') {
    const log = document.getElementById('space-analysis-think-log');
    if (!log) return;
    const line = el('div', `space-think-line is-${kind}`);
    line.append(el('span', 'space-think-text', text));
    log.appendChild(line);
    log.scrollTop = log.scrollHeight;
    while (log.children.length > 6) log.removeChild(log.firstChild);
}

/**
 * Simulated thinking + smooth progress while waiting for SSE package results.
 * The orbit meta line states explicitly that this is a simulation.
 */
export function startThinkingSimulation(packageId) {
    stopThinkingSimulation();
    const templates = THINKING_TEMPLATES[packageId] || THINKING_TEMPLATES.idle;
    let index = 0;
    analysisState.currentPackageProgress = packageId === 'idle' ? 4 : 8;
    setOrbitVisual(packageId, true, analysisState.currentPackageProgress);
    setStepProgress(packageId, analysisState.currentPackageProgress);
    appendThinkLine(templates[0] || 'Analysiere…', 'sim');

    analysisState.thinkingTimer = setInterval(() => {
        index += 1;
        appendThinkLine(templates[index % templates.length], 'sim');
    }, 1400);

    analysisState.progressTimer = setInterval(() => {
        if (analysisState.currentPackageProgress >= 92) return;
        const boost = analysisState.currentPackageProgress < 40 ? 3.2 : analysisState.currentPackageProgress < 70 ? 1.6 : 0.7;
        analysisState.currentPackageProgress = Math.min(92, analysisState.currentPackageProgress + boost);
        setOrbitVisual(packageId, true, analysisState.currentPackageProgress);
        setStepProgress(packageId, analysisState.currentPackageProgress);
    }, 280);
}

export function setStepProgress(id, pct) {
    const item = document.querySelector(`.space-analysis-step[data-step-id="${CSS.escape(id)}"]`);
    if (!item) return;
    const fill = item.querySelector('.space-step-progress-fill');
    const label = item.querySelector('.space-step-progress-label');
    if (fill) fill.style.width = `${Math.max(0, Math.min(100, pct))}%`;
    if (label) label.textContent = `${Math.round(pct)}%`;
    const previous = analysisState.packageReports.get(id) || { id };
    analysisState.packageReports.set(id, { ...previous, progress: pct });
}

export function seedStepList(packages) {
    const list = document.getElementById('space-analysis-steps');
    if (!list) return;
    list.replaceChildren();
    const all = (packages && packages.length)
        ? packages.map(entry => ({
            id: entry.id,
            title: PACKAGE_VISUALS[entry.id]?.label || entry.title || entry.id,
            risk_label: entry.risk_label
        }))
        : DEFAULT_PIPELINE_ENTRIES();
    if (!all.some(entry => entry.id === 'synthesis')) {
        all.push({ id: 'synthesis', title: 'Finale Synthese', risk_label: '…' });
    }
    analysisState.pipelineOrder = all.map(entry => entry.id);
    for (const pkg of all) {
        const visual = packageVisual(pkg.id);
        const previous = analysisState.packageReports.get(pkg.id);
        const status = previous?.status || 'pending';
        const item = el('li', `space-analysis-step is-${status}`);
        item.dataset.stepId = pkg.id;
        item.style.setProperty('--step-hue', visual.hue);

        const head = el('div', 'space-analysis-step-head');
        const icon = el('span', 'space-analysis-step-icon');
        icon.textContent = visual.emoji;
        icon.style.setProperty('--step-hue', visual.hue);
        head.append(
            icon,
            el('span', 'space-analysis-step-title', visual.label || pkg.title || pkg.id)
        );

        const bar = el('div', 'space-step-progress');
        const fill = el('div', 'space-step-progress-fill');
        fill.className = 'space-step-progress-fill';
        const progress = status === 'done' ? 100 : (previous?.progress || 0);
        fill.style.width = `${progress}%`;
        bar.appendChild(fill);
        const foot = el('div', 'space-step-progress-foot');
        foot.append(
            el('span', 'space-step-progress-label', status === 'done' ? '100%' : `${Math.round(progress)}%`),
            el('span', 'space-analysis-step-risk', pkg.risk_label || previous?.risk || '')
        );
        item.append(head, bar, foot);
        list.appendChild(item);

        if (!analysisState.packageReports.has(pkg.id)) {
            analysisState.packageReports.set(pkg.id, {
                id: pkg.id,
                title: visual.label || pkg.title,
                risk: pkg.risk_label || '',
                body: '',
                source: '',
                progress,
                status
            });
        }
    }
    renderPackageCards();
}

function DEFAULT_PIPELINE_ENTRIES() {
    return [
        { id: 'geomag', title: 'Geomagnetik' },
        { id: 'flares', title: 'Flares / X-Ray' },
        { id: 'protons', title: 'Protonen' },
        { id: 'wind_imf', title: 'Sonnenwind / IMF' },
        { id: 'aurora', title: 'Aurora' },
        { id: 'synthesis', title: 'Finale Synthese' }
    ].map(entry => ({ ...entry }));
}

export function setStepState(id, stateName, bodyText) {
    const item = document.querySelector(`.space-analysis-step[data-step-id="${CSS.escape(id)}"]`);
    if (item) {
        item.classList.remove('is-pending', 'is-running', 'is-done', 'is-error');
        item.classList.add(`is-${stateName}`);
    }
    const previous = analysisState.packageReports.get(id) || { id, title: packageVisual(id).label || id };
    const progress = stateName === 'done'
        ? 100
        : stateName === 'running'
            ? Math.max(previous.progress || 0, analysisState.currentPackageProgress)
            : (previous.progress || 0);
    analysisState.packageReports.set(id, {
        ...previous,
        status: stateName,
        progress,
        body: bodyText != null ? bodyText : previous.body
    });
    setStepProgress(id, progress);
    if (stateName === 'done') {
        setStepProgress(id, 100);
        if (item) {
            const fill = item.querySelector('.space-step-progress-fill');
            if (fill) fill.style.width = '100%';
        }
    }
    renderPackageCards();
}

export function renderPackageCards() {
    const host = document.getElementById('space-analysis-package-cards');
    if (!host) return;
    host.replaceChildren();
    if (analysisState.packageReports.size === 0) {
        host.appendChild(el('div', 'space-panel-note', 'Noch keine abgeschlossenen Pakete.'));
        return;
    }
    for (const [id, report] of analysisState.packageReports) {
        if (id === 'synthesis' && !report.body) continue;
        const visual = packageVisual(id);
        const card = el('article', 'space-package-card');
        const head = el('header', 'space-package-card-head');
        head.append(
            el('span', 'space-package-card-emoji', visual.emoji),
            el('div', 'space-package-card-title', report.title || id),
            el('span', 'space-package-card-risk', report.risk || '')
        );
        const body = el('div', 'space-package-card-body markdown-body');
        body.textContent = String(report.body || '');
        const source = el('div', 'space-package-card-src', report.source ? `Quelle: ${report.source}` : '');
        card.append(head, body, source);
        host.appendChild(card);
    }
}

export { overallPipelinePercent };
