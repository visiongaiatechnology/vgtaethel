// STATUS: DIAMANT VGT SUPREME
// Workspace Use-Case Presets & Sidebar Menu Visibility Engine.

import { state } from './state.js';
import { currentLanguage } from './i18n.js';
import { obT } from './i18n_onboarding.js';

const PREFS_STORAGE_KEY = 'aethel_ui_preferences';

export const VIEW_CATALOG = Object.freeze([
    { id: 'core', navId: 'nav-btn-core', section: 'assistant', labelKey: 'nav.core', fallback: 'Neural Core', locked: true },
    { id: 'chat', navId: 'nav-btn-chat', section: 'assistant', labelKey: 'nav.chat', fallback: 'Chat' },
    { id: 'personas', navId: 'nav-btn-personas', section: 'assistant', labelKey: 'nav.personas', fallback: 'Personas' },
    { id: 'control', navId: 'nav-btn-control', section: 'assistant', labelKey: 'nav.operator', fallback: 'Live-Operator' },
    { id: 'mail', navId: 'nav-btn-mail', section: 'assistant', label: 'E-Mail Command' },

    { id: 'code', navId: 'nav-btn-code', section: 'workspace', label: 'VGT Code' },
    { id: 'sphere', navId: 'nav-btn-sphere', section: 'workspace', labelKey: 'nav.sphere', fallback: 'Sphere' },
    { id: 'memory', navId: 'nav-btn-memory', section: 'workspace', labelKey: 'nav.memory', fallback: 'Nexus Memory' },
    { id: 'personal', navId: 'nav-btn-personal', section: 'workspace', labelKey: 'nav.personal', fallback: 'Personal Core' },

    { id: 'globalWatch', navId: 'nav-btn-global-watch', section: 'global-watch', labelKey: 'nav.globe', fallback: 'Live-Globus & Feeds' },
    { id: 'shadow', navId: 'nav-btn-shadow', section: 'global-watch', label: 'SHADOW OSINT' },
    { id: 'space', navId: 'nav-btn-space', section: 'global-watch', label: 'Weltraum Dashboard' },
    { id: 'tasks', navId: 'nav-btn-tasks', section: 'global-watch', labelKey: 'nav.runs', fallback: 'Run Center' },

    { id: 'case', navId: 'nav-btn-case', section: 'case-workspace', labelKey: 'nav.cases', fallback: 'Cases & Evidenz' },
    { id: 'workbench', navId: 'nav-btn-workbench', section: 'case-workspace', label: 'Intelligence Workbench' },
    { id: 'security', navId: 'nav-btn-security', section: 'case-workspace', labelKey: 'nav.security', fallback: 'Security & Audit' },
    { id: 'archive', navId: 'nav-btn-archive', section: 'case-workspace', labelKey: 'nav.archive', fallback: 'Chat-Archiv' },

    { id: 'settings', navId: 'nav-btn-settings', section: 'footer', labelKey: 'settings.title', fallback: 'Einstellungen', locked: true },
]);

const SECTION_META = Object.freeze([
    { id: 'assistant', labelKey: 'sec.assistant' },
    { id: 'workspace', labelKey: 'sec.workspace' },
    { id: 'global-watch', labelKey: 'sec.globalWatch' },
    { id: 'case-workspace', labelKey: 'sec.cases' },
    { id: 'footer', labelKey: 'settings.title' },
]);

export const USE_CASE_PRESETS = Object.freeze({
    allround: VIEW_CATALOG.map(v => v.id),
    coding: ['core', 'chat', 'code', 'personas', 'memory', 'tasks', 'security', 'archive', 'settings'],
    osint: ['core', 'chat', 'globalWatch', 'shadow', 'space', 'case', 'workbench', 'security', 'memory', 'tasks', 'archive', 'settings'],
    personal: ['core', 'chat', 'personas', 'mail', 'sphere', 'memory', 'personal', 'archive', 'settings'],
    minimal: ['core', 'chat', 'memory', 'archive', 'settings'],
});

export function presetToVisibleViews(profile) {
    const enabledSet = new Set(USE_CASE_PRESETS[profile] || USE_CASE_PRESETS.allround);
    const out = {};
    for (const item of VIEW_CATALOG) {
        out[item.id] = item.locked ? true : enabledSet.has(item.id);
    }
    return out;
}

export function normalizePreferences(raw = {}) {
    const profile = ['allround', 'coding', 'osint', 'personal', 'minimal', 'custom'].includes(raw?.use_case_profile)
        ? raw.use_case_profile
        : 'allround';
    const base = presetToVisibleViews(profile === 'custom' ? 'allround' : profile);
    if (raw?.visible_views && typeof raw.visible_views === 'object') {
        for (const item of VIEW_CATALOG) {
            if (typeof raw.visible_views[item.id] === 'boolean') {
                base[item.id] = item.locked ? true : raw.visible_views[item.id];
            }
        }
    }
    base.core = true;
    base.settings = true;
    return {
        language: raw?.language || currentLanguage(),
        use_case_profile: profile,
        visible_views: base,
        onboarding_done: Boolean(raw?.onboarding_done),
    };
}

