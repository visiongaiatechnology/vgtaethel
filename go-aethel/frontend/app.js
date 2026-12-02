// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL // MAIN ENTRYPOINT MODULE (ES6)

import { state } from './modules/state.js';
import { switchMode, checkSystemStatus, refreshAPICosts } from './modules/ui.js';
import { setupSpeechRecognition } from './modules/voice.js';
import { refreshSecurityHUD, fetchActiveLeasesList, fetchSecurityAuditTrail } from './modules/security.js';
import { setupMemoryUIEvents } from './modules/memory.js';
import { setupSecretsUIEvents } from './modules/secrets.js';
import { setupControlUIEvents } from './modules/control.js';
import { setupTasksUIEvents, fetchKernelTasks } from './modules/tasks.js';
import { setupSettingsUIEvents, loadCustomPersonasSettings } from './modules/settings.js';
import { setupEventListeners } from './modules/app_events.js';
import { startGlobalRunApprovalMonitor } from './modules/run_approval_monitor.js';
import { startGlobalIntelligenceAlertMonitor } from './modules/intelligence_alert_monitor.js';
import { setupUIModernization } from './modules/ui_modernization.js';
import { setupI18n } from './modules/i18n.js';
import { setupOnboardingWizard } from './modules/onboarding.js';
import { hydrateMenuPreferencesFromBackend } from './modules/menu_visibility.js';
import { handleSovereignSkipSetup } from './modules/ui_bootstrap.js';
import { speakPersonalizedStartupGreeting } from './modules/startup_greeting.js';
import { startSentinelMonitor } from './modules/emergency_overlay.js';
import { initSpaceDashboard } from './modules/space_dashboard.js';
import { startPersonalOperationsMonitor } from './modules/personal_operations.js';
import { initMailWorkspace } from './modules/mail_workspace.js';
import { initOperatorWorkbench } from './modules/operator_workbench.js';
import { initShadowOSINT } from './modules/shadow_osint.js';
import { initVGTCode } from './modules/vgt_code.js';
import { ensureServerAuthGate } from './modules/server_auth.js';
import { initAccessibility } from './modules/a11y.js';

