// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — analysis modal view (structure, tabs, risk chips, report body).
// Markdown output is rendered through the shared sanitised formatter; a failure
// falls back to plain text instead of raw HTML.
import { el } from './space_dashboard_shared.js';
import { formatMarkdown } from './chat.js';
import { analysisState, packageVisual, PACKAGE_VISUALS, overallPipelinePercent } from './space_dashboard_analysis_state.js';
import { stopThinkingSimulation, setOrbitVisual } from './space_dashboard_analysis_progress.js';

export function ensureAnalysisModal() {
    let overlay = document.getElementById('space-analysis-modal');
    if (overlay) return overlay;

    overlay = el('div', 'space-analysis-modal');
    overlay.id = 'space-analysis-modal';
    overlay.setAttribute('role', 'dialog');
    overlay.setAttribute('aria-modal', 'true');
    overlay.setAttribute('aria-labelledby', 'space-analysis-modal-title');
    overlay.hidden = true;

    const panel = el('section', 'space-analysis-panel space-analysis-panel-wide');

    const header = el('header', 'space-analysis-modal-header');
    const titles = el('div');
    const kicker = el('div', 'space-eyebrow', 'MULTI-STEP PIPELINE · AETHEL CORE');
    const title = el('h2', 'space-analysis-modal-title', 'Weltraumwetter · KI-Lageanalyse');
    title.id = 'space-analysis-modal-title';
    titles.append(kicker, title);
    const closeButton = el('button', 'space-btn compact', 'SCHLIESSEN');
    closeButton.type = 'button';
    closeButton.id = 'space-analysis-close';
    closeButton.addEventListener('click', closeAnalysisModal);
    header.append(titles, closeButton);

    const riskRow = el('div', 'space-analysis-risk-row');
    riskRow.id = 'space-analysis-risk-row';

    const tabs = el('div', 'space-analysis-tabs');
    tabs.setAttribute('role', 'tablist');
    for (const definition of [
        { id: 'live', label: '● LIVE CORE' },
        { id: 'packages', label: 'PAKETE' },
        { id: 'report', label: 'FINALBERICHT' }
    ]) {
        const button = el('button', 'space-analysis-tab' + (definition.id === 'live' ? ' is-active' : ''), definition.label);
        button.type = 'button';
        button.dataset.tab = definition.id;
        button.setAttribute('role', 'tab');
        button.setAttribute('aria-selected', definition.id === 'live' ? 'true' : 'false');
        button.addEventListener('click', () => switchAnalysisTab(definition.id));
        tabs.appendChild(button);
    }

    const panels = el('div', 'space-analysis-tab-panels');

    const livePanel = el('div', 'space-analysis-tab-panel is-active');
    livePanel.id = 'space-analysis-tab-live';
    livePanel.dataset.tabPanel = 'live';
    const liveGrid = el('div', 'space-analysis-live-grid space-analysis-live-hud');

    const stepsColumn = el('div', 'space-analysis-steps-col');
    stepsColumn.append(el('div', 'space-metric-label', 'DATENPAKETE'));
    const stepRail = el('ol', 'space-analysis-step-rail space-analysis-step-stack');
    stepRail.id = 'space-analysis-steps';
    stepsColumn.appendChild(stepRail);

    const orbitColumn = el('div', 'space-analysis-orbit-col');
    const orbit = el('div', 'space-analysis-orbit');
    orbit.id = 'space-analysis-orbit';
    orbit.innerHTML = `
        <div class="space-orbit-glow"></div>
        <div class="space-orbit-ring space-orbit-ring-a"></div>
        <div class="space-orbit-ring space-orbit-ring-b"></div>
        <div class="space-orbit-ring space-orbit-ring-c"></div>
        <svg class="space-orbit-arc" viewBox="0 0 120 120" aria-hidden="true">
            <circle class="space-orbit-arc-track" cx="60" cy="60" r="52" />
            <circle class="space-orbit-arc-value" id="space-orbit-arc-value" cx="60" cy="60" r="52" />
        </svg>
        <div class="space-orbit-core">
            <span class="space-orbit-emoji" id="space-analysis-orbit-emoji">🛰️</span>
            <div class="space-orbit-label" id="space-analysis-orbit-label">PIPELINE START</div>
            <div class="space-orbit-pct" id="space-analysis-orbit-pct">0% Fortschritt</div>
        </div>
    `;
    const orbitMeta = el('div', 'space-orbit-meta');
    orbitMeta.id = 'space-analysis-orbit-meta';
    orbitMeta.textContent = 'Simulierter Fortschritt · KI im Hintergrund';
    const thinkLog = el('div', 'space-analysis-think-log space-analysis-think-compact');
    thinkLog.id = 'space-analysis-think-log';
    thinkLog.setAttribute('aria-live', 'polite');
    orbitColumn.append(orbit, orbitMeta, thinkLog);
    liveGrid.append(stepsColumn, orbitColumn);
    livePanel.appendChild(liveGrid);

    const packagesPanel = el('div', 'space-analysis-tab-panel');
    packagesPanel.id = 'space-analysis-tab-packages';
    packagesPanel.dataset.tabPanel = 'packages';
    packagesPanel.hidden = true;
    const packageList = el('div', 'space-analysis-package-cards');
    packageList.id = 'space-analysis-package-cards';
    packagesPanel.append(el('div', 'space-metric-label', 'ZWISCHENBERICHTE PRO DATENPAKET'), packageList);

    const reportPanel = el('div', 'space-analysis-tab-panel');
    reportPanel.id = 'space-analysis-tab-report';
    reportPanel.dataset.tabPanel = 'report';
    reportPanel.hidden = true;
    const finalWrap = el('div', 'space-analysis-final');
    finalWrap.id = 'space-analysis-final';
    finalWrap.append(el('div', 'space-metric-label', 'FINALER LAGEBERICHT'));
    const finalBody = el('article', 'space-analysis-final-body markdown-body');
    finalBody.id = 'space-analysis-final-body';
    finalBody.textContent = 'Noch kein Finalbericht — Pipeline läuft oder wartet.';
    finalWrap.appendChild(finalBody);
    reportPanel.appendChild(finalWrap);

    const intermediateBody = el('div');
    intermediateBody.id = 'space-analysis-intermediate-body';
    intermediateBody.hidden = true;

    panels.append(livePanel, packagesPanel, reportPanel, intermediateBody);

    const status = el('div', 'space-analysis-status');
    status.id = 'space-analysis-status';
    status.textContent = 'Bereit.';

    const footer = el('footer', 'space-analysis-modal-footer');
    const rerun = el('button', 'space-btn primary', 'ANALYSE NEU STARTEN');
    rerun.type = 'button';
    rerun.id = 'space-analysis-rerun';
    rerun.addEventListener('click', () => {
        document.dispatchEvent(new CustomEvent('space-analysis-rerun'));
    });
    footer.append(status, rerun);

    panel.append(header, riskRow, tabs, panels, footer);
    overlay.appendChild(panel);
    overlay.addEventListener('click', event => {
        if (event.target === overlay) closeAnalysisModal();
    });
    document.body.appendChild(overlay);
    return overlay;
}

