// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Markdown rendering, HTML sanitising and chat table/callout post-processing.

export function escapeHtml(value) {
    return String(value ?? "")
        .replace(/&/g, "&amp;")
        .replace(/</g, "&lt;")
        .replace(/>/g, "&gt;")
        .replace(/"/g, "&quot;")
        .replace(/'/g, "&#39;");
}

function jsArg(value) {
    return escapeHtml(JSON.stringify(String(value ?? "")));
}

export function sanitizeHtml(html) {
    const doc = new DOMParser().parseFromString(`<div>${html}</div>`, "text/html");
    const allowedTags = new Set(["a", "blockquote", "br", "code", "del", "div", "em", "h1", "h2", "h3", "h4", "h5", "h6", "hr", "li", "ol", "p", "pre", "span", "strong", "table", "tbody", "td", "th", "thead", "tr", "ul"]);
    const allowedAttributes = new Set(["class", "href", "title"]);
    doc.body.querySelectorAll("*").forEach((node) => {
        const tag = node.tagName.toLowerCase();
        if (!allowedTags.has(tag)) {
            node.replaceWith(doc.createTextNode(node.textContent || ""));
            return;
        }
        [...node.attributes].forEach((attr) => {
            const name = attr.name.toLowerCase();
            const value = attr.value.trim().toLowerCase();
            if (!allowedAttributes.has(name) || name.startsWith("on") || value.startsWith("javascript:") || value.startsWith("data:")) {
                node.removeAttribute(attr.name);
            }
        });
        if (tag === "a") {
            const href = node.getAttribute("href");
            if (href && !/^(https?:|mailto:)/i.test(href)) node.removeAttribute("href");
            if (node.hasAttribute("href")) {
                node.setAttribute("target", "_blank");
                node.setAttribute("rel", "noopener noreferrer");
            }
        }
    });
    return doc.body.firstElementChild ? doc.body.firstElementChild.innerHTML : "";
}

function postProcessChatMessage(html) {
    if (!html) return "";
    try {
        const parser = new DOMParser();
        const doc = parser.parseFromString(`<div>${html}</div>`, "text/html");
        const container = doc.body.firstElementChild;
        if (!container) return html;

        // 1. Process list items: distinguish numbered section headers from regular bullet items
        container.querySelectorAll("li").forEach((li) => {
            const txt = li.textContent.trim();
            const firstChild = li.firstElementChild;
            const firstTxt = firstChild ? firstChild.textContent.trim() : "";
            const startsWithNum = /^\d+\.\s/.test(txt) || /^\d+\.\s/.test(firstTxt);
            
            if (startsWithNum) {
                li.classList.add("is-numbered-header");
            } else {
                li.classList.add("chat-bullet-item");
            }
        });

        // 2. Process focus/callout lines (e.g. 📍 FOKUS: DEUTSCHLAND)
        container.querySelectorAll("p, li, strong").forEach((el) => {
            const txt = el.textContent.trim();
            if (txt.includes("FOKUS:") || txt.includes("📍")) {
                el.classList.add("chat-focus-banner");
            }
        });

        // 3. Format tables in chat messages
        container.querySelectorAll("table").forEach((table) => {
            table.classList.add("cyber-table");
        });

        return container.innerHTML;
    } catch (e) {
        return html;
    }
}

export function formatMarkdown(text) {
    if (!text) return "";
    let rawHtml = "";
    if (typeof window.marked !== "undefined") {
        try {
            rawHtml = sanitizeHtml(window.marked.parse(text, { gfm: true }));
        } catch(e) {
            console.error("marked error", e);
            rawHtml = simpleTableFallback(text);
        }
    } else {
        rawHtml = simpleTableFallback(text);
    }
    return postProcessChatMessage(rawHtml);
}
window.formatMarkdown = formatMarkdown;

/**
 * Fallback für Markdown-Tabellen und Grundformatierung, falls marked nicht lädt
 */
function simpleTableFallback(text) {
    // Erstmal HTML-Entities escapen
    let result = text.replace(/&/g,"&amp;").replace(/</g,"&lt;").replace(/>/g,"&gt;");
    
    // Fett- und Kursivschrift umwandeln
    result = result.replace(/\*\*(.*?)\*\*/g, '<strong>$1</strong>');
    result = result.replace(/\*(.*?)\*/g, '<em>$1</em>');

    // Überschriften umwandeln
    result = result.replace(/^### (.*$)/gim, '<h3>$1</h3>');
    result = result.replace(/^## (.*$)/gim, '<h2>$1</h2>');
    result = result.replace(/^# (.*$)/gim, '<h1>$1</h1>');

    // Einfache Markdown-Tabelle erkennen (mindestens 2 Zeilen mit |)
    const lines = result.split("\n");
    let inTable = false;
    let tableLines = [];
    let output = [];
    
    for (let i = 0; i < lines.length; i++) {
        const line = lines[i];
        const trimmed = line.trim();
        
        // Tabellen-Zeile erkennen: enthält | und ist keine reine Trennzeile
        const isTableRow = trimmed.includes("|") && !/^[\s\|:\-]+$/.test(trimmed);
        const isSeparator = trimmed.includes("|") && /^[\s\|:\-]+$/.test(trimmed);
        
        if (isTableRow || isSeparator) {
            if (!inTable) {
                inTable = true;
                tableLines = [];
            }
            // Trennzeile überspringen
            if (!isSeparator) {
                tableLines.push(trimmed);
            }
        } else {
            if (inTable) {
                // Tabelle beenden und rendern
                output.push(renderSimpleTable(tableLines));
                inTable = false;
                tableLines = [];
            }
            output.push(line);
        }
    }
    
    // Offene Tabelle am Ende schließen
    if (inTable) {
        output.push(renderSimpleTable(tableLines));
    }
    
    return output.join("\n").replace(/\n/g, "<br>");
}

function renderSimpleTable(rows) {
    if (rows.length < 2) return rows.join("\n");
    
    let html = '<table class="cyber-table">';
    
    // Erste Zeile = Header
    const headerCells = splitRow(rows[0]);
    html += '<thead><tr>';
    for (const cell of headerCells) {
        html += `<th>${escapeHtml(cell.trim())}</th>`;
    }
    html += '</tr></thead>';
    
    // Rest = Body
    html += '<tbody>';
    for (let i = 1; i < rows.length; i++) {
        const cells = splitRow(rows[i]);
        html += '<tr>';
        for (const cell of cells) {
            html += `<td>${escapeHtml(cell.trim())}</td>`;
        }
        html += '</tr>';
    }
    html += '</tbody></table>';
    
    return html;
}

function splitRow(row) {
    // Entferne führende/schließende Pipe und splitte
    const cleaned = row.replace(/^\||\|$/g, '').trim();
    const cells = [];
    let current = '';
    let inEscape = false;
    
    for (const ch of cleaned) {
        if (ch === '\\' && !inEscape) {
            inEscape = true;
            continue;
        }
        if (ch === '|' && !inEscape) {
            cells.push(current.trim());
            current = '';
            continue;
        }
        if (inEscape) {
            current += '\\';
            inEscape = false;
        }
        current += ch;
    }
    cells.push(current.trim());
    return cells;
}
