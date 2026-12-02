// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — telemetry charts. Series come only from real source fetches;
// an empty series renders an explicit no-data message, never a zero baseline.
import { el, fieldInfo, fieldStateLabel } from './space_dashboard_shared.js';

let activeChart = 'xray';
let chartResizeObserver = null;
let chartRedrawFrame = 0;

const CHART_KINDS = Object.freeze([
    { id: 'xray', label: 'X-Ray', field: 'xray_flux' },
    { id: 'mag', label: 'Mag Bz', field: 'bz_vector_nt' },
    { id: 'proton', label: 'Proton', field: 'proton_flux_10mev' },
    { id: 'wind', label: 'Wind', field: 'solar_wind_speed_km_s' },
    { id: 'kp', label: 'Kp', field: 'kp_index' },
    { id: 'dst', label: 'Dst', field: 'dst_index_nt' }
]);

export function buildCharts(data) {
    const card = el('section', 'space-panel accent-cyan space-chart-panel');
    const head = el('header', 'space-panel-head row');
    head.appendChild(el('span', '', 'TELEMETRIE GRAPHEN'));
    const tabs = el('div', 'space-chart-tabs');
    for (const kind of CHART_KINDS) {
        const button = el('button', 'space-mini-btn' + (activeChart === kind.id ? ' is-active' : ''), kind.label);
        button.type = 'button';
        button.addEventListener('click', () => {
            activeChart = kind.id;
            tabs.querySelectorAll('.space-mini-btn').forEach(candidate => candidate.classList.remove('is-active'));
            button.classList.add('is-active');
            drawActiveChart(data);
        });
        tabs.appendChild(button);
    }
    head.appendChild(tabs);

    const canvas = document.createElement('canvas');
    canvas.id = 'space-telemetry-chart';
    canvas.className = 'space-chart-canvas';
    const wrap = el('div', 'space-chart-wrap');
    const tooltip = el('div', 'space-chart-tooltip');
    tooltip.hidden = true;
    tooltip.id = 'space-chart-tooltip';
    wrap.append(canvas, tooltip);
    bindChartInteractions(canvas, tooltip, data);
    card.append(head, wrap);

    // Canvas dimensions follow the rendered panel and device pixel ratio.
    queueMicrotask(() => installChartResizeObserver(data));
    return card;
}

export function seriesForChart(data, kind) {
    switch (kind) {
        case 'xray': return data.series_xray || [];
        case 'mag': return data.series_mag_bz || [];
        case 'proton': return data.series_proton || [];
        case 'wind': return data.series_wind || [];
        case 'kp': return data.series_kp || [];
        case 'dst': return data.series_dst || [];
        default: return [];
    }
}

function chartDescriptor(kind) {
    const descriptors = {
        xray: { label: 'X-RAY FLUX', unit: 'log₁₀ W/m²', color: '#ff7b00', decimals: 2 },
        mag: { label: 'IMF Bz', unit: 'nT', color: '#a78bfa', decimals: 1 },
        proton: { label: 'PROTON ≥10 MeV', unit: 'pfu', color: '#34d399', decimals: 2 },
        wind: { label: 'SOLAR WIND', unit: 'km/s', color: '#00f0ff', decimals: 0 },
        kp: { label: 'PLANETARY Kp', unit: 'Index / 9', color: '#f8cf4d', decimals: 2 },
        dst: { label: 'DST', unit: 'nT', color: '#f472b6', decimals: 0 }
    };
    return descriptors[kind] || descriptors.xray;
}

function chartKind(kind) {
    return CHART_KINDS.find(entry => entry.id === kind) || CHART_KINDS[0];
}

function chartGeometry(canvas) {
    const rect = canvas.getBoundingClientRect();
    const width = Math.max(320, Math.round(rect.width || 640));
    const height = Math.max(220, Math.round(rect.height || 260));
    const ratio = Math.min(2, Math.max(1, window.devicePixelRatio || 1));
    if (canvas.width !== width * ratio || canvas.height !== height * ratio) {
        canvas.width = width * ratio;
        canvas.height = height * ratio;
    }
    const context = canvas.getContext('2d');
    context.setTransform(ratio, 0, 0, ratio, 0, 0);
    return { ctx: context, w: width, h: height };
}