export function loadLocalPreferences() {
    try {
        const stored = localStorage.getItem(PREFS_STORAGE_KEY);
        if (stored) return normalizePreferences(JSON.parse(stored));
    } catch (_) { /* ignore */ }
    return normalizePreferences({ language: currentLanguage(), use_case_profile: 'allround' });
}

export function applyMenuVisibility(rawPrefs) {
    const prefs = normalizePreferences(rawPrefs);
    state.visibleViews = prefs.visible_views;
    try {
        localStorage.setItem(PREFS_STORAGE_KEY, JSON.stringify(prefs));
    } catch (_) { /* ignore */ }

    const sectionVisibleCounts = { assistant: 0, workspace: 0, 'global-watch': 0, 'case-workspace': 0 };
    for (const item of VIEW_CATALOG) {
        const navBtn = document.getElementById(item.navId);
        const visible = item.locked ? true : prefs.visible_views[item.id] !== false;
        if (navBtn) {
            navBtn.classList.toggle('vgt-view-hidden', !visible);
        }
        if (visible && item.section in sectionVisibleCounts) {
            sectionVisibleCounts[item.section] += 1;
        }
    }

    for (const [sec, count] of Object.entries(sectionVisibleCounts)) {
        const hdr = document.getElementById(`nav-section-hdr-${sec}`);
        const content = document.getElementById(`nav-section-${sec}`);
        hdr?.classList.toggle('vgt-section-hidden', count === 0);
        content?.classList.toggle('vgt-section-hidden', count === 0);
    }

    const activeHidden = Object.entries(state.views || {}).some(([viewId, el]) => {
        if (!el || el.classList.contains('hidden')) return false;
        return prefs.visible_views[viewId] === false && viewId !== 'core' && viewId !== 'settings';
    });
    if (activeHidden && typeof window.switchMode === 'function') {
        window.switchMode('core', { automatic: true });
    }
    return prefs;
}

export async function persistPreferences(rawPrefs) {
    const prefs = applyMenuVisibility(rawPrefs);
    try {
        const res = await fetch(`${state.API_BASE}/v1/settings/preferences`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(prefs),
        });
        if (res.ok) {
            const payload = await res.json();
            if (payload?.preferences) return applyMenuVisibility(payload.preferences);
        }
    } catch (e) {
        console.warn('Preferences backend sync deferred', e);
    }
    return prefs;
}

export async function hydrateMenuPreferencesFromBackend() {
    const local = applyMenuVisibility(loadLocalPreferences());
    try {
        const res = await fetch(`${state.API_BASE}/v1/settings/preferences`);
        if (res.ok) {
            const payload = await res.json();
            if (payload?.preferences) {
                return applyMenuVisibility(payload.preferences);
            }
        }
    } catch (_) { /* keep local fallback cleanly */ }
    return local;
}

export function renderMenuCustomizer(container, currentPrefs, onChange) {
    if (!container) return;
    let working = normalizePreferences(currentPrefs);
    container.replaceChildren();

    const presetRow = document.createElement('div');
    presetRow.className = 'v5-preset-pills';
    for (const key of ['allround', 'coding', 'osint', 'personal', 'minimal']) {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'cyber-button font-mono v5-preset-pill' + (working.use_case_profile === key ? ' active' : '');
        btn.textContent = obT(`preset.${key}.name`);
        btn.addEventListener('click', () => {
            working = normalizePreferences({
                ...working,
                use_case_profile: key,
                visible_views: presetToVisibleViews(key),
            });
            renderMenuCustomizer(container, working, onChange);
            onChange?.(working);
        });
        presetRow.appendChild(btn);
    }

    const summary = document.createElement('div');
    summary.className = 'v5-menu-summary font-mono';
    const updateSummary = () => {
        const enabled = VIEW_CATALOG.filter(v => working.visible_views[v.id] !== false).length;
        summary.textContent = obT('activeCount', { n: enabled, total: VIEW_CATALOG.length });
    };
    updateSummary();

    const matrix = document.createElement('div');
    matrix.className = 'v5-menu-matrix';
    for (const sec of SECTION_META) {
        const group = document.createElement('div');
        group.className = 'v5-menu-group';
        const heading = document.createElement('h5');
        heading.className = 'v5-menu-group-title';
        heading.textContent = obT(sec.labelKey);
        group.appendChild(heading);

        for (const item of VIEW_CATALOG.filter(v => v.section === sec.id)) {
            const label = document.createElement('label');
            label.className = 'v5-menu-toggle' + (item.locked ? ' is-locked' : '');
            const input = document.createElement('input');
            input.type = 'checkbox';
            input.checked = item.locked || working.visible_views[item.id] !== false;
            input.disabled = Boolean(item.locked);
            input.addEventListener('change', () => {
                working.visible_views[item.id] = input.checked;
                working.use_case_profile = 'custom';
                presetRow.querySelectorAll('.v5-preset-pill').forEach(p => p.classList.remove('active'));
                updateSummary();
                onChange?.(normalizePreferences(working));
            });
            const name = document.createElement('span');
            name.textContent = item.label || item.fallback || item.id;
            label.append(input, name);
            if (item.locked) {
                const badge = document.createElement('span');
                badge.className = 'v5-pinned-tag';
                badge.textContent = obT('pinned');
                label.appendChild(badge);
            }
            group.appendChild(label);
        }
        matrix.appendChild(group);
    }

    container.append(presetRow, summary, matrix);
}
