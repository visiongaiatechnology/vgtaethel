// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/dashboard_live.js
// Purpose: Server-sent-events channel for the dashboard with bounded exponential backoff.
//
// EventSource reconnects on its own, but it does so with a fixed, browser-chosen delay and no
// ceiling on how long it keeps retrying. This controller owns the lifecycle instead: it closes
// a failed stream, retries with capped exponential backoff plus jitter, and after a bounded
// number of failures declares the stream unreachable so the dashboard can fall back to the
// existing polling path. While polling, a slow probe still tries to recover the stream.
//
// No secrets or user data are involved: the stream is same-origin and carries kernel sequence
// numbers only. Event payloads are still parsed defensively because they cross a process boundary.

export const STREAM_BACKOFF_BASE_MS = 1000;
export const STREAM_BACKOFF_MAX_MS = 30000;
export const STREAM_MAX_ATTEMPTS = 5;
export const STREAM_RECOVERY_PROBE_MS = 60000;

function eventSourceSupported() {
    return typeof window !== 'undefined' && typeof window.EventSource === 'function';
}

/**
 * @param {object} options
 * @param {string} options.apiBase
 * @param {string} options.streamPath
 * @param {() => number} options.getCursor
 * @param {(seq:number) => void} options.onEvent
 * @param {(mode:string, note:string) => void} options.onStatus
 */
export function createDashboardLiveStream(options) {
    const { apiBase, streamPath, getCursor, onEvent, onStatus } = options;
    let source = null;
    let retryTimer = null;
    let probeTimer = null;
    let attempts = 0;
    let stopped = false;
    let fallbackActive = false;
    let generation = 0;

    function clearRetryTimer() {
        if (retryTimer) {
            clearTimeout(retryTimer);
            retryTimer = null;
        }
    }

    function closeSource() {
        if (!source) return;
        const current = source;
        source = null;
        current.close();
    }

    function stop() {
        stopped = true;
        generation += 1;
        clearRetryTimer();
        if (probeTimer) {
            clearTimeout(probeTimer);
            probeTimer = null;
        }
        closeSource();
    }

    function scheduleRetry(note, delay) {
        if (stopped) return;
        clearRetryTimer();
        onStatus(fallbackActive ? 'polling' : 'reconnect', note);
        retryTimer = setTimeout(() => {
            retryTimer = null;
            connect();
        }, delay);
    }

    function enterFallback() {
        fallbackActive = true;
        if (probeTimer) clearTimeout(probeTimer);
        onStatus('polling', 'Kernel-Stream nicht erreichbar – Polling-Fallback aktiv, neue SSE-Probe in 60 s.');
        probeTimer = setTimeout(() => {
            probeTimer = null;
            if (stopped) return;
            fallbackActive = false;
            attempts = 0;
            connect();
        }, STREAM_RECOVERY_PROBE_MS);
    }

    function handleStreamError() {
        closeSource();
        attempts += 1;
        if (attempts >= STREAM_MAX_ATTEMPTS) {
            enterFallback();
            return;
        }
        const delay = Math.min(STREAM_BACKOFF_MAX_MS, STREAM_BACKOFF_BASE_MS * Math.pow(2, attempts - 1));
        const jitter = Math.floor(Math.random() * 250);
        onStatus('reconnect', `Stream unterbrochen – Versuch ${attempts}/${STREAM_MAX_ATTEMPTS} in ${Math.round((delay + jitter) / 1000)} s.`);
        scheduleRetry(`Stream unterbrochen – Versuch ${attempts}/${STREAM_MAX_ATTEMPTS}.`, delay + jitter);
    }

    function connect() {
        if (stopped || fallbackActive) return;
        if (!eventSourceSupported()) {
            fallbackActive = true;
            onStatus('unsupported', 'EventSource ist in diesem Browser nicht verfügbar – Polling-Fallback aktiv.');
            return;
        }
        closeSource();
        const currentGeneration = generation + 1;
        generation = currentGeneration;
        const cursor = Math.max(0, Math.floor(Number(getCursor()) || 0));
        let created;
        try {
            created = new window.EventSource(`${apiBase}${streamPath}?since=${cursor}`);
        } catch (error) {
            console.warn('[DASHBOARD] EventSource could not be created:', error);
            handleStreamError();
            return;
        }
        source = created;
        created.onopen = () => {
            if (stopped || currentGeneration !== generation) return;
            attempts = 0;
            fallbackActive = false;
            if (probeTimer) {
                clearTimeout(probeTimer);
                probeTimer = null;
            }
            onStatus('live', 'Kernel-Stream aktiv.');
        };
        created.addEventListener('ready', event => {
            if (stopped || currentGeneration !== generation) return;
            try {
                const ready = JSON.parse(event.data);
                if (!Number.isInteger(Number(ready && ready.latest_seq))) {
                    throw new Error('ready frame carries no latest_seq');
                }
            } catch (error) {
                // A malformed ready frame is not fatal: the open socket already proved the
                // stream works, and kernel frames carry their own sequence.
                console.warn('[DASHBOARD] ready frame rejected:', error);
            }
        });
        created.addEventListener('kernel', event => {
            if (stopped || currentGeneration !== generation) return;
            let payload;
            try {
                payload = JSON.parse(event.data);
            } catch (error) {
                console.warn('[DASHBOARD] kernel frame rejected:', error);
                return;
            }
            const seq = Number(payload && payload.seq);
            if (!Number.isInteger(seq) || seq <= 0) {
                console.warn('[DASHBOARD] kernel frame has no sequence:', payload);
                return;
            }
            onEvent(seq);
        });
        created.addEventListener('reconnect', () => {
            if (stopped || currentGeneration !== generation) return;
            closeSource();
            attempts = 0;
            // The server ended the stream deliberately (maximum stream age); reconnect at once.
            scheduleRetry('Server verlangt Neuverbindung.', 0);
        });
        created.onerror = () => {
            if (stopped || currentGeneration !== generation) return;
            handleStreamError();
        };
    }

    function start() {
        stopped = false;
        attempts = 0;
        if (!eventSourceSupported()) {
            fallbackActive = true;
            onStatus('unsupported', 'EventSource ist in diesem Browser nicht verfügbar – Polling-Fallback aktiv.');
            return;
        }
        onStatus('reconnect', 'Verbinde Kernel-Stream …');
        connect();
    }

    return { start, stop };
}