export function drawActiveChart(data, hoveredIndex = -1) {
    const canvas = document.getElementById('space-telemetry-chart');
    if (!canvas) return;
    const series = seriesForChart(data, activeChart).filter(point => Number.isFinite(Number(point?.v)));
    const { ctx, w, h } = chartGeometry(canvas);
    const descriptor = chartDescriptor(activeChart);
    ctx.clearRect(0, 0, w, h);
    ctx.fillStyle = 'rgba(0,0,0,0.35)';
    ctx.fillRect(0, 0, w, h);

    if (!series.length) {
        const info = fieldInfo(data, chartKind(activeChart).field);
        ctx.fillStyle = 'rgba(160,180,200,0.7)';
        ctx.font = '12px monospace';
        ctx.fillText(`Keine Messreihe: ${fieldStateLabel(info.state)} — ${descriptor.label}`, 16, h / 2);
        ctx.fillText('Aethel zeigt hier keine geschätzte Kurve.', 16, h / 2 + 20);
        return;
    }

    const values = series.map(point => Number(point.v));
    let min = Math.min(...values);
    let max = Math.max(...values);
    if (min === max) {
        min -= 1;
        max += 1;
    }
    const pad = { left: 48, right: 18, top: 28, bottom: 30 };
    const plotWidth = w - pad.left - pad.right;
    const plotHeight = h - pad.top - pad.bottom;
    ctx.strokeStyle = 'rgba(255,255,255,0.06)';
    ctx.lineWidth = 1;
    ctx.font = '10px monospace';
    for (let i = 0; i <= 4; i += 1) {
        const y = pad.top + (plotHeight * i) / 4;
        ctx.beginPath();
        ctx.moveTo(pad.left, y);
        ctx.lineTo(w - pad.right, y);
        ctx.stroke();
        ctx.fillStyle = 'rgba(200,220,240,0.68)';
        ctx.fillText((max - ((max - min) * i) / 4).toFixed(descriptor.decimals), 6, y + 3);
    }

    ctx.strokeStyle = descriptor.color;
    ctx.lineWidth = 2;
    ctx.beginPath();
    series.forEach((point, index) => {
        const x = pad.left + (index / Math.max(1, series.length - 1)) * plotWidth;
        const y = pad.top + (1 - (Number(point.v) - min) / (max - min)) * plotHeight;
        if (index === 0) ctx.moveTo(x, y);
        else ctx.lineTo(x, y);
    });
    ctx.stroke();
    ctx.lineTo(pad.left + plotWidth, pad.top + plotHeight);
    ctx.lineTo(pad.left, pad.top + plotHeight);
    ctx.closePath();
    ctx.fillStyle = descriptor.color + '22';
    ctx.fill();

    ctx.fillStyle = 'rgba(200,220,240,0.8)';
    ctx.fillText(`${descriptor.label} · n=${series.length} · ${descriptor.unit}`, pad.left, 15);
    const start = formatChartTime(series[0]?.t);
    const end = formatChartTime(series[series.length - 1]?.t);
    ctx.fillText(start, pad.left, h - 8);
    ctx.fillText(end, w - pad.right - ctx.measureText(end).width, h - 8);

    if (hoveredIndex >= 0 && hoveredIndex < series.length) {
        const point = series[hoveredIndex];
        const x = pad.left + (hoveredIndex / Math.max(1, series.length - 1)) * plotWidth;
        const y = pad.top + (1 - (Number(point.v) - min) / (max - min)) * plotHeight;
        ctx.save();
        ctx.strokeStyle = 'rgba(255,255,255,0.38)';
        ctx.setLineDash([3, 3]);
        ctx.beginPath();
        ctx.moveTo(x, pad.top);
        ctx.lineTo(x, pad.top + plotHeight);
        ctx.stroke();
        ctx.setLineDash([]);
        ctx.fillStyle = descriptor.color;
        ctx.beginPath();
        ctx.arc(x, y, 4.5, 0, Math.PI * 2);
        ctx.fill();
        ctx.restore();
    }
    canvas._aethelChart = { series, descriptor, geometry: { ...pad, plotW: plotWidth, plotH: plotHeight } };
}

export function formatChartTime(rawTime) {
    const parsed = new Date(rawTime);
    if (Number.isNaN(parsed.getTime())) return String(rawTime || '—').slice(0, 18);
    return parsed.toLocaleString([], { hour: '2-digit', minute: '2-digit', day: '2-digit', month: '2-digit' });
}

export function bindChartInteractions(canvas, tooltip, data) {
    canvas.addEventListener('mousemove', event => {
        const meta = canvas._aethelChart;
        if (!meta?.series?.length) return;
        const rect = canvas.getBoundingClientRect();
        const localX = event.clientX - rect.left;
        const index = Math.max(0, Math.min(
            meta.series.length - 1,
            Math.round(((localX - meta.geometry.left) / meta.geometry.plotW) * Math.max(1, meta.series.length - 1))
        ));
        const point = meta.series[index];
        drawActiveChart(data, index);
        tooltip.hidden = false;
        tooltip.textContent = `${meta.descriptor.label}: ${Number(point.v).toFixed(meta.descriptor.decimals)} ${meta.descriptor.unit} · ${formatChartTime(point.t)}`;
        tooltip.style.left = `${Math.max(8, Math.min(rect.width - 270, localX + 12))}px`;
        tooltip.style.top = `${Math.max(8, event.clientY - rect.top + 12)}px`;
    });
    canvas.addEventListener('mouseleave', () => {
        tooltip.hidden = true;
        drawActiveChart(data);
    });
}

export function installChartResizeObserver(data) {
    const canvas = document.getElementById('space-telemetry-chart');
    if (!canvas) return;
    if (chartResizeObserver) chartResizeObserver.disconnect();
    chartResizeObserver = new ResizeObserver(() => {
        cancelAnimationFrame(chartRedrawFrame);
        chartRedrawFrame = requestAnimationFrame(() => drawActiveChart(data));
    });
    chartResizeObserver.observe(canvas.parentElement);
    drawActiveChart(data);
}
