// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/travel.js
// Purpose: Trip Planner & Global Watch Intelligence Bridge (Itineraries, Budget, Hotels, Flights & Live Risk Signals)

import { state } from '../../state.js';
import { contextBus } from '../context_bus.js';
import { createRelationsSection } from '../relations_section.js';
import { mountAttachmentSection } from '../attachment_section.js';
import { renderTripRiskSection } from './travel_risk.js';
import { renderTripGeoPanel, validateCoordinatePair } from './travel_geo.js';

let tripsList = [];
let activeTrip = null;

// ── card construction ────────────────────────────────────────────────────────
//
// Every value below reaches the panel from a trip record, which is operator and agent
// input. They are written with textContent, never interpolated into markup: an
// accommodation name is a string somebody else chose, and a panel that renders it as HTML
// is an injection sink.
//
// The same helpers carry the honesty rule the panel needs. A missing value renders as
// nothing, not as a plausible default: a reader cannot tell "€150" that came from a source
// apart from "€150" that was invented to fill a gap, so the panel does not invent.

function columnHeading(text, colour) {
    const node = document.createElement('strong');
    node.style.cssText = 'font-size:11px; color:' + colour + ';';
    node.textContent = text;
    return node;
}

function emptyColumn(text) {
    const node = document.createElement('small');
    node.style.cssText = 'color:var(--vgt-text-dim); font-size:10px; line-height:1.5;';
    node.textContent = text;
    return node;
}

// An empty workspace says so. It does not manufacture a trip to have something to show.
function renderNoTrips(container) {
    container.replaceChildren();
    const empty = document.createElement('div');
    empty.style.cssText = 'text-align:center; padding:40px 10px; color:var(--vgt-text-dim); font-size:11px; line-height:1.7;';
    empty.textContent = 'Noch keine Reise vorhanden. Klicke auf "+ NEUE REISE", um eine anzulegen.';
    container.appendChild(empty);
}

function optionCard(option) {
    const card = document.createElement('div');
    card.style.cssText = 'background:rgba(255,255,255,0.02); border:1px solid rgba(255,255,255,0.05); border-radius:6px; padding:8px; font-size:10px;';

    const row = document.createElement('div');
    row.style.cssText = 'display:flex; justify-content:space-between; gap:8px;';

    const title = document.createElement('b');
    title.textContent = option.title;

    const value = document.createElement('span');
    value.style.cssText = 'color:var(--vgt-green); white-space:nowrap;';
    value.textContent = option.value || '—';

    row.append(title, value);
    card.append(row);

    if (option.detail) {
        const detail = document.createElement('small');
        detail.style.cssText = 'color:var(--vgt-text-dim);';
        detail.textContent = option.detail;
        card.append(detail);
    }
    return card;
}

/**
 * Render Trip Planner & Global Watch Bridge inside a window body
 * @param {HTMLElement} body
 */
