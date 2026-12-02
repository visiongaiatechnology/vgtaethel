import { initPerfLifecycle } from './perf_lifecycle.js';
import { initPlanMode } from './plan_mode.js';
import { t } from './i18n.js';

const VIEW_META = Object.freeze({
    chat: ['CONVERSATION LAYER', 'chat.title', 'chat.subtitle'],
    agent: ['ORCHESTRATION LAYER', 'meta.agentTitle', 'meta.agentDesc'],
    security: ['TRUST CONTROL', 'nav.security', 'meta.secDesc'],
    memory: ['KNOWLEDGE LAYER', 'nav.memory', 'meta.memDesc'],
    personal: ['IDENTITY LAYER', 'nav.personal', 'meta.persDesc'],
    tasks: ['EXECUTION LAYER', 'nav.runs', 'meta.tasksDesc'],
    personas: ['BEHAVIOR LAYER', 'personas.title', 'meta.personasDesc'],
    archive: ['HISTORY LAYER', 'archive.title', 'meta.archiveDesc'],
});

function buildViewHeader(view, [kickerText, titleKey, descriptionKey]) {
    if (!view || view.querySelector(':scope > .vgt-view-header')) return;
    const header = document.createElement('header');
    header.className = 'vgt-view-header';

    const copy = document.createElement('div');
    copy.className = 'vgt-view-header-copy';
    const kicker = document.createElement('span');
    kicker.className = 'vgt-view-kicker';
    kicker.textContent = kickerText;
    const title = document.createElement('h2');
    title.className = 'vgt-view-title';
    title.dataset.i18n = titleKey;
    title.textContent = t(titleKey);
    const description = document.createElement('p');
    description.className = 'vgt-view-description';
    description.dataset.i18n = descriptionKey;
    description.textContent = t(descriptionKey);
    copy.append(kicker, title, description);

    const state = document.createElement('div');
    state.className = 'vgt-view-state';
    const dot = document.createElement('span');
    dot.className = 'vgt-view-state-dot';
    const label = document.createElement('span');
    label.dataset.i18n = 'meta.localCore';
    label.textContent = t('meta.localCore');
    state.append(dot, label);
    header.append(copy, state);
    view.prepend(header);
    view.setAttribute('aria-labelledby', `${view.id}-title`);
    title.id = `${view.id}-title`;
}

function setupDesktopSidebarToggle(header, sidebar) {
    if (!header || !sidebar || document.getElementById('vgt-sidebar-collapse-btn')) return;
    const btn = document.createElement('button');
    btn.id = 'vgt-sidebar-collapse-btn';
    btn.className = 'vgt-sidebar-toggle-btn';
    btn.type = 'button';
    const icon = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    icon.setAttribute('viewBox', '0 0 24 24');
    icon.setAttribute('width', '15');
    icon.setAttribute('height', '15');
    icon.setAttribute('fill', 'none');
    icon.setAttribute('stroke', 'currentColor');
    icon.setAttribute('stroke-width', '2');
    const rect = document.createElementNS('http://www.w3.org/2000/svg', 'rect');
    rect.setAttribute('x', '3');
    rect.setAttribute('y', '4');
    rect.setAttribute('width', '18');
    rect.setAttribute('height', '16');
    rect.setAttribute('rx', '2');
    const line = document.createElementNS('http://www.w3.org/2000/svg', 'line');
    line.setAttribute('x1', '9');
    line.setAttribute('y1', '4');
    line.setAttribute('x2', '9');
    line.setAttribute('y2', '20');
    icon.append(rect, line);
    btn.appendChild(icon);

    const applyCollapsed = (collapsed, notifyResize) => {
        document.body.classList.toggle('vgt-sidebar-collapsed', collapsed);
        btn.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
        btn.setAttribute('aria-label', collapsed ? 'Seitenleiste einblenden' : 'Seitenleiste einklappen');
        btn.title = collapsed ? 'Seitenleiste einblenden' : 'Seitenleiste einklappen';
        try { localStorage.setItem('aethel_sidebar_collapsed', String(collapsed)); } catch (_) {}
        if (notifyResize) {
            window.requestAnimationFrame(() => {
                window.dispatchEvent(new Event('resize'));
                import('./osint_watch.js').then(m => m.forceGlobeResize?.()).catch(() => {});
            });
        }
    };

    let initialCollapsed = false;
    try { initialCollapsed = localStorage.getItem('aethel_sidebar_collapsed') === 'true'; } catch (_) {}
    applyCollapsed(initialCollapsed, false);

    btn.addEventListener('click', () => {
        applyCollapsed(!document.body.classList.contains('vgt-sidebar-collapsed'), true);
    });
    window.AETHEL_TOGGLE_SIDEBAR = (nextState) => {
        const target = typeof nextState === 'boolean' ? nextState : !document.body.classList.contains('vgt-sidebar-collapsed');
        applyCollapsed(target, true);
    };

    header.prepend(btn);
}

function setupResponsiveNavigation() {
    const header = document.querySelector('.header-bar');
    const sidebar = document.querySelector('.sidebar');
    if (!header || !sidebar || document.getElementById('vgt-mobile-nav-toggle')) return;

    setupDesktopSidebarToggle(header, sidebar);

    const toggle = document.createElement('button');
    toggle.id = 'vgt-mobile-nav-toggle';
    toggle.className = 'vgt-mobile-nav-toggle';
    toggle.type = 'button';
    toggle.setAttribute('aria-label', 'Navigation öffnen');
    toggle.setAttribute('aria-expanded', 'false');
    toggle.textContent = 'MENU';

    const backdrop = document.createElement('button');
    backdrop.type = 'button';
    backdrop.className = 'vgt-sidebar-backdrop';
    backdrop.setAttribute('aria-label', 'Navigation schließen');

    const close = () => {
        document.body.classList.remove('vgt-sidebar-open');
        toggle.setAttribute('aria-expanded', 'false');
        toggle.setAttribute('aria-label', 'Navigation öffnen');
    };
    const open = () => {
        document.body.classList.add('vgt-sidebar-open');
        toggle.setAttribute('aria-expanded', 'true');
        toggle.setAttribute('aria-label', 'Navigation schließen');
    };
    toggle.addEventListener('click', () => document.body.classList.contains('vgt-sidebar-open') ? close() : open());
    backdrop.addEventListener('click', close);
    sidebar.addEventListener('click', event => {
        if (event.target.closest('.nav-menu-btn') && window.matchMedia('(max-width: 760px)').matches) close();
    });
    window.addEventListener('keydown', event => { if (event.key === 'Escape') close(); });
    window.addEventListener('resize', () => { if (!window.matchMedia('(max-width: 760px)').matches) close(); });

    header.prepend(toggle);
    document.body.appendChild(backdrop);
}

export function setupUIModernization() {
    // Start window/view lifecycle budgeting before any view mounts heavy surfaces
    // (boot field, sphere canvas, Cesium). No index.html change required.
    initPerfLifecycle();
    // Plan-Mode-Review: safe markdown plan card, operator approve/reject.
    initPlanMode();
    Object.entries(VIEW_META).forEach(([key, meta]) => buildViewHeader(document.getElementById(`view-${key}`), meta));
    setupResponsiveNavigation();
}
