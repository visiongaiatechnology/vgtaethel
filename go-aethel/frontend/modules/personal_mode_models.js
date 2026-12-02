// Personal Core model-select hydration, moved verbatim from ./personal_mode.js
// (repository 500-line rule). personal_mode.js imports it for loadPersonalMode.
import * as api from './api.js';
async function populatePersonalModelSelects(primaryModel, fallbackModel) {
    const primary = document.getElementById("personal-primary-model");
    const fallback = document.getElementById("personal-fallback-model");
    if (!primary || !fallback) return;

    let models = [];
    try {
        const data = await api.getModels();
        models = Array.isArray(data?.models) ? data.models : [];
    } catch (error) {
        console.warn("Personal model selects: registry unavailable, using selected ids only", error);
    }
    const fill = (select, selected, includeNone) => {
        select.replaceChildren();
        if (includeNone) {
            const none = document.createElement("option");
            none.value = "";
            none.textContent = "Kein Fallback";
            select.appendChild(none);
        }
        // Flat options only (WebView2-safe) — no optgroup.
        for (const model of models) {
            if (!model?.id) continue;
            const opt = document.createElement("option");
            opt.value = model.id;
            opt.textContent = model.name ? `${model.name} (${model.provider || "Andere"})` : model.id;
            if (model.id === selected) opt.selected = true;
            select.appendChild(opt);
        }
        if (selected && !models.some(model => model.id === selected)) {
            const opt = document.createElement("option");
            opt.value = selected;
            opt.textContent = `${selected} (gespeichert)`;
            opt.selected = true;
            select.appendChild(opt);
        }
    };

    fill(primary, primaryModel || models[0]?.id || "", false);
    fill(fallback, fallbackModel || "", true);
}

export { populatePersonalModelSelects };