export function switchAnalysisTab(tabId) {
    analysisState.activeTab = tabId;
    document.querySelectorAll('.space-analysis-tab').forEach(button => {
        const active = button.dataset.tab === tabId;
        button.classList.toggle('is-active', active);
        button.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    document.querySelectorAll('.space-analysis-tab-panel').forEach(panel => {
        const active = panel.dataset.tabPanel === tabId;
        panel.hidden = !active;
        panel.classList.toggle('is-active', active);
    });
}

export function openAnalysisModal() {
    const overlay = ensureAnalysisModal();
    overlay.hidden = false;
    overlay.classList.add('is-open');
    switchAnalysisTab('live');
    return overlay;
}

export function closeAnalysisModal() {
    if (analysisState.abort) {
        try { analysisState.abort.abort(); } catch (_) { /* abort is best effort */ }
        analysisState.abort = null;
    }
    stopThinkingSimulation();
    setOrbitVisual('idle', false);
    analysisState.running = false;
    const overlay = document.getElementById('space-analysis-modal');
    if (overlay) {
        overlay.hidden = true;
        overlay.classList.remove('is-open');
    }
}

export function renderRiskChips(risks) {
    const row = document.getElementById('space-analysis-risk-row');
    if (!row || !risks) return;
    row.replaceChildren();
    const chips = [
        { label: 'GESAMT', value: `${risks.overall || '—'} · ${risks.overall_score ?? '—'}`, tone: riskTone(risks.overall) },
        { label: 'R', value: risks.radio_r || '—', tone: 'r' },
        { label: 'S', value: risks.radiation_s || '—', tone: 's' },
        { label: 'G', value: risks.geomag_g || '—', tone: 'g' },
        { label: 'IMF', value: risks.wind_imf || '—', tone: 'imf' },
        { label: 'AURORA', value: risks.aurora || '—', tone: 'aurora' }
    ];
    for (const chip of chips) {
        const node = el('div', `space-risk-chip tone-${chip.tone}`);
        node.append(el('span', 'space-risk-chip-label', chip.label), el('strong', '', chip.value));
        row.appendChild(node);
    }
}

function riskTone(overall) {
    const value = String(overall || '').toUpperCase();
    if (value === 'EXTREME' || value === 'SEVERE') return 'g';
    if (value === 'HIGH') return 'r';
    if (value === 'ELEVATED') return 'imf';
    if (value === 'UNBEKANNT') return 'unknown';
    return 'ok';
}

export function setAnalysisStatus(text, isError) {
    const status = document.getElementById('space-analysis-status');
    if (!status) return;
    status.textContent = text;
    status.classList.toggle('is-error', !!isError);
}

function renderMarkdownInto(node, markdown) {
    if (!node) return;
    try {
        node.innerHTML = formatMarkdown(markdown || '');
    } catch (_) {
        node.textContent = markdown || '';
    }
}

export function setIntermediateBody(markdown) {
    const body = document.getElementById('space-analysis-intermediate-body');
    renderMarkdownInto(body, markdown || '');
}

export function setFinalReport(markdown, risks) {
    const body = document.getElementById('space-analysis-final-body');
    if (risks) renderRiskChips(risks);
    renderMarkdownInto(body, markdown || '');
    const hint = document.getElementById('space-analysis-result');
    if (hint) hint.textContent = 'Analyse abgeschlossen — Finalbericht im Tab „FINALBERICHT“.';
    switchAnalysisTab('report');
    setOrbitVisual('synthesis', false, 100);
    const meta = document.getElementById('space-analysis-orbit-meta');
    if (meta) meta.textContent = `Pipeline 100% · ${overallPipelinePercent()}% Domänen`;
}

export { PACKAGE_VISUALS, packageVisual };