// Initialize Application
async function init() {
    // Keyboard/screen-reader layer must exist before the first dialog (auth gate) opens.
    initAccessibility();
    await ensureServerAuthGate();
    state.views = {
        core: document.getElementById("view-core"),
        chat: document.getElementById("view-chat"),
        code: document.getElementById("view-code"),
        personas: document.getElementById("view-personas"),
        agent: document.getElementById("view-agent"),
        control: document.getElementById("view-control"),
        security: document.getElementById("view-security"),
        memory: document.getElementById("view-memory"),
        personal: document.getElementById("view-personal"),
        sphere: document.getElementById("view-sphere"),
        tasks: document.getElementById("view-tasks"),
        settings: document.getElementById("view-settings"),
        archive: document.getElementById("view-archive"),
        globalWatch: document.getElementById("view-global-watch"),
        shadow: document.getElementById("view-shadow"),
        case: document.getElementById("view-case"),
        workbench: document.getElementById("view-workbench"),
        space: document.getElementById("view-space"),
        mail: document.getElementById("view-mail"),
    };

    state.navButtons = {
        core: document.getElementById("nav-btn-core"),
        chat: document.getElementById("nav-btn-chat"),
        code: document.getElementById("nav-btn-code"),
        personas: document.getElementById("nav-btn-personas"),
        agent: document.getElementById("nav-btn-agent"),
        control: document.getElementById("nav-btn-control"),
        security: document.getElementById("nav-btn-security"),
        memory: document.getElementById("nav-btn-memory"),
        personal: document.getElementById("nav-btn-personal"),
        sphere: document.getElementById("nav-btn-sphere"),
        tasks: document.getElementById("nav-btn-tasks"),
        settings: document.getElementById("nav-btn-settings"),
        archive: document.getElementById("nav-btn-archive"),
        globalWatch: document.getElementById("nav-btn-global-watch"),
        shadow: document.getElementById("nav-btn-shadow"),
        case: document.getElementById("nav-btn-case"),
        workbench: document.getElementById("nav-btn-workbench"),
        space: document.getElementById("nav-btn-space"),
        mail: document.getElementById("nav-btn-mail"),
    };

    const splash = document.getElementById("startup-splash-screen");
    const splashStatus = document.getElementById("splash-status-text");
    const splashStartButton = document.getElementById("splash-start-button");
    const splashProgressFill = splash?.querySelector(".splash-progress-value");
    const splashStartedAt = Date.now();
    const minimumSplashDuration = 1500;
    const setSplashProgress = (pct) => {
        if (splashProgressFill) splashProgressFill.style.width = `${Math.max(4, Math.min(100, pct))}%`;
    };

    let splashDismissed = false;
    let splashReady = false;

    const dismissSplash = () => {
        if (splashDismissed) return;
        // Operator must press START — never auto-enter the app.
        if (!splashReady) return;
        splashDismissed = true;
        if (splashStatus) splashStatus.textContent = "OPERATOR LINK ESTABLISHED // ENTERING CORE";
        if (splash) {
            splash.classList.add("startup-splash-exit");
            splash.style.opacity = "0";
            setTimeout(() => splash.remove(), 450);
        }
        // Only after the operator enters: personal startup briefing (if configured).
        window.setTimeout(() => {
            import('./modules/startup_briefing.js')
                .then(m => m.runConfiguredStartupBriefing())
                .catch(e => console.error('Startup briefing failed', e));
        }, 900);
    };

    const markSplashReady = () => {
        if (splashReady || splashDismissed) return;
        const remaining = Math.max(0, minimumSplashDuration - (Date.now() - splashStartedAt));
        window.setTimeout(() => {
            if (splashDismissed) return;
            splashReady = true;
            setSplashProgress(100);
            if (splashStatus) splashStatus.textContent = "SYSTEM BOOT READY // PRESS START";
            if (splashStartButton) {
                splashStartButton.hidden = false;
                splashStartButton.removeAttribute("hidden");
                try { splashStartButton.focus(); } catch (_) { /* ignore */ }
            }
        }, remaining);
    };

    if (splashStartButton) {
        splashStartButton.addEventListener("click", dismissSplash);
    }

    if (splash && splashStatus) {
        setSplashProgress(18);
        setTimeout(() => { if (!splashDismissed) { splashStatus.textContent = "INITIALIZING POLICY LEASES..."; setSplashProgress(38); } }, 350);
        setTimeout(() => { if (!splashDismissed) { splashStatus.textContent = "VERIFYING SECURITY SHIELD..."; setSplashProgress(62); } }, 700);
        setTimeout(() => { if (!splashDismissed) { splashStatus.textContent = "MOUNTING NEXUS MEMORY..."; setSplashProgress(82); } }, 1050);
        setTimeout(() => { if (!splashDismissed) { splashStatus.textContent = "SYNCHRONIZING OPERATOR INTERFACE..."; setSplashProgress(94); } }, 1400);
    }

    try {
        setupI18n();
        setupOnboardingWizard(handleSovereignSkipSetup);
        setupViewNavigation();
        setupSpeechRecognition();
        setupEventListeners({ onStartupWarningAccepted: speakPersonalizedStartupGreeting });
        setupMemoryUIEvents();
        setupSecretsUIEvents();
        setupTasksUIEvents();
        setupControlUIEvents();
        setupSettingsUIEvents();
        setupUIModernization();
        startSentinelMonitor();
        startPersonalOperationsMonitor();

        document.querySelectorAll(".nav-section-header").forEach(header => {
            const section = header.getAttribute("data-section");
            const content = document.getElementById(`nav-section-${section}`);
            const isCollapsed = localStorage.getItem(`aethel_sidebar_collapsed_${section}`) === "true";
            if (isCollapsed) {
                header.classList.add("collapsed");
                content?.classList.add("collapsed");
            }
            // Keyboard: the header is the disclosure control for its section.
            header.setAttribute("aria-expanded", isCollapsed ? "false" : "true");
            header.addEventListener("click", () => {
                header.classList.toggle("collapsed");
                content?.classList.toggle("collapsed");
                header.setAttribute("aria-expanded", header.classList.contains("collapsed") ? "false" : "true");
                localStorage.setItem(`aethel_sidebar_collapsed_${section}`, header.classList.contains("collapsed"));
            });
        });

        import('./modules/osint_watch.js').then(m => m.initGlobalWatch()).catch(e => console.error("Global Watch init failed", e));
        import('./modules/case_workspace.js').then(m => m.initCaseWorkspace()).catch(e => console.error("Case Workspace init failed", e));
        import('./modules/personal_mode.js').then(m => m.setupPersonalModeUIEvents()).catch(e => console.error('Personal Mode UI failed', e));
        import('./modules/agent_builder.js').then(m => m.setupAgentBuilder()).catch(e => console.error('Agent Builder UI failed', e));
        import('./modules/sphere.js').then(m => m.setupSphereWorkspace()).catch(e => console.error('Sphere Workspace UI failed', e));
        initSpaceDashboard();
        initMailWorkspace();
        initOperatorWorkbench();
        initShadowOSINT();
        initVGTCode();

        await checkSystemStatus();
        void hydrateMenuPreferencesFromBackend().catch(e => console.error('Menu preferences sync failed', e));
        void import('./modules/personal_mode.js').then(m => m.hydratePersonalModeAtBoot()).catch(e => console.error('Personal Core boot hydrate failed', e));
        void refreshAPICosts().catch(e => console.error('API costs unavailable', e));
        void loadCustomPersonasSettings().catch(e => console.error('Personas unavailable', e));

        if (!state.operatorSelectedMode) {
            switchMode("core", { automatic: true });
        }
    } catch (e) {
        console.error("Boot execution failed", e);
    } finally {
        // Reveal START button only — splash stays until operator confirms.
        markSplashReady();
    }

    startGlobalRunApprovalMonitor();
    startGlobalIntelligenceAlertMonitor();

    setInterval(() => {
        refreshSecurityHUD();
        refreshAPICosts();
        const activeView = Object.keys(state.views).find(key => state.views[key] && !state.views[key].classList.contains("hidden"));
        if (activeView === "core") {
            import('./modules/security.js').then(m => m.fetchKernelLogs());
            import('./modules/voice.js').then(m => m.refreshVoiceHealthHUD());
        }
        if (activeView === "security") {
            fetchActiveLeasesList();
            fetchSecurityAuditTrail();
        }
        fetchKernelTasks();
    }, 3000);
}

function setupViewNavigation() {
    Object.keys(state.navButtons).forEach(key => {
        if (state.navButtons[key]) {
            state.navButtons[key].addEventListener("click", () => {
                switchMode(key);
            });
        }
    });
}

// Start client on load
window.addEventListener("DOMContentLoaded", () => {
    init();
    if (window.speechSynthesis) {
        window.speechSynthesis.onvoiceschanged = () => {
            import('./modules/ui.js').then(m => m.loadVoices());
        };
    }
});
