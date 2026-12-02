// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — analysis entry point and SSE pipeline event handling.
// The snapshot handed to the analysis is the exact source-attributed payload from
// /v1/space/weather; the backend never adds measurements that were not delivered.
import { el } from './space_dashboard_shared.js';
import { state } from './state.js';
import {
    analysisState, packageVisual, PACKAGE_VISUALS, DEFAULT_PIPELINE, overallPipelinePercent
} from './space_dashboard_analysis_state.js';
import {
    ensureAnalysisModal, openAnalysisModal, setAnalysisStatus, setIntermediateBody,
    setFinalReport, renderRiskChips, switchAnalysisTab
} from './space_dashboard_analysis_view.js';
import {
    clearThinkingLog, seedStepList, setStepState, setOrbitVisual, stopThinkingSimulation,
    startThinkingSimulation, appendThinkLine
} from './space_dashboard_analysis_progress.js';

let analysisSnapshot = null;

// setSpaceAnalysisSnapshot binds the last real weather snapshot for the pipeline.
export function setSpaceAnalysisSnapshot(snapshot) {
    analysisSnapshot = snapshot || null;
}

export function getSpaceAnalysisSnapshot() {
    return analysisSnapshot;
}

export function buildAnalysisConsole() {
    const card = el('section', 'space-panel space-analysis accent-cyan');
    const head = el('header', 'space-panel-head row');
    const titles = el('div');
    titles.append(
        el('div', 'space-eyebrow', 'AETHEL WELTRAUM-INTELLIGENZ'),
        el('h3', 'space-analysis-title', 'Kognitive Astrophysik-Analyse')
    );
    const button = el('button', 'space-btn primary', 'ASTROPHYSIK-ANALYSE STARTEN ›');
    button.type = 'button';
    button.id = 'btn-generate-space-analysis';
    button.addEventListener('click', () => generateSpaceAnalysis());
    head.append(titles, button);
    const result = el('div', 'space-analysis-result',
        'Öffnet ein Analyse-Popup: Datenpakete nacheinander → Zwischenberichte → Finaler Risikobericht (ohne Chat-Wechsel).');
    result.id = 'space-analysis-result';
    card.append(head, result);
    return card;
}

document.addEventListener('space-analysis-rerun', () => {
    generateSpaceAnalysis({ force: true });
});

/**
 * Primary analysis entry: opens the modal on the Space view and runs the multi-package
 * pipeline via /v1/space/analysis. Does NOT navigate to Chat.
 */
export async function generateSpaceAnalysis(opts = {}) {
    if (analysisState.running && !opts.force) return;
    if (!analysisSnapshot) {
        openAnalysisModal();
        setAnalysisStatus('Kein Weltraumwetter-Snapshot. Bitte zuerst SYNC TELEMETRIE.', true);
        seedStepList([]);
        return;
    }

    openAnalysisModal();
    analysisState.running = true;
    analysisState.packageReports.clear();
    clearThinkingLog();
    analysisState.currentPackageProgress = 0;
    if (analysisState.abort) {
        try { analysisState.abort.abort(); } catch (_) { /* abort is best effort */ }
    }
    analysisState.abort = new AbortController();

    setAnalysisStatus('Starte Multi-Step-Analyse…');
    seedStepList(DEFAULT_PIPELINE.map(entry => ({ ...entry })));
    setOrbitVisual('geomag', true, 5);
    startThinkingSimulation('geomag');
    setStepState('geomag', 'running');
    switchAnalysisTab('live');

    const startButton = document.getElementById('btn-generate-space-analysis');
    if (startButton) {
        startButton.disabled = true;
        startButton.textContent = 'ANALYSE LÄUFT…';
    }

    try {
        const response = await fetch(`${state.API_BASE}/v1/space/analysis`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            signal: analysisState.abort.signal,
            body: JSON.stringify({
                model_id: state.currentModel,
                snapshot: analysisSnapshot,
                language: localStorage.getItem('aethel_ui_language') || 'de'
            })
        });
        if (!response.ok) {
            throw new Error((await response.text()).slice(0, 240) || `HTTP ${response.status}`);
        }
        if (!response.body) throw new Error('Kein Analyse-Stream empfangen.');

        const reader = response.body.getReader();
        const decoder = new TextDecoder('utf-8');
        let buffer = '';

        while (true) {
            const { value, done } = await reader.read();
            if (done) break;
            buffer += decoder.decode(value, { stream: true });
            const frames = buffer.split('\n\n');
            buffer = frames.pop() || '';
            for (const frame of frames) {
                for (const line of frame.split('\n')) {
                    if (!line.startsWith('data:')) continue;
                    const payload = line.slice(5).trimStart();
                    if (payload === '[DONE]') continue;
                    if (payload.startsWith('[[THINKING]]:')) {
                        appendThinkLine(payload.slice(13).trim(), 'real');
                        continue;
                    }
                    let event;
                    try {
                        event = JSON.parse(payload);
                    } catch (_) {
                        continue;
                    }
                    handleAnalysisEvent(event);
                }
            }
        }
        stopThinkingSimulation();
        setOrbitVisual('synthesis', false, 100);
        setAnalysisStatus(`Pipeline abgeschlossen · Gesamt ${overallPipelinePercent()}%`);
        appendThinkLine('Alle Pakete verarbeitet · Finalbericht verfügbar.', 'ok');
    } catch (error) {
        stopThinkingSimulation();
        setOrbitVisual('idle', false, analysisState.currentPackageProgress);
        if (error?.name === 'AbortError') {
            setAnalysisStatus('Analyse abgebrochen.', true);
        } else {
            setAnalysisStatus(`Analyse fehlgeschlagen: ${error?.message || error}`, true);
            appendThinkLine(`Fehler: ${error?.message || error}`, 'err');
        }
    } finally {
        analysisState.running = false;
        analysisState.abort = null;
        if (startButton) {
            startButton.disabled = false;
            startButton.textContent = 'ASTROPHYSIK-ANALYSE STARTEN ›';
        }
    }
}

