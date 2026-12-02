// Colleague dashboard (daily overview, projects, runs, suggestions), moved verbatim
// from ./personal_mode.js (repository 500-line rule). personal_mode.js stays the
// public entry; it imports this renderer from loadPersonalMode.
import { state } from './state.js';
import * as api from './api.js';
async function updateColleagueDashboard(profile, status) {
    const elOverview = document.getElementById("colleague-daily-overview");
    const elProjects = document.getElementById("colleague-active-projects");
    const elRuns = document.getElementById("colleague-prioritized-runs");
    const elSuggestions = document.getElementById("colleague-suggestions");
    if (!elOverview) return;

    // 1. Daily Overview / Greeting (Harden: Pure DOM construction, no innerHTML with user variable)
    const operatorName = profile.display_name || "Operator";
    const now = new Date();
    const deTime = now.toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit' });
    const deDate = now.toLocaleDateString('de-DE', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
    
    let timeGreeting = "Guten Tag";
    const hour = now.getHours();
    if (hour < 5) timeGreeting = "Gute Nacht";
    else if (hour < 11) timeGreeting = "Guten Morgen";
    else if (hour < 18) timeGreeting = "Guten Tag";
    else timeGreeting = "Guten Abend";

    elOverview.replaceChildren();
    const str1 = document.createElement("strong");
    str1.textContent = `${timeGreeting}, ${operatorName}!`;
    const br1 = document.createElement("br");
    const spanDate = document.createElement("span");
    spanDate.textContent = `Es ist ${deTime} Uhr am ${deDate}.`;
    const br2 = document.createElement("br");
    const spanText = document.createElement("span");
    spanText.textContent = "Aethel steht für autonome Impulse bereit. Systemzustand: ";
    const strStable = document.createElement("strong");
    strStable.textContent = "STABIL";
    const dot = document.createTextNode(".");
    
    elOverview.append(str1, br1, spanDate, br2, spanText, strStable, dot);

    // 2. Active Projects (Mounted Dirs) (Harden: Pure DOM, no innerHTML)
    try {
        const settings = await api.getSettings();
        const dirs = settings.mounted_dirs || [];
        elProjects.replaceChildren();
        if (dirs.length === 0) {
            const span = document.createElement("span");
            span.className = 'colleague-empty-state';
            span.textContent = "Keine aktiven Projektordner freigegeben.";
            elProjects.appendChild(span);
        } else {
            for (const d of dirs) {
                const item = document.createElement("div");
                item.className = 'colleague-project-row';
                const chevron = document.createElement("span");
                chevron.className = 'colleague-chevron';
                chevron.textContent = "›";
                const text = document.createTextNode(` ${d}`);
                item.append(chevron, text);
                elProjects.appendChild(item);
            }
        }
    } catch(e) {
        console.error("Failed to load active projects", e);
    }

    // 3. Prioritized Runs (paused or running)
    try {
        const runsPayload = await api.getRuns();
        const activeRuns = (runsPayload.runs || []).filter(run => ["running", "paused", "waiting_approval"].includes(run.status));
        elRuns.replaceChildren();
        if (activeRuns.length === 0) {
            const span = document.createElement("span");
            span.className = 'colleague-empty-state';
            span.textContent = "Keine ausstehenden oder aktiven Runs.";
            elRuns.appendChild(span);
        } else {
            for (const run of activeRuns) {
                const item = document.createElement("div");
                item.className = 'colleague-run-row';
                const title = document.createElement("span");
                title.textContent = run.objective.length > 25 ? run.objective.slice(0, 22) + "..." : run.objective;
                const statusBadge = document.createElement("strong");
                statusBadge.textContent = run.status.toUpperCase();
                statusBadge.className = run.status === 'running' ? 'running' : 'attention';
                item.append(title, statusBadge);
                elRuns.appendChild(item);
            }
        }
    } catch(e) {
        console.error("Failed to load runs", e);
    }

    // 4. Proactive suggestions
    const suggestions = [
        { label: "🔍 Log-Audit analysieren", objective: "Analysiere security_audit.json und erstelle einen kurzen Bericht über blockierte Aktionen und Risiken" },
        { label: "🛠️ Systemdiagnose exportieren", objective: "Rufe die System-Diagnostics auf und überprüfe den Gesundheitszustand der Provider" },
        { label: "🧹 Workspace aufräumen", objective: "Analysiere den Workspace und finde temporäre oder ungenutzte Backup-Dateien zum Aufräumen" }
    ];

    elSuggestions.replaceChildren();
    for (const sug of suggestions) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "cyber-button font-mono colleague-suggestion-button";
        btn.textContent = sug.label;
        btn.addEventListener("click", async () => {
            btn.disabled = true;
            try {
                const run = await api.createRun({
                    objective: sug.objective,
                    profile_id: "developer",
                    model_id: state.currentModel,
                    cost_budget_usd: 2,
                    steps: [
                        { kind: "plan", title: "Vorschlag auswerten & Planen" },
                        { kind: "report", title: "Verifizierten Bericht ausgeben" }
                    ]
                });
                await api.runAction(run.id, "start");
                window.showAethelToast?.(`Run '${sug.label}' im Run Center gestartet.`, 'success');
            } catch(e) {
                window.showAethelToast?.(`Vorschlag-Start fehlgeschlagen: ${e.message}`, 'error');
            } finally {
                btn.disabled = false;
            }
        });
        elSuggestions.appendChild(btn);
    }
}

export { updateColleagueDashboard };
