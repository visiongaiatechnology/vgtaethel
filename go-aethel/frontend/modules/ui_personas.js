// Persona dropdown refresh and API-cost HUD painting, moved verbatim from ./ui.js
// (repository 500-line rule). ui.js stays the public entry and re-exports both
// exported functions.
import * as api from './api.js';
export async function refreshAPICosts() {
    const elCostsToday = document.getElementById("hud-costs-today");
    const elCostsMonth = document.getElementById("hud-costs-month");
    if (!elCostsToday || !elCostsMonth) return;
    try {
        const data = await api.getAPICosts();
        if (data) {
            elCostsToday.textContent = `$${(data.today || 0).toFixed(4)}`;
            elCostsMonth.textContent = `$${(data.month || 0).toFixed(4)}`;
        }
    } catch (e) {
        console.error("Failed to refresh API costs", e);
    }
}

export function refreshPersonasDropdowns() {
    const sidebarDropdown = document.getElementById("persona-dropdown");
    if (!sidebarDropdown) return;

    const personas = window.customPersonasList || [];

    replacePersonaOptions(sidebarDropdown, 'Aethel Standard-Verhalten', personas);

    const activePersonaId = localStorage.getItem("aethel_active_persona") || "default";
    sidebarDropdown.value = activePersonaId;

    document.querySelectorAll(".agent-role-persona-select").forEach(select => {
        const role = select.id.replace("agent-persona-", "");
        replacePersonaOptions(select, `Standard-${role.toUpperCase()}`, personas);

        const savedVal = localStorage.getItem(`aethel_agent_persona_${select.id}`) || "default";
        select.value = savedVal;
    });
}

function replacePersonaOptions(select, defaultLabel, personas) {
    const fragment = document.createDocumentFragment();
    const fallback = document.createElement('option');
    fallback.value = 'default';
    fallback.textContent = defaultLabel;
    fragment.appendChild(fallback);
    for (const persona of personas) {
        const option = document.createElement('option');
        option.value = String(persona.id || '').slice(0, 128);
        option.textContent = String(persona.name || 'Persona').slice(0, 120).toUpperCase();
        fragment.appendChild(option);
    }
    select.replaceChildren(fragment);
}
