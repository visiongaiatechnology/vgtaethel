// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/writer_editor.js
// Purpose: Writer editor surface — formatting toolbar, title/save bar, editable canvas and reading metrics

/**
 * Build the Writer toolbar (WYSIWYG formatting, Send to, export).
 * The toolbar owns its DOM only; the actions are supplied by the Writer entry so a click
 * runs against the state of the currently rendered Writer, not a copy of it.
 * @param {{ onSendTo: () => void, onExport: (format: 'md' | 'html') => void }} handlers
 * @returns {HTMLDivElement}
 */
export function buildWriterToolbar({ onSendTo, onExport }) {
    // 1. Toolbar (WYSIWYG formatting, templates, export, Send to)
    const toolbar = document.createElement('div');
    toolbar.className = 'sphere-writer-toolbar';
    toolbar.style.cssText = 'display:flex; flex-wrap:wrap; gap:4px; align-items:center; background:rgba(0,0,0,0.3); padding:6px 8px; border-radius:6px; border:1px solid rgba(0,240,255,0.15);';

    const tools = [
        { label: 'B', title: 'Fett (Ctrl+B)', cmd: 'bold', isBold: true },
        { label: 'I', title: 'Kursiv (Ctrl+I)', cmd: 'italic', isItalic: true },
        { label: 'U', title: 'Unterstreichen (Ctrl+U)', cmd: 'underline', isUnderline: true },
        { label: 'Tx', title: 'Formatierung entfernen', cmd: 'removeFormat' },
        { sep: true },
        { label: 'H1', title: 'Überschrift 1', cmd: 'formatBlock', val: 'h1' },
        { label: 'H2', title: 'Überschrift 2', cmd: 'formatBlock', val: 'h2' },
        { label: 'H3', title: 'Überschrift 3', cmd: 'formatBlock', val: 'h3' },
        { label: 'P', title: 'Fließtext', cmd: 'formatBlock', val: 'p' },
        { label: '❝ Zitat', title: 'Zitatblock', cmd: 'formatBlock', val: 'blockquote' },
        { label: '―', title: 'Trennlinie einfügen', cmd: 'insertHorizontalRule' },
        { sep: true },
        { label: '• Liste', title: 'Aufzählung', cmd: 'insertUnorderedList' },
        { label: '1. Liste', title: 'Nummerierung', cmd: 'insertOrderedList' },
        { sep: true },
        { label: '≡ Links', title: 'Linksbündig', cmd: 'justifyLeft' },
        { label: '≡ Mitte', title: 'Zentriert', cmd: 'justifyCenter' },
        { label: '≡ Rechts', title: 'Rechtsbündig', cmd: 'justifyRight' }
    ];

    tools.forEach(t => {
        if (t.sep) {
            const sepEl = document.createElement('span');
            sepEl.style.cssText = 'width:1px; height:14px; background:rgba(255,255,255,0.1); margin:0 2px;';
            toolbar.appendChild(sepEl);
            return;
        }
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'toolbar-btn';
        btn.title = t.title;
        btn.style.cssText = 'background:none; border:1px solid transparent; color:#fff; font-size:11px; padding:2px 6px; border-radius:4px; cursor:pointer;';
        if (t.isBold) btn.style.fontWeight = 'bold';
        if (t.isItalic) btn.style.fontStyle = 'italic';
        if (t.isUnderline) btn.style.textDecoration = 'underline';
        btn.textContent = t.label;

        btn.addEventListener('click', (e) => {
            e.preventDefault();
            const editor = document.getElementById('sphere-editor-area');
            if (editor) {
                editor.focus();
                document.execCommand(t.cmd, false, t.val || null);
            }
        });
        toolbar.appendChild(btn);
    });

    // Send To Button & Export Dropdown
    const rightActions = document.createElement('div');
    rightActions.style.cssText = 'margin-left:auto; display:flex; gap:4px; align-items:center;';

    const btnSendTo = document.createElement('button');
    btnSendTo.type = 'button';
    btnSendTo.className = 'cyber-button';
    btnSendTo.style.cssText = 'font-size:9px; padding:3px 8px; background:rgba(0,240,255,0.12); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer; width:auto;';
    btnSendTo.textContent = '➔ SEND TO...';
    btnSendTo.addEventListener('click', () => { onSendTo(); });

    const btnExportMD = document.createElement('button');
    btnExportMD.type = 'button';
    btnExportMD.className = 'toolbar-btn';
    btnExportMD.style.cssText = 'font-size:10px; padding:2px 6px; background:rgba(255,255,255,0.05); border:1px solid rgba(255,255,255,0.1); color:#fff; border-radius:4px; cursor:pointer;';
    btnExportMD.textContent = '↓ MD';
    btnExportMD.title = 'Als Markdown exportieren';
    btnExportMD.addEventListener('click', () => { onExport('md'); });

    const btnExportHTML = document.createElement('button');
    btnExportHTML.type = 'button';
    btnExportHTML.className = 'toolbar-btn';
    btnExportHTML.style.cssText = 'font-size:10px; padding:2px 6px; background:rgba(255,255,255,0.05); border:1px solid rgba(255,255,255,0.1); color:#fff; border-radius:4px; cursor:pointer;';
    btnExportHTML.textContent = '↓ HTML';
    btnExportHTML.title = 'Als HTML exportieren';
    btnExportHTML.addEventListener('click', () => { onExport('html'); });

    rightActions.append(btnSendTo, btnExportMD, btnExportHTML);
    toolbar.appendChild(rightActions);

    return toolbar;
}

