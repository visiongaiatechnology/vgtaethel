// STATUS: DIAMANT VGT SUPREME
// Policy-Gated Local Stdio MCP Server Management Card inside Settings.

import { state } from './state.js';
import { t } from './i18n.js';
import { showConfirmDialog } from './a11y_dialogs.js';

export function installMCPSettingsCard() {
    if (document.getElementById('settings-mcp-card')) return;
    const layout = document.querySelector('#view-settings .settings-layout .settings-col:first-child');
    if (!layout) return;

    const card = document.createElement('section');
    card.id = 'settings-mcp-card';
    card.className = 'settings-card glass-card';

    const title = document.createElement('h4');
    title.className = 'ds-section-title';
    title.dataset.i18n = 'settings.mcpTitle';
    title.textContent = t('settings.mcpTitle');

    const hint = document.createElement('p');
    hint.className = 'settings-hint';
    hint.dataset.i18n = 'settings.mcpHint';
    hint.textContent = t('settings.mcpHint');

    const list = document.createElement('div');
    list.id = 'settings-mcp-list';
    list.className = 'settings-provider-list';

    const form = document.createElement('div');
    form.className = 'settings-provider-key-grid';

    const addInput = (id, labelText, placeholder) => {
        const wrap = document.createElement('label');
        wrap.className = 'settings-field ds-field';
        const lbl = document.createElement('span');
        lbl.className = 'ds-label';
        lbl.textContent = labelText;
        const input = document.createElement('input');
        input.id = id;
        input.type = 'text';
        input.className = 'settings-input';
        input.placeholder = placeholder;
        input.autocomplete = 'off';
        wrap.append(lbl, input);
        form.appendChild(wrap);
        return input;
    };

    const idInput = addInput('settings-mcp-id', 'Server-ID (a-z, 0-9, -)', 'filesystem');
    const nameInput = addInput('settings-mcp-name', 'Anzeigename', 'Lokales Dateisystem');
    const cmdInput = addInput('settings-mcp-cmd', 'Kommando / Binary', 'npx');
    const argsInput = addInput('settings-mcp-args', 'Argumente (leerzeichengetrennt)', '-y @modelcontextprotocol/server-filesystem .');

    const feedback = document.createElement('div');
    feedback.id = 'settings-mcp-feedback';
    feedback.className = 'settings-feedback hidden';

    const actions = document.createElement('div');
    actions.className = 'persona-registry-actions';

    const addBtn = document.createElement('button');
    addBtn.type = 'button';
    addBtn.className = 'cyber-button font-mono settings-btn-primary';
    addBtn.dataset.i18n = 'settings.mcpSave';
    addBtn.textContent = t('settings.mcpSave');
    addBtn.addEventListener('click', async () => {
        addBtn.disabled = true;
        try {
            const parsedArgs = argsInput.value.trim() ? argsInput.value.trim().split(/\s+/) : [];
            const res = await fetch(`${state.API_BASE}/v1/mcp/servers`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    id: idInput.value.trim(),
                    name: nameInput.value.trim(),
                    command: cmdInput.value.trim(),
                    args: parsedArgs,
                    enabled: true,
                }),
            });
            if (!res.ok) throw new Error(await res.text());
            const data = await res.json();
            renderMCPList(data.servers || []);
            feedback.textContent = 'MCP-Server synchronisiert.';
            feedback.className = 'settings-feedback success';
        } catch (err) {
            feedback.textContent = String(err?.message || err);
            feedback.className = 'settings-feedback error';
        } finally {
            addBtn.disabled = false;
        }
    });

    const syncBtn = document.createElement('button');
    syncBtn.type = 'button';
    syncBtn.className = 'cyber-button font-mono';
    syncBtn.dataset.i18n = 'settings.mcpSync';
    syncBtn.textContent = t('settings.mcpSync');
    syncBtn.addEventListener('click', async () => {
        syncBtn.disabled = true;
        try {
            const res = await fetch(`${state.API_BASE}/v1/mcp/servers/sync`, { method: 'POST' });
            if (!res.ok) throw new Error(await res.text());
            const data = await res.json();
            renderMCPList(data.servers || []);
        } catch (err) {
            feedback.textContent = String(err?.message || err);
            feedback.className = 'settings-feedback error';
        } finally {
            syncBtn.disabled = false;
        }
    });

    actions.append(addBtn, syncBtn);
    card.append(title, hint, list, form, feedback, actions);
    layout.appendChild(card);
}

export async function loadMCPServersStatus() {
    try {
        const res = await fetch(`${state.API_BASE}/v1/mcp/servers`);
        if (!res.ok) return;
        const data = await res.json();
        renderMCPList(data.servers || []);
    } catch (_) { /* optional */ }
}

function renderMCPList(servers) {
    const list = document.getElementById('settings-mcp-list');
    if (!list) return;
    list.replaceChildren();
    if (!Array.isArray(servers) || servers.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'ds-empty';
        empty.textContent = 'Keine lokalen MCP-Server konfiguriert.';
        list.appendChild(empty);
        return;
    }
    for (const srv of servers) {
        const row = document.createElement('div');
        row.className = 'persona-registry-item';
        const info = document.createElement('div');
        info.className = 'persona-registry-identity';
        const heading = document.createElement('strong');
        heading.textContent = `${srv.config?.name || srv.config?.id} (${srv.connected ? `${srv.tool_count} Tools` : 'Offline'})`;
        const detail = document.createElement('span');
        detail.textContent = srv.last_error
            ? `Fehler: ${srv.last_error}`
            : `${srv.config?.command || ''} ${(srv.config?.args || []).join(' ')}`.trim();
        info.append(heading, detail);

        const delBtn = document.createElement('button');
        delBtn.type = 'button';
        delBtn.className = 'cyber-button font-mono persona-registry-delete';
        delBtn.textContent = 'ENTFERNEN';
        delBtn.addEventListener('click', async () => {
            const ok = await showConfirmDialog({
                title: 'MCP-Server entfernen',
                message: `Server "${srv.config?.id}" und seine Werkzeuge entfernen?`,
                confirmLabel: 'Entfernen',
                cancelLabel: 'Abbrechen',
                danger: true,
            });
            if (!ok) return;
            const res = await fetch(`${state.API_BASE}/v1/mcp/servers?id=${encodeURIComponent(srv.config?.id || '')}`, { method: 'DELETE' });
            if (res.ok) {
                const payload = await res.json();
                renderMCPList(payload.servers || []);
            }
        });
        row.append(info, delBtn);
        list.appendChild(row);
    }
}
