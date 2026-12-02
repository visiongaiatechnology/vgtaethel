// Split from frontend/modules/chat.js (mechanical move; behaviour unchanged).
// Inline market widgets and embedded market tool-call detection.
import { state } from './state.js';

export function renderChatMarketWidget(msgId, jsonResult) {
    const msgElement = document.getElementById(msgId);
    if (!msgElement) return;
    try {
        const quotes = typeof jsonResult === 'string' ? JSON.parse(jsonResult) : jsonResult;
        if (!Array.isArray(quotes) || quotes.length === 0) return;

        const widget = document.createElement('div');
        widget.className = 'chat-market-widget glass-card';
        widget.style.cssText = 'margin-top:12px; padding:14px; border:1px solid rgba(255,123,0,0.3); border-radius:12px; background:linear-gradient(145deg, rgba(255,123,0,0.08), rgba(6,10,22,0.95)); font-family:var(--font-mono);';

        const header = document.createElement('div');
        header.style.cssText = 'display:flex; justify-content:space-between; align-items:center; margin-bottom:10px; border-bottom:1px solid rgba(255,255,255,0.06); padding-bottom:8px;';
        
        const title = document.createElement('span');
        title.style.cssText = 'font-size:11px; color:var(--vgt-orange); font-weight:800; letter-spacing:0.1em; display:flex; align-items:center; gap:6px;';
        title.innerHTML = `📊 MARKTDATEN // ECHTZEIT KURSE`;

        const openBtn = document.createElement('button');
        openBtn.className = 'cyber-button';
        openBtn.style.cssText = 'font-size:9px; padding:4px 10px; background:rgba(255,123,0,0.15); border:1px solid var(--vgt-orange); color:var(--vgt-orange); cursor:pointer; width:auto;';
        openBtn.textContent = '↗ SPHERE MÄRKTE-MODUL ÖFFNEN';
        openBtn.addEventListener('click', () => {
            document.getElementById('nav-btn-sphere')?.click();
            if (window.openSphereApp) window.openSphereApp('market');
        });

        header.append(title, openBtn);
        widget.appendChild(header);

        const grid = document.createElement('div');
        grid.style.cssText = 'display:grid; grid-template-columns:repeat(auto-fill, minmax(140px, 1fr)); gap:8px;';

        for (const q of quotes) {
            const card = document.createElement('div');
            const isUp = Number(q.change_24h_percent) >= 0;
            card.style.cssText = `background:rgba(0,0,0,0.4); border:1px solid ${isUp ? 'rgba(57,255,20,0.25)' : 'rgba(255,0,79,0.25)'}; border-radius:8px; padding:8px 10px; display:flex; flex-direction:column; gap:2px;`;

            const symRow = document.createElement('div');
            symRow.style.cssText = 'display:flex; justify-content:space-between; align-items:center;';
            const sym = document.createElement('strong');
            sym.style.cssText = 'font-size:11px; color:#fff;';
            sym.textContent = q.symbol;

            const cat = document.createElement('span');
            cat.style.cssText = 'font-size:8px; color:var(--vgt-cyan);';
            cat.textContent = (q.category || '').toUpperCase();
            symRow.append(sym, cat);

            const name = document.createElement('small');
            name.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); overflow:hidden; text-overflow:ellipsis; white-space:nowrap;';
            name.textContent = q.name;

            const pVal = Number(q.price);
            const currSym = q.currency === 'EUR' ? '€' : (q.currency === 'JPY' ? '¥' : '$');
            const formattedPrice = pVal < 5 ? pVal.toFixed(4) : pVal.toLocaleString('de-DE', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
            const price = document.createElement('b');
            price.style.cssText = 'font-size:13px; color:#fff; margin-top:2px;';
            price.textContent = `${currSym}${formattedPrice}`;

            const delta = Number(q.change_24h_percent || 0);
            const change = document.createElement('span');
            change.style.cssText = `font-size:9px; font-weight:bold; color:${isUp ? 'var(--vgt-green)' : 'var(--vgt-red)'};`;
            change.textContent = `${delta >= 0 ? '+' : ''}${delta.toFixed(2)}% / 24H`;

            card.append(symRow, name, price, change);
            grid.appendChild(card);
        }

        widget.appendChild(grid);
        msgElement.querySelector('.msg-body')?.appendChild(widget);
    } catch(e) {
        console.warn('Market widget render failed', e);
    }
}

export async function detectAndExecuteEmbeddedToolCalls(content, msgId) {
    if (!content || typeof content !== 'string') return;
    
    // Look for JSON code blocks or inline JSON containing tool call structures like sphere_market_overview or market_lookup
    const jsonMatches = content.match(/\[\s*\{\s*"name"\s*:\s*"(?:sphere_market_overview|market_lookup)"[\s\S]*?\}\s*\]/gi)
        || content.match(/\{\s*"name"\s*:\s*"(?:sphere_market_overview|market_lookup)"[\s\S]*?\}/gi);

    if (!jsonMatches) return;

    for (const matchStr of jsonMatches) {
        try {
            const parsed = JSON.parse(matchStr);
            const callObj = Array.isArray(parsed) ? parsed[0] : parsed;
            if (callObj && (callObj.name === 'sphere_market_overview' || callObj.name === 'market_lookup')) {
                const toolName = callObj.name;
                const toolArgs = callObj.arguments || callObj.args || {};
                
                // Execute tool via backend API
                const res = await fetch(`${state.API_BASE}/v1/tools/execute`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ name: toolName, args: toolArgs })
                });
                const data = await res.json();
                if (data.status === 'success') {
                    window.dispatchEvent(new CustomEvent('aethel:sphere-market', { detail: { symbols: toolArgs.symbols || toolArgs.assets || [] } }));
                    renderChatMarketWidget(msgId, data.result);
                }
            }
        } catch(e) {
            console.warn('Failed to parse embedded tool call', e);
        }
    }
}
