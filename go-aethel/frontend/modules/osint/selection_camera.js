// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL - Global Watch camera + intel-detail panel rendering.
// Extracted from selection_and_chat.js to keep that module under the 500-line repository rule.
// Data Configuration fields and the camera popup show only values the layer actually holds.

import { globeContainer } from './state.js';
import { safeExternalURL, appendTextElement } from './projection.js';

export function fillIntelDetailPanel(kind, fields) {
    const empty = document.getElementById('gw-intel-empty');
    const box = document.getElementById('gw-intel-fields');
    if (!box) return;
    if (empty) empty.classList.add('hidden');
    box.classList.remove('hidden');
    const set = (id, v) => {
        const el = document.getElementById(id);
        if (el) el.textContent = v == null || v === '' ? '—' : String(v);
    };
    set('gw-intel-type', kind || fields.type);
    set('gw-intel-lat', fields.lat);
    set('gw-intel-lon', fields.lon);
    set('gw-intel-domain', fields.domain);
    set('gw-intel-source', fields.source);
    set('gw-intel-layer', fields.layer);
    set('gw-intel-id', fields.id);
    set('gw-intel-time', fields.time);
}

export function showCameraDetails(cam, p) {
    if (!globeContainer) return;
    fillIntelDetailPanel('CAMERA', {
        lat: Number(cam.lat).toFixed(4),
        lon: Number(cam.lon).toFixed(4),
        domain: 'PUBLIC',
        source: 'LOCAL CAMERA LAYER',
        layer: 'CAMERA',
        id: cam.name || 'cam',
        time: 'live-ref'
    });
    const panel = document.getElementById('gw-selection-panel');
    if (panel) {
        panel.classList.remove('hidden');
        const layerEl = document.getElementById('gw-selection-layer');
        const titleEl = document.getElementById('gw-selection-title');
        const metaEl = document.getElementById('gw-selection-meta');
        const bodyEl = document.getElementById('gw-selection-body');
        const mediaEl = document.getElementById('gw-selection-media');
        if (layerEl) { layerEl.textContent = 'CAMERA'; layerEl.className = 'gw-selection-layer gw-legend-inf'; }
        if (titleEl) titleEl.textContent = String(cam.name || 'Public camera');
        if (metaEl) metaEl.textContent = `${Number(cam.lat).toFixed(4)}°, ${Number(cam.lon).toFixed(4)}° · PUBLIC VIEWABLE`;
        if (bodyEl) bodyEl.textContent = 'Local camera reference only. No automatic live stream without operator policy.';
        if (mediaEl) { mediaEl.classList.add('has-content'); mediaEl.textContent = 'CAMERA · LOCAL'; }
    }

    const prev = globeContainer.querySelectorAll('.cam-popup');
    prev.forEach(el => el.remove());

    const pop = document.createElement('div');
    pop.className = 'cam-popup glass-card';
    pop.style.cssText = 'position:absolute; z-index:70; min-width:260px; padding:12px; font-size:11px; background:rgba(12,20,35,0.97); border:1px solid rgba(255,240,0,0.5); border-radius:8px; box-shadow:0 0 24px rgba(255,240,0,0.15); color:#fff;';

    const close = document.createElement('button');
    close.textContent = '×';
    close.setAttribute('aria-label', 'Close camera details');
    close.style.cssText = 'position:absolute; top:8px; right:8px; background:none; border:none; color:rgba(255,255,255,0.6); cursor:pointer; font-size:12px; font-family:var(--font-mono); padding:2px 4px; line-height:1;';
    close.addEventListener('click', () => pop.remove());

    const name = appendTextElement(pop, 'strong', `CAMERA: ${String(cam.name || 'Public camera')}`);
    name.style.cssText = 'color:#fff; font-size:12px; display:block; margin-bottom:4px; padding-right:15px;';

    const coordinateText = appendTextElement(pop, 'div', `${Number(cam.lat).toFixed(4)}, ${Number(cam.lon).toFixed(4)}`);
    coordinateText.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); margin-bottom:6px;';

    const policyText = appendTextElement(pop, 'div', 'PUBLIC VIEWABLE LOCATION · toggleable layer');
    policyText.style.cssText = 'font-size:9px; color:rgba(255,255,255,0.7); margin-bottom:8px;';

    const actions = document.createElement('div');
    actions.style.cssText = 'margin-top:6px; display:flex; gap:6px; align-items:center;';

    const previewBtn = document.createElement('button');
    previewBtn.className = 'cyber-button';
    previewBtn.style.cssText = 'font-size:9px; padding:3px 6px; width:auto; border-color:#ff0; color:#ff0;';
    const storedStream = safeExternalURL(cam.stream);
    if (storedStream) {
        previewBtn.id = 'cam-live-btn';
        previewBtn.textContent = 'TRY LIVE PREVIEW';
    } else {
        previewBtn.textContent = 'NO VERIFIED STREAM';
        previewBtn.disabled = true;
        previewBtn.style.opacity = '0.5';
    }

    const dismiss = document.createElement('button');
    dismiss.className = 'cyber-button';
    dismiss.textContent = 'CLOSE';
    dismiss.style.cssText = 'font-size:9px; padding:3px 6px; width:auto; background:rgba(255,255,255,.05); border-color:rgba(255,255,255,.2); color:#fff;';
    dismiss.addEventListener('click', () => pop.remove());

    actions.append(previewBtn, dismiss);

    const previewBox = document.createElement('div');
    previewBox.id = 'cam-preview';
    previewBox.style.cssText = 'margin-top:8px; font-size:9px; max-width:100%;';

    const svgPreview = document.createElement('div');
    svgPreview.style.cssText = 'margin-top:8px; border:1px solid #444; background:#112; height:48px; position:relative; font-size:9px; color:#ff0; overflow:hidden; border-radius:4px;';
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('width', '100%'); svg.setAttribute('height', '48'); svg.classList.add('vgt-inline-5a5a123c');
    const rect = document.createElementNS(svg.namespaceURI, 'rect'); rect.setAttribute('width', '100%'); rect.setAttribute('height', '100%'); rect.setAttribute('fill', '#112');
    const marker = document.createElementNS(svg.namespaceURI, 'circle'); marker.setAttribute('cx', '50%'); marker.setAttribute('cy', '50%'); marker.setAttribute('r', '6'); marker.setAttribute('fill', '#334'); marker.setAttribute('stroke', '#ff0');
    const label = document.createElementNS(svg.namespaceURI, 'text'); label.setAttribute('x', '50%'); label.setAttribute('y', '38'); label.setAttribute('font-size', '8'); label.setAttribute('fill', '#ff0'); label.setAttribute('text-anchor', 'middle'); label.textContent = 'PUBLIC CAM';
    const coordinates = document.createElement('div'); coordinates.className = 'vgt-inline-d4a17506'; coordinates.textContent = `${Number(cam.lat).toFixed(1)}, ${Number(cam.lon).toFixed(1)}`;
    const indicator = document.createElement('div'); indicator.className = 'vgt-inline-f4bd64bf';
    svg.append(rect, marker, label); svgPreview.append(svg, coordinates, indicator);

    pop.append(close, name, coordinateText, policyText, actions, previewBox, svgPreview);

    pop.style.left = (p.x + 8) + 'px';
    pop.style.top = (p.y - 55) + 'px';
    const attach = globeContainer.querySelector('div[style*="position:relative"]') || globeContainer;
    attach.appendChild(pop);

    const liveBtn = pop.querySelector('#cam-live-btn');
    const safeStream = safeExternalURL(cam.stream);
    if (liveBtn && safeStream) {
        liveBtn.onclick = () => {
            const prevBox = pop.querySelector('#cam-preview');
            if (prevBox) {
                prevBox.replaceChildren();
                const image = document.createElement('img');
                image.src = safeStream.toString();
                image.alt = 'Public camera preview';
                image.referrerPolicy = 'no-referrer';
                image.style.cssText = 'max-width:100%; max-height:120px; border:1px solid #333;';
                image.addEventListener('error', () => {
                    const failure = document.createElement('span');
                    failure.style.color = '#f44';
                    failure.textContent = 'Preview failed (CORS / unsupported image / policy).';
                    prevBox.replaceChildren(failure);
                });
                prevBox.appendChild(image);
            }
        };
    }

    setTimeout(() => { if (pop && pop.parentNode) pop.parentNode.removeChild(pop); }, 45000);
}
