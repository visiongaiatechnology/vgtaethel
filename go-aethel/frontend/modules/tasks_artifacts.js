// Run Center artifact list and snapshot restore, moved verbatim from ./tasks.js
// (repository 500-line rule). tasks.js stays the public entry and keeps the same
// export surface (fetchArtifacts is re-exported below).
import { state } from './state.js';
export async function fetchArtifacts() {
    const container = document.getElementById('artifacts-list-container');
    if (!container) return;
    try {
        const payload = await api.getArtifacts();
        const artifacts = Array.isArray(payload.artifacts) ? payload.artifacts : [];
        container.replaceChildren();
        if (artifacts.length === 0) {
            const empty = document.createElement('div');
            empty.className = 'run-center-empty';
            empty.textContent = 'Keine Datei-Snapshots (Artefakte) vorhanden.';
            container.appendChild(empty);
            return;
        }
        for (const art of artifacts) {
            const card = document.createElement('div');
            card.className = 'artifact-card';

            const info = document.createElement('div');
            info.className = 'artifact-info';
            
            const fileTitle = document.createElement('strong');
            fileTitle.textContent = art.path.split(/[/\\]/).pop() || art.path;
            fileTitle.className = 'artifact-title';
            
            const filePath = document.createElement('span');
            filePath.textContent = art.path;
            filePath.className = 'artifact-path';
            
            const meta = document.createElement('span');
            meta.className = 'artifact-meta';
            const dateStr = art.created_at ? new Date(art.created_at).toLocaleString() : '—';
            meta.textContent = `${art.size_bytes} Bytes · ${dateStr} · ID: ${art.id}`;

            info.append(fileTitle, filePath, meta);

            const btnRestore = document.createElement('button');
            btnRestore.type = 'button';
            btnRestore.className = 'cyber-button font-mono artifact-restore-button';
            btnRestore.textContent = 'UNDO';
            btnRestore.addEventListener('click', async () => {
                btnRestore.disabled = true;
                const confirm = window.confirm(`Datei '${fileTitle.textContent}' wirklich auf den Snapshot vom ${dateStr} zurücksetzen?`);
                if (!confirm) {
                    btnRestore.disabled = false;
                    return;
                }
                try {
                    const res = await fetch(`${state.API_BASE}/v1/tools/execute`, {
                        method: 'POST',
                        headers: { 'Content-Type': 'application/json' },
                        body: JSON.stringify({
                            name: "fs_restore_snapshot",
                            args: { snapshot_id: art.id }
                        })
                    });
                    if (!res.ok) throw new Error(await res.text());
                    const resData = await res.json();
                    if (resData.status === "success") {
                        window.showAethelToast?.('Datei erfolgreich auf Snapshot zurückgesetzt.', 'success');
                        await fetchArtifacts();
                    } else {
                        throw new Error(resData.error || 'Fehler beim Zurücksetzen.');
                    }
                } catch (e) {
                    window.showAethelToast?.(`Undo fehlgeschlagen: ${e.message}`, 'error');
                } finally {
                    btnRestore.disabled = false;
                }
            });

            card.append(info, btnRestore);
            container.appendChild(card);
        }
    } catch (e) {
        console.error('Failed to fetch artifacts', e);
    }
}