export async function renderTravelApp(body) {
    if (!body) return;
    body.replaceChildren();

    const container = document.createElement('div');
    container.className = 'sphere-travel-container font-mono';
    container.style.cssText = 'display:flex; flex-direction:column; height:100%; gap:10px; color:#fff;';

    // 1. Topbar with Trip Selector, New Trip Button & Sync
    const header = document.createElement('div');
    header.style.cssText = 'display:flex; justify-content:space-between; align-items:center; border-bottom:1px solid rgba(255,123,0,0.2); padding-bottom:8px;';

    const leftBox = document.createElement('div');
    leftBox.style.cssText = 'display:flex; align-items:center; gap:8px;';

    const tripSelect = document.createElement('select');
    tripSelect.id = 'sphere-travel-trip-select';
    tripSelect.style.cssText = 'background:rgba(0,0,0,0.4); border:1px solid rgba(255,123,0,0.3); color:#fff; padding:4px 8px; border-radius:4px; font-size:11px; font-family:var(--font-mono); outline:none;';

    leftBox.append(tripSelect);

    const rightActions = document.createElement('div');
    rightActions.style.cssText = 'display:flex; gap:6px;';

    const btnNewTrip = document.createElement('button');
    btnNewTrip.type = 'button';
    btnNewTrip.className = 'cyber-button';
    btnNewTrip.style.cssText = 'font-size:10px; padding:4px 10px; background:rgba(255,123,0,0.15); border:1px solid var(--vgt-orange); color:var(--vgt-orange); cursor:pointer; width:auto;';
    btnNewTrip.textContent = '+ NEUE REISE';
    btnNewTrip.addEventListener('click', () => openNewTripModal());

    const btnSendTo = document.createElement('button');
    btnSendTo.type = 'button';
    btnSendTo.className = 'cyber-button';
    btnSendTo.style.cssText = 'font-size:10px; padding:4px 10px; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer; width:auto;';
    btnSendTo.textContent = '➔ SEND TO...';
    btnSendTo.addEventListener('click', () => {
        if (activeTrip) {
            contextBus.openSendToDialog({
                sourceApp: 'travel',
                title: activeTrip.title,
                content: `Reise: ${activeTrip.destination} (${activeTrip.start_date} – ${activeTrip.end_date})\nBudget: €${activeTrip.budget_total_eur}`,
                objectType: 'trip'
            });
        }
    });

    rightActions.append(btnNewTrip, btnSendTo);
    header.append(leftBox, rightActions);

    // 2. Main Scrollable Content Area
    const content = document.createElement('div');
    content.className = 'sphere-travel-content';
    content.style.cssText = 'flex:1; overflow-y:auto; display:flex; flex-direction:column; gap:12px; padding-right:4px;';

    container.append(header, content);
    body.appendChild(container);

    // Fetch and render trips
    async function loadTrips() {
        try {
            const res = await fetch(`${state.API_BASE}/v1/sphere/trips`);
            if (res.ok) {
                const data = await res.json();
                tripsList = data.trips || [];
                if (tripsList.length === 0) {
                    // An empty workspace is a state, not an invitation to invent a trip.
                    //
                    // This used to POST a fully populated twelve-day "Reise Japan 2027" —
                    // including a fabricated severe-weather Global Watch alert — to
                    // /v1/sphere/trips. That is a write, not a display: the invention was
                    // persisted in the object store and was afterwards indistinguishable
                    // from a trip the operator had entered, and its fake alert rendered in
                    // the same cards as real intelligence. Invented operational risk is the
                    // worst thing this app can produce.
                    renderNoTrips(content);
                    return;
                }
                activeTrip = tripsList[0];
                // A dashboard deep link carries the entity to select. It is consumed once.
                const pendingSelection = window.__aethelSphereSelection;
                if (pendingSelection && pendingSelection.app === 'travel' && pendingSelection.objectId) {
                    const selected = tripsList.find(t => t.id === pendingSelection.objectId);
                    if (selected) activeTrip = selected;
                    delete window.__aethelSphereSelection;
                }
                updateTripSelect();
                renderTripDetails();
            }
        } catch (err) {
            console.error('Failed to load trips', err);
        }
    }

    function updateTripSelect() {
        tripSelect.replaceChildren();
        tripsList.forEach(t => {
            const opt = document.createElement('option');
            opt.value = t.id;
            opt.textContent = `${t.title} (${t.destination})`;
            if (activeTrip && t.id === activeTrip.id) opt.selected = true;
            tripSelect.appendChild(opt);
        });
    }

    tripSelect.addEventListener('change', () => {
        activeTrip = tripsList.find(t => t.id === tripSelect.value);
        renderTripDetails();
    });

    function renderTripDetails() {
        content.replaceChildren();
        if (!activeTrip) {
            const empty = document.createElement('div');
            empty.style.cssText = 'text-align:center; padding:40px 10px; color:var(--vgt-text-dim);';
            empty.textContent = 'Keine aktive Reise ausgewählt. Klicke auf "+ NEUE REISE".';
            content.appendChild(empty);
            return;
        }

        // 1. Overview Card (Destination, Dates, Budget Progress)
        const overviewCard = document.createElement('article');
        overviewCard.className = 'glass-card';
        overviewCard.style.cssText = 'background:linear-gradient(135deg, rgba(255,123,0,0.08), rgba(0,0,0,0.4)); border:1px solid rgba(255,123,0,0.3); border-radius:10px; padding:14px; display:flex; flex-direction:column; gap:8px;';

        const topRow = document.createElement('div');
        topRow.style.cssText = 'display:flex; justify-content:space-between; align-items:flex-start;';

        const titleBox = document.createElement('div');
        const mainTitle = document.createElement('h3');
        mainTitle.style.cssText = 'margin:0; font-size:15px; color:#fff; font-weight:bold;';
        mainTitle.textContent = activeTrip.title;

        const subDest = document.createElement('small');
        subDest.style.cssText = 'color:var(--vgt-orange); font-size:11px;';
        // Only the facts the trip actually has.
        //
        // This line invented all three: a trip with no duration displayed "12 Tage", and one
        // with no dates displayed "2027-10-10 bis 2027-10-22" — a travel period nobody had
        // entered, shown next to the real destination as though it were part of the plan.
        // Absent facts are now absent.
        const tripFacts = [];
        if (activeTrip.destination) tripFacts.push(activeTrip.destination);
        if (Number(activeTrip.duration_days) > 0) tripFacts.push(`${Number(activeTrip.duration_days)} Tage`);
        if (activeTrip.start_date && activeTrip.end_date) {
            tripFacts.push(`${activeTrip.start_date} bis ${activeTrip.end_date}`);
        } else if (activeTrip.start_date) {
            tripFacts.push(`ab ${activeTrip.start_date}`);
        }
        subDest.textContent = tripFacts.length ? `📍 ${tripFacts.join(' · ')}` : '📍 Noch keine Reisedaten erfasst';
        titleBox.append(mainTitle, subDest);

        const statusBadge = document.createElement('span');
        statusBadge.style.cssText = 'font-size:9px; background:rgba(255,123,0,0.2); border:1px solid var(--vgt-orange); color:var(--vgt-orange); padding:2px 8px; border-radius:4px; text-transform:uppercase; font-weight:bold;';
        statusBadge.textContent = activeTrip.status || 'PLANNING';

        topRow.append(titleBox, statusBadge);

        // Budget Bar
        const budgetBox = document.createElement('div');
        budgetBox.style.cssText = 'display:flex; flex-direction:column; gap:4px; margin-top:6px;';

        const budgetLabels = document.createElement('div');
        budgetLabels.style.cssText = 'display:flex; justify-content:space-between; gap:8px; font-size:10px; color:rgba(255,255,255,0.8);';

        // Coerced to numbers and written as text. Two faults are removed together: the
        // fields went into innerHTML uncoerced, and a missing total was substituted with the
        // literal 2500 — so a trip with no budget recorded displayed a spend against €2.500
        // that nobody had entered. A trip without a budget says so instead.
        const spent = Number(activeTrip.budget_spent_eur) || 0;
        const total = Number(activeTrip.budget_total_eur);
        const hasBudget = Number.isFinite(total) && total > 0;

        const spentLabel = document.createElement('span');
        const spentValue = document.createElement('b');
        spentValue.textContent = `€${spent.toLocaleString('de-DE')}`;
        spentLabel.append(document.createTextNode('Budget: '), spentValue);
        spentLabel.append(document.createTextNode(hasBudget ? ` von €${total.toLocaleString('de-DE')}` : ' — kein Gesamtbudget erfasst'));

        const remainingLabel = document.createElement('span');
        remainingLabel.style.whiteSpace = 'nowrap';
        remainingLabel.textContent = hasBudget ? `Verbleibend: €${(total - spent).toLocaleString('de-DE')}` : '';

        budgetLabels.append(spentLabel, remainingLabel);

        const budgetBar = document.createElement('div');
        budgetBar.style.cssText = 'height:6px; background:rgba(255,255,255,0.1); border-radius:3px; overflow:hidden;';
        
        // The percentage is computed against the real total, or not at all. Dividing by an
        // invented 2500 produced a plausible-looking bar for a trip that had no budget, which
        // is a fabricated reading rather than a missing one.
        const spentPct = hasBudget ? Math.min(100, Math.round((spent / total) * 100)) : 0;
        const budgetFill = document.createElement('div');
        budgetFill.style.cssText = `height:100%; width:${spentPct}%; background:linear-gradient(90deg, var(--vgt-cyan), var(--vgt-orange));`;
        budgetBar.appendChild(budgetFill);

        budgetBox.append(budgetLabels, budgetBar);
        overviewCard.append(topRow, budgetBox);
        content.appendChild(overviewCard);

        // 2. Geographic correlation state. Coordinates are optional: without them the panel
        // states KEINE GEO-KORRELATION instead of letting a region name stand in for a point.
        content.appendChild(renderTripGeoPanel(activeTrip, (updated) => {
            activeTrip = updated;
            const index = tripsList.findIndex(t => t.id === updated.id);
            if (index >= 0) tripsList[index] = updated;
            renderTripDetails();
        }));

        // 3. Global Watch Risk Impact Cards (Intelligence Bridge)
        // Rendering and the correlation request live in travel_risk.js (SPH-154); the section
        // is always present so the operator can run the check even with no stored risk.
        content.appendChild(renderTripRiskSection(activeTrip, (updated, storedCount, basisLabel) => {
            activeTrip = updated;
            const index = tripsList.findIndex(t => t.id === updated.id);
            if (index >= 0) tripsList[index] = updated;
            renderTripDetails();
            if (typeof window.showAethelToast === 'function') {
                const region = String(updated.destination || '').split(',')[0].trim();
                const basis = basisLabel ? ` (${basisLabel})` : '';
                window.showAethelToast(`${storedCount} Global-Watch-Lage(n) mit ${region} korreliert${basis}.`, 'success');
            }
        }));

        // 4. Typed relations for the trip record. Before batch 31 the relation panel existed
        // only in the Writer; the shared section is now mounted here as well.
        content.appendChild(createRelationsSection({ objectId: activeTrip.id, title: `Verknüpfungen für ${activeTrip.title}` }));

        // 5. Files attached to the trip (tickets, bookings). Same shared panel as the Writer.
        const tripFilesHost = document.createElement('div');
        tripFilesHost.style.cssText = 'flex:0 0 auto;';
        content.appendChild(tripFilesHost);
        mountAttachmentSection(tripFilesHost, () => activeTrip, { title: 'REISE-DATEIEN', emptyStatus: 'Keine Reise ausgewählt.' });

        // 6. Lodging & Itinerary Candidates Grid
        const grid = document.createElement('div');
        grid.style.cssText = 'display:grid; grid-template-columns:1fr 1fr; gap:10px;';

        // Lodgings column
        const hotelCol = document.createElement('div');
        hotelCol.style.cssText = 'background:rgba(0,0,0,0.3); border:1px solid rgba(255,255,255,0.08); border-radius:8px; padding:10px; display:flex; flex-direction:column; gap:6px;';
        hotelCol.append(columnHeading('🏨 HOTEL-KANDIDATEN', 'var(--vgt-cyan)'));

        // No fallback options and no invented field values.
        //
        // This block used to substitute two fabricated Tokyo hotels whenever the trip had
        // none, and to fill a missing price with "€150" and a missing rating with "9.0" even
        // when the lodging was real. A reader cannot tell an invented figure from a
        // researched one, so the panel presented guesses as findings. A travel surface that
        // makes up prices is worse than an empty one: the operator may act on them.
        const lodgings = Array.isArray(activeTrip.lodging_options) ? activeTrip.lodging_options : [];
        if (lodgings.length === 0) {
            hotelCol.append(emptyColumn('Noch keine Unterkünfte recherchiert.'));
        } else {
            for (const lodging of lodgings) {
                hotelCol.append(optionCard({
                    title: lodging.name || 'Unbenannte Unterkunft',
                    value: lodging.price || '',
                    detail: [lodging.loc || lodging.location || '', lodging.rating ? 'Bewertung ' + lodging.rating : '']
                        .filter(Boolean).join(' · ')
                }));
            }
        }

        // Flights column
        const flightCol = document.createElement('div');
        flightCol.style.cssText = 'background:rgba(0,0,0,0.3); border:1px solid rgba(255,255,255,0.08); border-radius:8px; padding:10px; display:flex; flex-direction:column; gap:6px;';
        flightCol.append(columnHeading('✈ FLÜGE & ANREISE', 'var(--vgt-purple)'));

        const flights = Array.isArray(activeTrip.flight_options) ? activeTrip.flight_options : [];
        if (flights.length === 0) {
            flightCol.append(emptyColumn('Noch keine Verbindungen recherchiert.'));
        } else {
            for (const flight of flights) {
                const route = [flight.dep || flight.departure || '', flight.arr || flight.arrival || '']
                    .filter(Boolean).join(' → ');
                // "Direktflug" is asserted only when the record says so. Claiming it
                // unconditionally told the operator a connecting flight was direct.
                const detail = [route, flight.direct === true ? 'Direktflug' : ''].filter(Boolean).join(' · ');
                flightCol.append(optionCard({
                    title: flight.airline || 'Unbekannte Airline',
                    value: flight.price || '',
                    detail
                }));
            }
        }

        grid.append(hotelCol, flightCol);
        content.appendChild(grid);
    }

    function openNewTripModal() {
        let dialog = document.getElementById('sphere-new-trip-dialog');
        if (dialog) dialog.remove();

        dialog = document.createElement('div');
        dialog.id = 'sphere-new-trip-dialog';
        dialog.style.cssText = 'position:fixed; inset:0; z-index:10080; background:rgba(3,6,15,0.85); backdrop-filter:blur(10px); display:flex; justify-content:center; align-items:center; font-family:var(--font-mono);';

        const modal = document.createElement('div');
        modal.className = 'glass-card';
        modal.style.cssText = 'width:90%; max-width:480px; background:linear-gradient(145deg, rgba(16,8,28,0.98), rgba(4,6,14,0.99)); border:1px solid var(--vgt-orange); border-radius:12px; padding:20px; box-shadow:0 0 40px rgba(255,123,0,0.25); display:flex; flex-direction:column; gap:12px; color:#fff;';

        modal.innerHTML = `
            <div style="display:flex; justify-content:space-between; align-items:center; border-bottom:1px solid rgba(255,123,0,0.2); padding-bottom:10px;">
                <strong style="color:var(--vgt-orange); font-size:13px;">🗺 NEUE REISE PLANEN</strong>
                <button id="trip-modal-close" style="background:none; border:none; color:var(--vgt-text-dim); font-size:16px; cursor:pointer;">✕</button>
            </div>
            <div style="display:flex; flex-direction:column; gap:10px; font-size:11px;">
                <div>
                    <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">REISETITEL</label>
                    <input id="trip-input-title" type="text" placeholder="z.B. Städtereise Paris 2027" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:6px 10px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                </div>
                <div>
                    <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">HAUPTREISEZIEL</label>
                    <input id="trip-input-dest" type="text" placeholder="z.B. Paris, Frankreich" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:6px 10px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                </div>
                <div style="display:grid; grid-template-columns:1fr 1fr; gap:8px;">
                    <div>
                        <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">BREITENGRAD (OPTIONAL)</label>
                        <input id="trip-input-lat" type="number" step="any" min="-90" max="90" placeholder="z.B. 48.8566" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:5px 8px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                    </div>
                    <div>
                        <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">LÄNGENGRAD (OPTIONAL)</label>
                        <input id="trip-input-lon" type="number" step="any" min="-180" max="180" placeholder="z.B. 2.3522" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:5px 8px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                    </div>
                </div>
                <small style="color:var(--vgt-text-dim); font-size:9px; line-height:1.4;">BREITE -90..90 · LÄNGE -180..180 · BEIDE ODER KEINE. Ohne Koordinaten findet kein Geo-Abgleich statt.</small>
                <div id="trip-input-geo-error" role="alert" style="font-size:10px; color:var(--vgt-red); line-height:1.4;"></div>
                <div style="display:grid; grid-template-columns:1fr 1fr; gap:8px;">
                    <div>
                        <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">STARTDATUM</label>
                        <input id="trip-input-start" type="date" value="2027-05-01" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:5px 8px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                    </div>
                    <div>
                        <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">ENDDATUM</label>
                        <input id="trip-input-end" type="date" value="2027-05-07" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:5px 8px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                    </div>
                </div>
                <div>
                    <label style="display:block; color:var(--vgt-text-dim); margin-bottom:4px;">GESAMTBUDGET (€)</label>
                    <input id="trip-input-budget" type="number" value="1800" style="width:100%; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.1); color:#fff; padding:6px 10px; border-radius:4px; font-family:var(--font-mono); outline:none;" />
                </div>
            </div>
            <div style="display:flex; justify-content:flex-end; gap:8px; margin-top:8px;">
                <button id="trip-modal-cancel" class="cyber-button" style="font-size:10px; padding:6px 12px; background:rgba(255,255,255,0.05); border:1px solid rgba(255,255,255,0.1); color:#fff; cursor:pointer; width:auto;">ABBRECHEN</button>
                <button id="trip-modal-save" class="cyber-button" style="font-size:10px; padding:6px 14px; background:rgba(255,123,0,0.2); border:1px solid var(--vgt-orange); color:var(--vgt-orange); cursor:pointer; width:auto;">REISE ERSTELLEN</button>
            </div>
        `;

        dialog.appendChild(modal);
        document.body.appendChild(dialog);

        dialog.querySelector('#trip-modal-close').addEventListener('click', () => dialog.remove());
        dialog.querySelector('#trip-modal-cancel').addEventListener('click', () => dialog.remove());

        dialog.querySelector('#trip-modal-save').addEventListener('click', async () => {
            const title = dialog.querySelector('#trip-input-title').value.trim();
            const dest = dialog.querySelector('#trip-input-dest').value.trim();
            const start = dialog.querySelector('#trip-input-start').value;
            const end = dialog.querySelector('#trip-input-end').value;
            const budget = parseFloat(dialog.querySelector('#trip-input-budget').value) || 2000;
            const geoError = dialog.querySelector('#trip-input-geo-error');

            geoError.textContent = '';
            if (!title || !dest) {
                geoError.textContent = 'BITTE TITEL UND REISEZIEL EINGEBEN.';
                return;
            }
            // Coordinates are optional, but a half pair or an out-of-range value is refused:
            // a coordinate that cannot be placed on the globe must not be stored.
            const coordinates = validateCoordinatePair(
                dialog.querySelector('#trip-input-lat').value,
                dialog.querySelector('#trip-input-lon').value
            );
            if (!coordinates.ok) {
                geoError.textContent = coordinates.error;
                return;
            }

            const payload = {
                title: title,
                destination: dest,
                start_date: start,
                end_date: end,
                budget_total_eur: budget,
                status: 'planning'
            };
            if (!coordinates.empty) {
                payload.latitude = coordinates.latitude;
                payload.longitude = coordinates.longitude;
            }

            try {
                const res = await fetch(`${state.API_BASE}/v1/sphere/trips`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify(payload)
                });
                if (!res.ok) {
                    geoError.textContent = `REISE NICHT GESPEICHERT: HTTP ${res.status}`;
                    return;
                }
                dialog.remove();
                await loadTrips();
            } catch (e) {
                geoError.textContent = 'FEHLER BEIM ERSTELLEN DER REISE: ' + String(e && e.message ? e.message : e);
            }
        });
    }

    void loadTrips();
}