export function handleAnalysisEvent(event) {
    const type = event?.type;
    const data = event?.data;
    if (type === 'pipeline') {
        const saved = new Map(analysisState.packageReports);
        if (Array.isArray(data?.packages)) {
            seedStepList(data.packages);
            for (const [id, report] of saved) {
                if (report.status === 'done' || report.status === 'running') {
                    analysisState.packageReports.set(id, { ...analysisState.packageReports.get(id), ...report });
                    setStepState(id, report.status, report.body);
                }
            }
        }
        if (data?.risk_classes) renderRiskChips(data.risk_classes);
        setAnalysisStatus('Domänen-Queue aktiv — Fortschritt simuliert bis KI antwortet…');
        appendThinkLine('Queue geladen · warte auf Domänen-Engines…', 'ok');
        if (!analysisState.progressTimer) startThinkingSimulation('geomag');
        return;
    }
    if (type === 'step_start') {
        const id = data?.id || 'geomag';
        setStepState(id, 'running');
        startThinkingSimulation(id);
        setAnalysisStatus(`Analysiere: ${packageVisual(id).label || data?.title || id}`);
        const meta = document.getElementById('space-analysis-orbit-meta');
        if (meta) meta.textContent = data?.focus || packageVisual(id).label || id;
        const previous = analysisState.packageReports.get(id) || {};
        analysisState.packageReports.set(id, {
            ...previous,
            id,
            title: packageVisual(id).label || data?.title || id,
            risk: data?.risk_label || previous.risk || '',
            status: 'running'
        });
        if (data?.risk_label) {
            const riskElement = document.querySelector(`.space-analysis-step[data-step-id="${CSS.escape(id)}"] .space-analysis-step-risk`);
            if (riskElement) riskElement.textContent = data.risk_label;
        }
        return;
    }
    if (type === 'step_done') {
        const id = data?.package_id || data?.id;
        stopThinkingSimulation();
        analysisState.currentPackageProgress = 100;
        setOrbitVisual(id, false, 100);
        setStepState(id, 'done', data?.body);
        if (data?.risk_label) {
            const riskElement = document.querySelector(`.space-analysis-step[data-step-id="${CSS.escape(id)}"] .space-analysis-step-risk`);
            if (riskElement) riskElement.textContent = data.risk_label;
        }
        analysisState.packageReports.set(id, {
            ...(analysisState.packageReports.get(id) || {}),
            id,
            title: packageVisual(id).label || data?.title || id,
            risk: data?.risk_label || '',
            body: data?.body || '',
            source: data?.source || '',
            progress: 100,
            status: 'done'
        });
        appendThinkLine(`✓ ${packageVisual(id).label || id} fertig`, 'ok');
        setAnalysisStatus(`Paket fertig: ${packageVisual(id).label || id} · Gesamt ${overallPipelinePercent()}%`);
        if (data?.body) setIntermediateBody(data.body);
        return;
    }
    if (type === 'final') {
        stopThinkingSimulation();
        setOrbitVisual('synthesis', false, 100);
        setStepState('synthesis', 'done', data?.report);
        setFinalReport(data?.report || '', data?.risk_classes);
        setAnalysisStatus('Finalbericht bereit.');
        appendThinkLine('Synthese fertig · Tab FINALBERICHT', 'ok');
    }
}

export { ensureAnalysisModal, PACKAGE_VISUALS };