/**
 * Build the document title input and the save-state indicator.
 * @returns {{ titleBar: HTMLDivElement, titleInput: HTMLInputElement, saveStatus: HTMLSpanElement }}
 */
export function buildWriterTitleBar() {
    const titleBar = document.createElement('div');
    titleBar.style.cssText = 'display:flex; justify-content:space-between; align-items:center; gap:8px; padding:2px 2px 0;';

    const titleInput = document.createElement('input');
    titleInput.id = 'sphere-writer-title';
    titleInput.type = 'text';
    titleInput.value = '';
    titleInput.maxLength = 120;
    titleInput.placeholder = 'Dokumenttitel eingeben…';
    titleInput.style.cssText = 'flex:1; background:rgba(4,10,22,0.55); border:1px solid rgba(110,225,255,0.16); border-radius:6px; color:#f4fbff; padding:7px 12px; font-size:14px; font-weight:700; font-family:var(--font-sans); outline:none;';

    const saveStatus = document.createElement('span');
    saveStatus.id = 'sphere-writer-save-state';
    saveStatus.style.cssText = 'font-size:10px; color:var(--vgt-cyan); letter-spacing:0.06em; white-space:nowrap;';
    saveStatus.textContent = 'BEREIT';

    const inspectorBtn = document.createElement('button');
    inspectorBtn.type = 'button';
    inspectorBtn.id = 'sphere-writer-inspector-toggle';
    inspectorBtn.className = 'toolbar-btn';
    inspectorBtn.title = 'Belege, Verknüpfungen & Dateianhänge ein-/ausblenden';
    inspectorBtn.style.cssText = 'font-size:10px; padding:5px 10px; background:rgba(0,240,255,0.08); border:1px solid rgba(0,240,255,0.28); color:var(--vgt-cyan); border-radius:6px; cursor:pointer; font-family:var(--font-mono); white-space:nowrap;';
    inspectorBtn.textContent = '📎 ANHÄNGE & BELEGE';

    titleBar.append(titleInput, saveStatus, inspectorBtn);

    return { titleBar, titleInput, saveStatus, inspectorBtn };
}

/**
 * Build the main editable Word-style document sheet.
 * @returns {HTMLDivElement}
 */
export function buildWriterEditorArea() {
    const editorArea = document.createElement('div');
    editorArea.id = 'sphere-editor-area';
    editorArea.className = 'sphere-window-body sphere-editor-body sphere-writer-page';
    editorArea.contentEditable = 'true';
    editorArea.setAttribute('placeholder', 'Beginne mit dem Schreiben oder weise Aethel an, ein Dokument zu entwerfen…');
    editorArea.style.cssText = 'width:100%; max-width:780px; min-height:100%; margin:0 auto; padding:28px 36px; background:linear-gradient(180deg, rgba(10,18,34,0.92), rgba(6,11,22,0.96)); border:1px solid rgba(110,225,255,0.14); border-radius:10px; box-shadow:0 16px 42px rgba(0,0,0,0.42); font-family:var(--font-sans); font-size:14px; line-height:1.7; color:#edf6ff; outline:none;';

    return editorArea;
}

/**
 * Build the status bar and the metric updater that reads the editor's text.
 * @param {HTMLElement} editorArea
 * @returns {{ statusbar: HTMLElement, updateMetrics: () => void }}
 */
export function buildWriterStatusBar(editorArea) {
    // 5. Status Bar Metrics
    const statusbar = document.createElement('footer');
    statusbar.className = 'sphere-writer-statusbar font-mono';
    statusbar.style.cssText = 'display:flex; justify-content:space-between; align-items:center; padding:4px 8px; font-size:10px; color:var(--vgt-text-dim); border-top:1px solid rgba(255,255,255,0.05);';

    const wordCount = document.createElement('span');
    wordCount.id = 'sphere-writer-word-count';
    wordCount.textContent = '0 WÖRTER';

    const charCount = document.createElement('span');
    charCount.id = 'sphere-writer-char-count';
    charCount.textContent = '0 ZEICHEN';

    const readTime = document.createElement('span');
    readTime.id = 'sphere-writer-read-time';
    readTime.textContent = '0 MIN LESEZEIT';

    const syncLabel = document.createElement('span');
    syncLabel.style.color = 'var(--vgt-cyan)';
    syncLabel.textContent = 'AETHEL LIVE-SYNC ●';

    statusbar.append(wordCount, charCount, readTime, syncLabel);

    function updateMetrics() {
        const text = (editorArea.textContent || '').trim();
        const words = text ? text.split(/\s+/u).filter(Boolean).length : 0;
        const chars = Array.from(text).length;
        const minutes = words ? Math.max(1, Math.ceil(words / 220)) : 0;
        wordCount.textContent = `${words.toLocaleString()} WÖRTER`;
        charCount.textContent = `${chars.toLocaleString()} ZEICHEN`;
        readTime.textContent = `${minutes} MIN LESEZEIT`;
    }

    return { statusbar, updateMetrics };
}
