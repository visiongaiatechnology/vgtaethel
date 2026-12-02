// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — shared analysis pipeline state and static presentation data.
// Import-free so the values are inspectable and testable without a DOM.

export const PACKAGE_VISUALS = Object.freeze({
    geomag: { emoji: '🌍', hue: '#34d399', label: 'Geomagnetik', short: 'GEOMAGNETIK' },
    flares: { emoji: '☀️', hue: '#ff7b00', label: 'Flares / X-Ray', short: 'FLARES LADEN' },
    protons: { emoji: '⚛️', hue: '#a78bfa', label: 'Protonen', short: 'PROTONEN LADEN' },
    wind_imf: { emoji: '💨', hue: '#00f0ff', label: 'Sonnenwind / IMF', short: 'WIND / IMF' },
    aurora: { emoji: '🌌', hue: '#53f6b7', label: 'Aurora', short: 'AURORA SCOPE' },
    synthesis: { emoji: '🧠', hue: '#e8a07a', label: 'Finale Synthese', short: 'SYNTHESE' },
    idle: { emoji: '🛰️', hue: '#00f0ff', label: 'Pipeline', short: 'PIPELINE START' }
});

export const THINKING_TEMPLATES = Object.freeze({
    geomag: ['Kp & G-Skala korrelieren…', 'Dst-Schwellen prüfen…', 'GPS / Netz / HF bewerten…'],
    flares: ['GOES X-Ray lesen…', 'R-Skala ableiten…', 'Flare-Peaks scannen…'],
    protons: ['Protonen ≥10 MeV…', 'S-Skala gewichten…', 'Satelliten-Risiko…'],
    wind_imf: ['Wind Speed/Density…', 'Bt / Bz koppeln…', 'IMF-Coupling…'],
    aurora: ['Hemispheric Power…', 'Min-Breite prüfen…', 'Mitteleuropa-Chance…'],
    synthesis: ['Domänen mergen…', 'Risikoklassen bauen…', 'Finalbericht…'],
    idle: ['Snapshot binden…', 'Pipeline vorbereiten…']
});

export const DEFAULT_PIPELINE = Object.freeze([
    { id: 'geomag', title: 'Geomagnetik' },
    { id: 'flares', title: 'Flares / X-Ray' },
    { id: 'protons', title: 'Protonen' },
    { id: 'wind_imf', title: 'Sonnenwind / IMF' },
    { id: 'aurora', title: 'Aurora' },
    { id: 'synthesis', title: 'Finale Synthese' }
]);

// Mutable analysis state shared by the view, progress and pipeline modules.
export const analysisState = {
    abort: null,
    running: false,
    activeTab: 'live',
    thinkingTimer: null,
    progressTimer: null,
    currentPackageProgress: 0,
    pipelineOrder: [],
    packageReports: new Map()
};

export function packageVisual(packageId) {
    return PACKAGE_VISUALS[packageId] || PACKAGE_VISUALS.idle;
}

export function overallPipelinePercent() {
    const order = analysisState.pipelineOrder.length
        ? analysisState.pipelineOrder
        : DEFAULT_PIPELINE.map(entry => entry.id);
    if (!order.length) return 0;
    let sum = 0;
    for (const id of order) {
        const status = analysisState.packageReports.get(id)?.status;
        if (status === 'done') sum += 100;
        else if (status === 'running') sum += analysisState.currentPackageProgress;
    }
    return Math.round(sum / order.length);
}
