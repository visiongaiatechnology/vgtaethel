package agent

import (
	"fmt"
	"sort"
	"strings"

	"go-aethel/security"
)

// STATUS: DIAMANT VGT SUPREME
//
// AETHEL RUNTIME CAPABILITY CATALOG
//
// The catalog is Aethel's deterministic self-model. It serves three purposes and
// must stay the single source of truth for all three:
//
//  1. ROUTING — an objective selects the capabilities whose intents it names.
//     Only those tool schemas reach the provider, which keeps the prompt small
//     and the tool choice unambiguous.
//  2. CONTRACT — a capability marked Mandatory becomes a verified effect. The
//     completion contract rejects a prose answer while such an effect is
//     missing, so an operational request can never be "answered" without the
//     matching tool result.
//  3. AUTHORITY — the profile baseline grants the cross-domain operator surface
//     of a profile. Without an entry here the agent cannot see a tool at all,
//     no matter how capable the runtime is.
//
// Invariant: every tool listed here must be registered in the composition root
// and mapped by security.SecurityGuard.Scan. A tool that is invisible here is
// unreachable for the agent; a tool that has no risk mapping would silently
// fall through to the default safe classification.

// RuntimeCapability is one bounded, deterministic capability of the runtime.
type RuntimeCapability struct {
	ID          string
	Tool        string
	Description string
	Intents     []string
	// Mandatory marks a capability whose tool call is required before the run
	// may report completion. It is reserved for objectives that unambiguously
	// demand that exact effect.
	Mandatory bool
}

// runtimeCapabilities is the complete agent-reachable capability surface.
var runtimeCapabilities = []RuntimeCapability{
	// ── Everyday runtime ─────────────────────────────────────────────
	{ID: "weather", Tool: "weather_lookup", Description: "Aktuelles Wetter fuer einen genannten Ort.", Intents: []string{"wetter", "weather", "temperatur", "forecast", "vorhersage"}, Mandatory: true},
	{ID: "personal_operations", Tool: "personal_operations", Description: "Persistente Alarme setzen und Personal-Operations-Popups (Wetter, Tagesplan) oeffnen.", Intents: []string{"weck mich", "wecker", "alarm", "tagesplan", "tagesübersicht", "morgenroutine", "wetter popup"}, Mandatory: true},
	{ID: "market", Tool: "market_lookup", Description: "Aktuelle Kurse fuer BTC, ETH, SOL und GOLD/PAXG.", Intents: []string{"bitcoin", "btc", "ethereum", "eth", "solana", "goldpreis", "gold price", "kurs"}, Mandatory: true},
	{ID: "media", Tool: "media_control", Description: "Medienwiedergabe auf dem Host steuern (play, pause, next, volume).", Intents: []string{"musik", "playlist", "abspielen", "pause", "lautstärke", "spotify", "media"}},
	{ID: "youtube", Tool: "youtube_control", Description: "YouTube im Aethel-Browser steuern (suchen, abspielen, navigieren).", Intents: []string{"youtube"}},
	{ID: "vision", Tool: "vision_context", Description: "Den aktuell sichtbaren Desktop beschreiben (nur bei Live-Operator-Sitzung).", Intents: []string{"was siehst du", "bildschirm", "screenshot", "auf meinem desktop"}},
	{ID: "personal_memory", Tool: "personal_memory_save", Description: "Persoenliche, dauerhafte Erinnerungen speichern und abrufen.", Intents: []string{"merk dir", "merke dir", "erinnere dich", "notier dir", "persönliche notiz"}},
	{ID: "nexus", Tool: "nexus_save", Description: "Dauerhaftes Operatorwissen in Nexus speichern und abrufen.", Intents: []string{"nexus", "wissensbasis", "knowledge base"}},
	{ID: "agent_plan", Tool: "task_set_checklist", Description: "Sichtbare Ausfuehrungscheckliste fuer ein mehrstufiges Ziel anlegen.", Intents: []string{"agentenplan", "agent plan", "agenten-team", "agent team", "aktionsplan", "checkliste"}, Mandatory: true},
	{ID: "agent_plan_update", Tool: "task_update_checklist", Description: "Bestehende Checklistenschritte als laufend oder erledigt markieren.", Intents: []string{"checkliste aktualisieren", "schritt abhaken", "fortschritt aktualisieren", "schritt erledigt"}},
	{ID: "plan_proposal", Tool: "plan_propose", Description: "Einen ausfuehrlichen Markdown-Plan als Freigabevorschlag speichern; die Ausfuehrung wartet auf die Freigabe des Operators im Plan-Review.", Intents: []string{"plan zur freigabe", "plan zur genehmigung", "plan vorlegen", "plan vorschlagen", "plan review", "plan-review", "planmodus", "plan-modus", "plan mode", "freigabe des plans", "freigabe fuer den plan"}},
	{ID: "task_schedule", Tool: "task_schedule_objective", Description: "Einen zeitgesteuerten Hintergrundauftrag mit ausschliesslich lesenden Faehigkeiten anlegen.", Intents: []string{"erinnere mich", "erinnerung", "jeden tag", "täglich", "taeglich", "jeden morgen", "jeden abend", "wiederkehrend", "zeitgesteuert", "regelmäßig", "regelmaessig", "schedule", "reminder"}},
	{ID: "task_schedule_view", Tool: "task_list_scheduled", Description: "Die zeitgesteuerten Hintergrundauftraege des Operators auflisten.", Intents: []string{"welche aufgaben laufen", "geplante aufgaben", "hintergrundaufträge", "hintergrundauftraege", "scheduled tasks", "meine aufträge"}},
	{ID: "delegation", Tool: "delegate_objective", Description: "Genau ein abgeschlossenes Teilziel an einen Unteragenten mit engerem Faehigkeitsprofil delegieren und dessen verifizierten Bericht erhalten.", Intents: []string{"delegiere", "delegieren", "unteragent", "subagent", "teilziel", "parallel untersuchen", "arbeitsteilung"}},
	{ID: "handoff", Tool: "agent_handoff", Description: "Eine externe Agentenuebergabe vorbereiten (nur auf ausdrueckliche Anweisung).", Intents: []string{"übergib an", "uebergib an", "handoff", "externe agenten"}},

	// ── Navigation and web ───────────────────────────────────────────
	{ID: "ui_navigation", Tool: "navigate_ui", Description: "Aethels eigene Ansicht wechseln (Live Globe, Global Watch, Sphere, Personal Core, Run Center, Settings, ...).", Intents: []string{"tab", "ansicht", "bereich", "global watch", "live-globus", "live globus", "sphere", "sphäre", "personal core", "e-mail command", "mail tab", "run center", "agent tracker", "settings", "einstellungen"}, Mandatory: true},
	{ID: "web_research", Tool: "web_browser", Description: "Oeffentliche Webquellen im internen Browser suchen und lesen.", Intents: []string{"recherch", "websuche", "web search", "internet", "website", "webseite", "quelle finden"}, Mandatory: true},

	// ── Mail ─────────────────────────────────────────────────────────
	{ID: "mail_read", Tool: "mail_list_messages", Description: "Nachrichtenuebersicht eines Operator-IMAP-Ordners lesen.", Intents: []string{"postfach", "inbox", "e-mail", "email", "mail", "ungelesen"}, Mandatory: true},
	{ID: "mail_detail", Tool: "mail_read_message", Description: "Eine konkrete Nachricht lesen, auf Spam bewerten und Fristen extrahieren.", Intents: []string{"mail lesen", "email lesen", "e-mail lesen", "mail antwort", "email antwort", "spam prüfen", "spam analyse", "zahlungsaufforderung"}, Mandatory: true},
	{ID: "mail_manage", Tool: "mail_manage", Description: "IMAP-Ordner anlegen oder eine Nachricht nach expliziter Anweisung verschieben.", Intents: []string{"mail sortieren", "email sortieren", "ordner erstellen", "spam ordner", "mail verschieben", "email verschieben"}, Mandatory: true},
	{ID: "mail_send", Tool: "mail_send_message", Description: "Genau eine operatorfreigegebene Nachricht ueber das konfigurierte SMTP-Konto senden.", Intents: []string{"e-mail", "email", "mail", "send email", "send mail"}, Mandatory: true},

	// ── Sphere workspace ─────────────────────────────────────────────
	{ID: "writer", Tool: "sphere_write_document", Description: "Sichtbaren Inhalt im Sphere Writer anlegen oder ersetzen.", Intents: []string{"writer", "gedicht", "geschichte", "dokument", "artikel schreiben"}, Mandatory: true},
	{ID: "sphere_travel", Tool: "sphere_manage_trip", Description: "Persistente Reisen mit Budget und Reiseplan in Sphere anlegen und pflegen.", Intents: []string{"reise", "trip", "urlaub", "hotel", "flug", "reisen", "japan", "tokio", "städte", "staedte"}, Mandatory: true},
	{ID: "sphere_planner", Tool: "sphere_manage_plan", Description: "Strukturierte Plaene, Ziele und Meilensteine im Sphere Master Planner anlegen.", Intents: []string{"plan erstellen", "meilenstein", "milestone", "projektplan", "roadmap", "quartalsziel"}, Mandatory: true},
	{ID: "sphere_research", Tool: "sphere_research_capture", Description: "Rechercheergebnisse, Zitate und Belege im Sphere Research Desk ablegen.", Intents: []string{"recherche", "quelle speichern", "zitat", "beleg", "research desk", "clipping"}, Mandatory: true},
	{ID: "sphere_doc_change", Tool: "sphere_propose_document_change", Description: "Eine strukturierte Track-Changes-Aenderung im Sphere Writer vorschlagen.", Intents: []string{"änderung vorschlagen", "aenderung vorschlagen", "track changes", "korrigiere", "umschreiben", "satz anpassen"}, Mandatory: true},
	{ID: "sphere_send_to", Tool: "sphere_send_to", Description: "Ein Objekt oder Clipping zwischen Sphere-Apps uebertragen.", Intents: []string{"send to", "sende an", "übertrage an", "uebertrage an", "in writer öffnen", "in reise einfügen"}, Mandatory: true},
	{ID: "sphere_link", Tool: "sphere_link_objects", Description: "Zwei vorhandene Sphere-Objekte typisiert und belegt verknuepfen (unterstuetzt, widerlegt, zitiert, leitet ab).", Intents: []string{"verknüpfen", "verknuepfen", "verlinken", "verbinden", "beziehung setzen", "relation"}, Mandatory: true},
	{ID: "sphere_relations_read", Tool: "sphere_list_relations", Description: "Die typisierten Verknuepfungen eines Sphere-Objekts lesen.", Intents: []string{"verknüpfungen", "verknuepfungen", "beziehungen", "relations", "was hängt zusammen"}},
	{ID: "sphere_search", Tool: "sphere_search", Description: "Sphere-Objekte ueber Titel, Zusammenfassung oder Tags suchen (nur Metadaten).", Intents: []string{"sphere suche", "im sphere finden", "sphere objekt suchen", "wo ist das dokument", "welche objekte gibt es"}, Mandatory: true},
	{ID: "sphere_attach", Tool: "sphere_attach_file", Description: "Eine Datei aus dem freigegebenen Workspace als Anhang an ein Sphere-Objekt anhaengen (max. 16 MB).", Intents: []string{"anhang", "datei anhängen", "datei anhaengen", "attachment", "befund anhängen", "datei beifügen"}, Mandatory: true},
	{ID: "sphere_attachments_read", Tool: "sphere_list_attachments", Description: "Die Anhaenge eines Sphere-Objekts als Metadaten lesen (keine Binaerinhalte).", Intents: []string{"anhänge", "anhaenge", "welche anhänge", "attachments auflisten"}},
	{ID: "sphere_market", Tool: "sphere_market_overview", Description: "Die Sphere-Marktuebersicht mit Portfolio-Kontext lesen.", Intents: []string{"portfolio", "depot", "marktübersicht", "marktuebersicht", "positionen"}},

	// ── Global Watch and unified intelligence ────────────────────────
	{ID: "global_watch", Tool: "global_watch_nexus_context", Description: "Den vereinheitlichten aktuellen Intelligence- und Global-Watch-Kontext lesen.", Intents: []string{"weltlage", "nachrichtenlage", "global watch", "osint", "lagebriefing", "geopolit", "aktuelle news"}, Mandatory: true},
	{ID: "natural_hazards", Tool: "global_watch_natural_hazards_context", Description: "Den isolierten Erdbeben- und Vulkan-Kontext nach ausdruecklicher Operatorfrage lesen.", Intents: []string{"erdbeben", "earthquake", "quake", "seismisch", "seismic", "vulkan", "volcano", "eruption", "naturgefahr", "natural hazard"}, Mandatory: true},
	{ID: "intelligence_region", Tool: "intelligence_region_status", Description: "Den bewerteten Regionalstatus aus dem SharedIntelStore lesen.", Intents: []string{"regionalstatus", "region status", "länderlage", "laenderlage", "regionale lage"}},
	{ID: "intelligence_score", Tool: "intelligence_explain_score", Description: "Die Zusammensetzung eines Risiko-Scores erklaeren.", Intents: []string{"score erklär", "score erklaer", "bewertung erklär", "bewertung erklaer", "risiko score", "warum dieser score"}},
	{ID: "intelligence_brief", Tool: "intelligence_generate_brief", Description: "Ein strukturiertes Intelligence-Briefing erzeugen.", Intents: []string{"lagebericht", "intelligence briefing", "strukturiertes briefing"}},
	{ID: "intelligence_health", Tool: "intelligence_source_health", Description: "Den Zustand der Intelligence-Quellen pruefen.", Intents: []string{"quellen status", "quellenstatus", "source health", "quellen gesundheit"}},
	{ID: "intelligence_changes", Tool: "intelligence_recent_changes", Description: "Die letzten Aenderungen im Intelligence-Modell lesen.", Intents: []string{"was hat sich geändert", "was hat sich geaendert", "letzte änderungen", "letzte aenderungen", "recent changes"}},
	{ID: "intelligence_global", Tool: "intelligence_global_status", Description: "Den globalen Intelligence-Status lesen.", Intents: []string{"intelligence status", "globaler status", "systemstatus intelligence"}},
	{ID: "intelligence_connector", Tool: "intelligence_connector_fetch", Description: "Freigegebene Quellen abrufen und als Rohbeobachtungen einspeisen.", Intents: []string{"feed abrufen", "quelle abrufen", "connector", "rss abrufen"}},

	// ── OSINT case work ──────────────────────────────────────────────
	{ID: "osint_case", Tool: "osint_case_create", Description: "Einen neuen, fallgebundenen OSINT-Fall anlegen.", Intents: []string{"osint fall", "neuer fall", "investigation", "ermittlung", "case anlegen"}},
	{ID: "osint_evidence", Tool: "osint_evidence_capture", Description: "Beweismittel versiegelt in einem Fall erfassen.", Intents: []string{"beweis", "evidence", "beleg sichern", "fundstück sichern"}},
	{ID: "osint_entity", Tool: "osint_entity_propose", Description: "Eine Entitaet in einem Fall vorschlagen.", Intents: []string{"entität", "entitaet", "person erfassen", "organisation erfassen"}},
	{ID: "osint_relation", Tool: "osint_relation_propose", Description: "Eine belegte Beziehung zwischen Entitaeten vorschlagen.", Intents: []string{"beziehung", "relation", "verbindung zwischen"}},
	{ID: "osint_timeline", Tool: "osint_timeline_generate", Description: "Eine Fall-Timeline aus versiegelten Belegen erzeugen.", Intents: []string{"timeline", "zeitachse", "chronologie"}},
	{ID: "osint_report", Tool: "osint_report_generate", Description: "Einen Fallbericht aus versiegelten Belegen erzeugen.", Intents: []string{"fallbericht", "osint report", "ermittlungsbericht"}},
	{ID: "intelligence_case", Tool: "intelligence_create_case", Description: "Einen kanonischen Intelligence-Fall im gemeinsamen Modell anlegen.", Intents: []string{"intelligence fall", "fall im modell anlegen"}},
	{ID: "intelligence_entity", Tool: "intelligence_add_entity", Description: "Eine Entitaet im kanonischen Intelligence-Modell erfassen.", Intents: []string{"entität hinzufügen", "entitaet hinzufuegen", "entity anlegen"}},
	{ID: "intelligence_link", Tool: "intelligence_link_entities", Description: "Zwei Entitaeten im kanonischen Modell belegbar verknuepfen.", Intents: []string{"entitäten verknüpfen", "entitaeten verknuepfen", "verknüpfe die entitäten"}},
	{ID: "intelligence_observation", Tool: "intelligence_propose_observation", Description: "Eine quellenlabelsierte Rohbeobachtung in das vereinheitlichte Modell einspeisen.", Intents: []string{"beobachtung erfassen", "rohbeobachtung", "signal einspeisen", "observation erfassen"}},
	{ID: "intelligence_collect", Tool: "intelligence_collect_source", Description: "Eine freigegebene Quelle gezielt abrufen und einspeisen.", Intents: []string{"quelle einsammeln", "quelle erfassen", "collect source"}},
	{ID: "intelligence_watchlist", Tool: "intelligence_create_watchlist", Description: "Eine Watchlist fuer wiederkehrende Beobachtung anlegen.", Intents: []string{"watchlist", "beobachtungsliste"}},
	{ID: "intelligence_alert_rule", Tool: "intelligence_create_alert_rule", Description: "Eine Alarmregel auf das Intelligence-Modell anlegen.", Intents: []string{"alarmregel", "alert rule", "warnregel anlegen"}},
	{ID: "intelligence_identity", Tool: "intelligence_identity_status", Description: "Den Status einer Identitaets-/Re-ID-Anfrage lesen.", Intents: []string{"identitätsstatus", "identitaetsstatus", "reid status", "alias status"}},
	{ID: "intelligence_reid", Tool: "intelligence_request_reid", Description: "Eine Re-ID-Anfrage stellen (Dual-Control, Rohdaten bleiben gesperrt).", Intents: []string{"re-id anfrage", "reid anfrage", "identität anfragen", "identitaet anfragen"}},
	{ID: "intelligence_reid_approve", Tool: "intelligence_approve_reid", Description: "Eine Re-ID-Anfrage als zweiter, verschiedener Freigeber bestaetigen.", Intents: []string{"reid freigeben", "re-id bestätigen", "identität freigeben"}},
	{ID: "intelligence_personal_sync", Tool: "intelligence_sync_personal", Description: "Den opt-in Brueckenschlag von PersonalStore zu Intelligence ausfuehren.", Intents: []string{"persönlichen kontext synchronisieren", "personal sync", "meine projekte verknüpfen"}},
	{ID: "intelligence_personal_impact", Tool: "intelligence_personal_impact", Description: "Bewerten, wie die Lage den Operator und seine Projekte betrifft.", Intents: []string{"betrifft mich", "betrifft meine projekte", "auswirkung auf mich", "persönliche auswirkung"}},
	{ID: "global_watch_observe", Tool: "global_watch_observe", Description: "Ein quellenlabelsiertes Signal als Rohbeobachtung im Global-Watch-Kontext festhalten.", Intents: []string{"signal festhalten", "beobachtung festhalten", "lage festhalten", "notiere als beobachtung"}},
	{ID: "global_watch_briefing_schedule", Tool: "global_watch_schedule_briefing", Description: "Wiederkehrende lokale Global-Watch-Berichte einrichten (approval-gebunden).", Intents: []string{"regelmäßige berichte", "regelmaessige berichte", "briefing zeitplan", "tägliches briefing", "taegliches briefing"}},
	{ID: "osint_feed", Tool: "osint_add_custom_feed", Description: "Eine neue, operatorfreigegebene oeffentliche HTTPS-Quelle aufnehmen.", Intents: []string{"neue quelle aufnehmen", "feed hinzufügen", "feed hinzufuegen", "quelle hinzufügen"}},
	{ID: "osint_briefing_prompt", Tool: "osint_set_briefing_prompt", Description: "Den Systemprompt fuer OSINT-Briefings setzen.", Intents: []string{"briefing prompt setzen", "briefing prompt ändern", "briefing prompt aendern"}},
	{ID: "file_restore", Tool: "fs_restore_snapshot", Description: "Eine Schreiboperation ueber den Datei-Snapshot zuruecknehmen.", Intents: []string{"stelle die datei wieder her", "wiederherstellen", "rückgängig machen", "rueckgaengig machen", "snapshot wiederherstellen", "undo"}},

	// ── SHADOW OSINT ─────────────────────────────────────────────────
	{ID: "shadow_read", Tool: "shadow_osint_read", Description: "Den versiegelten SHADOW-Zustand lesen: status, buffer, reports, regions, sources.", Intents: []string{"shadow", "shadow osint", "schatten osint", "shadow-lage"}, Mandatory: true},
	{ID: "shadow_collect", Tool: "shadow_osint_collect", Description: "Einen begrenzten SHADOW-Erfassungslauf ueber die freigegebenen Quellen ausfuehren.", Intents: []string{"shadow sammeln", "shadow erfassen", "shadow collect", "shadow quellen abrufen"}},
	{ID: "shadow_analyze", Tool: "shadow_osint_analyze", Description: "Einen SHADOW-Analyselauf starten und das Dossier versiegeln.", Intents: []string{"shadow analyse", "shadow analysieren", "shadow dossier"}},

	// ── GEOINT ───────────────────────────────────────────────────────
	{ID: "geo_focus", Tool: "geo_focus", Description: "Die Karte auf eine Koordinate oder Region ausrichten.", Intents: []string{"karte fokussieren", "auf der karte zeigen", "geo fokus", "globus fokussieren"}},
	{ID: "geo_contacts", Tool: "geo_contacts_nearest", Description: "Erreichbare Kontakte nahe einer Position finden.", Intents: []string{"kontakte in der nähe", "kontakte in der naehe", "nearby contacts", "wer ist in der nähe"}},
	{ID: "geo_track", Tool: "geo_track", Description: "Eine Objektspur auf der Karte darstellen.", Intents: []string{"spur", "track", "flugbahn", "verfolge"}},
	{ID: "geo_layer", Tool: "geo_layer_enable", Description: "Eine GEOINT-Ebene ein- oder ausblenden.", Intents: []string{"ebene", "layer", "kartenebene"}},
	{ID: "geo_correlate", Tool: "geo_correlate", Description: "Geodaten und Intelligence-Ereignisse korrelieren.", Intents: []string{"korrelier", "correlate"}},
	{ID: "geo_cctv", Tool: "geo_cctv_lookup", Description: "Oeffentliche Verkehrskameras nahe einer Position finden.", Intents: []string{"kamera", "cctv", "verkehrskamera"}},

	// ── Repository and host work ─────────────────────────────────────
	{ID: "filesystem", Tool: "fs_list_dir", Description: "Ordner und Quellworkspaces durch den Pfad-Jail inspizieren.", Intents: []string{"ordner", "verzeichnis", "workspace", "dateien", "datei lesen"}},
	{ID: "code_read", Tool: "fs_read_file", Description: "Eine einzelne Datei im erlaubten Arbeitsbereich lesen.", Intents: []string{"lese die datei", "datei anzeigen", "zeig mir die datei", "read file"}},
	{ID: "code_write", Tool: "fs_write_file", Description: "Eine Datei im erlaubten Arbeitsbereich schreiben oder ersetzen.", Intents: []string{"schreibe die datei", "erstelle die datei", "neue datei", "implementier"}},
	{ID: "code_replace", Tool: "fs_replace_file_content", Description: "Einen gezielten Ausschnitt einer Datei ersetzen (Minimum-Effective-Dose-Patch).", Intents: []string{"ersetze in", "replace in", "patch", "refactor", "ändere die datei", "aendere die datei"}},
	{ID: "code_mount", Tool: "fs_mount_folder", Description: "Einen absoluten Ordner ausserhalb des VGT-Workspace zeitlich begrenzt freigeben.", Intents: []string{"mounte", "binde ordner ein", "zugriff auf laufwerk", "ordner freigeben"}},
	{ID: "code_cartography", Tool: "code_cartography", Description: "Eine vollstaendige Architekturkarte eines Quellbaums als Markdown-Report erzeugen.", Intents: []string{"kartografie", "cartography", "architekturkarte", "code map"}, Mandatory: true},
	{ID: "code_exec", Tool: "sys_exec_cmd", Description: "Ein dediziertes, freigegebenes Executable ohne Shell mit getrennten Argumenten ausfuehren.", Intents: []string{"build", "kompilier", "go test", "npm test", "führe aus", "fuehre aus", "terminal", "git status", "git diff"}},

	// ── Web and sources ──────────────────────────────────────────────
	// Reading a named page and exploring a site are separate capabilities because
	// they spend very different budgets: one retrieves what the operator pointed at,
	// the other decides for itself what to read next. Both intents spell the umlaut
	// forms, because the objective normaliser accepts either.
	{ID: "web_fetch", Tool: "web_fetch", Description: "Eine oder mehrere oeffentliche URLs abrufen und den Inhalt extrahieren.", Intents: []string{"analysiere diese url", "analysiere die url", "diese url", "diese webseite", "diese seite", "rufe die url ab", "url abrufen", "webseite abrufen", "seite abrufen", "lies die seite", "lies diese seite", "fetch url", "vergleiche diese webseiten", "vergleiche die seiten", "vergleiche diese seiten", "link oeffnen", "link öffnen"}},
	{ID: "web_research", Tool: "web_research", Description: "Von einer Startseite aus begrenzt deren Unterseiten verfolgen und Inhalte sammeln.", Intents: []string{"sammle von dieser website", "sammle von der website", "recherchiere auf", "recherchiere die website", "unterseiten", "crawl", "dokumentation lesen", "lies die dokumentation", "website analysieren", "seite und unterseiten"}},
}

func capabilitiesForObjective(objective string, sphereActive bool) []RuntimeCapability {
	text := normalizeAgentObjective(objective)
	selected := make([]RuntimeCapability, 0, 8)
	seen := make(map[string]bool)
	for _, capability := range runtimeCapabilities {
		if seen[capability.Tool] || !containsAny(text, capability.Intents...) {
			continue
		}
		if !capabilityApplies(capability.ID, text, sphereActive) {
			continue
		}
		seen[capability.Tool] = true
		selected = append(selected, capability)
	}
	return selected
}

// capabilityApplies applies the domain guards that keep intent matching honest.
// A keyword match alone never authorizes a capability: navigation is not an
// intelligence query, a hazard query is not ordinary news, and a draft is
// neither a read nor a send.
func capabilityApplies(id, text string, sphereActive bool) bool {
	switch id {
	case "writer":
		return sphereActive
	case "ui_navigation":
		return requestsUINavigation(text)
	case "global_watch":
		return objectiveRequestsGlobalWatch(text) && !objectiveRequestsNaturalHazards(text) && !objectiveRequestsShadowControl(text)
	case "natural_hazards":
		return objectiveRequestsNaturalHazards(text)
	case "mail_read", "mail_detail":
		return objectiveRequestsMailRead(text)
	case "mail_manage":
		return objectiveRequestsMailRead(text) && containsAny(text, "sortier", "verschieb", "ordner erstell", "ordner anleg", "spam ordner")
	case "mail_send":
		return objectiveRequestsMailSend(text)
	case "market":
		return !objectiveMentionsCryptoOnly(text)
	case "sphere_travel", "sphere_planner", "sphere_research", "sphere_doc_change", "sphere_send_to", "sphere_link":
		return objectiveRequestsSphereMutation(text)
	default:
		return true
	}
}

// sphereMutationVerbs are the explicit action verbs that turn a topical mention
// of a Sphere domain into a mutation request. Without one of them "Was kostet
// ein Flug nach Tokio?" must not create a trip, and "Welche Reiseziele sind
// beliebt?" must not create a plan.
var sphereMutationVerbs = []string{
	"erstelle", "erstell", "lege an", "leg an", "anlegen", "plane", "planen",
	"füge hinzu", "fuege hinzu", "hinzufügen", "speichere", "speicher", "sichere",
	"übertrage", "uebertrage", "übertrag", "sende an", "verschiebe", "buche",
	"verknüpfe", "verknuepfe", "verlinke", "verbinde", "setze beziehung",
	"organisiere", "aktualisiere", "aktualisier", "übernimm", "uebernimm",
	"trage ein", "eintragen", "hinzufuegen", "create", "add ", "save ", "book ",
	"schreibe", "schreib", "verfasse", "formuliere", "korrigiere", "ändere", "aendere",
}

func objectiveRequestsSphereMutation(text string) bool {
	return containsAny(text, sphereMutationVerbs...)
}

// objectiveMentionsCryptoOnly keeps the generic market lookup reserved for
// explicit value questions; an incidental mention of "kurs" in another context
// must not force a market tool call.
func objectiveMentionsCryptoOnly(text string) bool {
	return containsAny(text, "wechselkurs", "sprachkurs", "kursplan")
}

// objectiveRequestsShadowControl reports whether the objective names the SHADOW
// OSINT domain and nothing that belongs to the unified world-news context. The
// runtime routes such a request to the cross-domain operator profile, because
// the read-only situational profile must not collect or analyse.
func objectiveRequestsShadowControl(objective string) bool {
	text := normalizeAgentObjective(objective)
	if !containsAny(text, "shadow", "schatten osint", "shadow-lage") {
		return false
	}
	return !containsAny(text,
		"weltlage", "nachrichtenlage", "global watch", "lagebriefing", "geopolit",
		"aktuelle news", "weltgeschehen", "weltweit", "globale lage")
}

// capabilityEffects returns the mandatory, verified effects of an objective.
func capabilityEffects(objective string, sphereActive bool) []string {
	capabilities := capabilitiesForObjective(objective, sphereActive)
	effects := make([]string, 0, len(capabilities))
	for _, capability := range capabilities {
		if capability.Mandatory {
			effects = append(effects, capability.Tool)
		}
	}
	return uniqueStrings(effects)
}

// capabilityRoutes renders the objective-specific capability routes for the
// orchestrator prompt. It is the machine-readable answer to "what can I do".
func runtimeCapabilityContract(objective string, sphereActive bool, profileID ...string) string {
	capabilities := capabilitiesForObjective(objective, sphereActive)
	profile := ""
	if len(profileID) > 0 {
		profile = strings.TrimSpace(profileID[0])
	}
	if profile == "global_watch_operator" {
		capabilities = ensureCapability(capabilities, "global_watch")
	}
	// A route the profile cannot execute is not a route: it is an invitation to a
	// capability denial. The policy engine refuses such a call and, by design, a
	// capability violation fails the run rather than becoming an observation — so
	// advertising it leads the model straight into a dead end mid-task. The prompt
	// must offer only what the run's authority actually covers.
	capabilities = routesTheProfileCanExecute(capabilities, profile)
	if len(capabilities) == 0 && profile == "" {
		return ""
	}
	var builder strings.Builder
	if len(capabilities) > 0 {
		builder.WriteString("\n\nAETHEL RUNTIME CAPABILITY ROUTES FOR THIS OBJECTIVE:\n")
		for _, capability := range capabilities {
			marker := ""
			if capability.Mandatory {
				marker = " [VERIFIED EFFECT REQUIRED]"
			}
			builder.WriteString(fmt.Sprintf("- %s => %s: %s%s\n", capability.ID, capability.Tool, capability.Description, marker))
		}
	}
	if baseline := profileCapabilitySummary(profile); baseline != "" {
		builder.WriteString(baseline)
	}
	if builder.Len() == 0 {
		return ""
	}
	builder.WriteString("Use native tool_calls only. A route is complete only after its matching tool result is verified. ")
	builder.WriteString("A tool error is an observation: read it, adapt, and continue the objective instead of stopping.")
	return builder.String()
}

func ensureCapability(capabilities []RuntimeCapability, id string) []RuntimeCapability {
	for _, capability := range capabilities {
		if capability.ID == id {
			return capabilities
		}
	}
	for _, capability := range runtimeCapabilities {
		if capability.ID == id {
			return append(capabilities, capability)
		}
	}
	return capabilities
}

// profileCapabilitySummary states the cross-domain authority of the active
// profile. It is advisory text: the execution layer enforces the boundary.
func profileCapabilitySummary(profileID string) string {
	switch profileID {
	case "aethel_runtime":
		return "OPERATOR AUTHORITY: This profile may steer every Aethel domain from chat — Global Watch, Sphere (Writer, Travel, Planner, Research), SHADOW OSINT, unified Intelligence, OSINT cases, GEOINT, the internal browser, mail, media, memory and the local workspace. Ask for the exact tool you need; do not claim an effect without its verified tool result.\n"
	case "sphere_workspace":
		return "OPERATOR AUTHORITY: This profile works inside the Sphere workspace with writer, travel, planner, research, delivery, market and media control, plus full Global Watch, SHADOW OSINT and Intelligence access and Aethel view navigation.\n"
	case "global_watch_operator":
		return "OPERATOR AUTHORITY: Read-only situational authority. Global Watch, unified Intelligence, weather and market lookups. Report raw observation, inference and verified finding separately.\n"
	case "developer":
		return "OPERATOR AUTHORITY: Repository work inside explicit workspaces plus full Aethel control including Global Watch, Sphere, SHADOW OSINT and Intelligence.\n"
	default:
		return ""
	}
}

// toolAllowlistForRun minimizes schema exposure per inference. Policy remains
// the authoritative execution boundary; this list reduces provider confusion,
// prompt size and accidental calls to unrelated capabilities.
func toolAllowlistForRun(run AgentRun) []string {
	tools := append([]string(nil), requiredExecutionEffects(run)...)
	for _, capability := range capabilitiesForObjective(run.Objective, run.SphereActive) {
		tools = append(tools, capability.Tool)
	}
	tools = append(tools, profileToolBaseline(run.ProfileID)...)
	// The objective-derived contributions above are computed without regard to the
	// profile, so they can name a tool the run may not call. The model is offered this
	// list as callable, and a capability denial fails the run by design — so offering an
	// unreachable tool is offering a button that stops the task when pressed.
	//
	// This is not only the chat's problem. The chat's own runs go through
	// ResolveChatAgentProfile, which keeps the list consistent; delegation builds a child
	// run from a closed profile set with an objective taken from arbitrary model text,
	// and a scheduled task carries whatever profile it was stored with. Those paths never
	// consult the resolver, so the list has to be honest on its own.
	return toolsTheProfileCanExecute(uniqueStrings(tools), run.ProfileID)
}

// toolCapabilityProbes are argument shapes used to ask the scanner what a tool needs.
// A tool whose capability depends on its arguments must not be dropped because one probe
// happened to report a capability the profile lacks; it is dropped only when no probe
// yields one the profile holds.
var toolCapabilityProbes = []string{
	`{}`,
	`{"path":"probe.txt"}`,
	`{"query":"probe"}`,
	`{"url":"https://example.invalid/"}`,
	`{"action":"open"}`,
}

// toolsTheProfileCanExecute drops every tool the profile cannot call under any probed
// argument shape. An unmapped tool is gated by its risk level instead and is kept.
func toolsTheProfileCanExecute(tools []string, profileID string) []string {
	if strings.TrimSpace(profileID) == "" {
		return tools
	}
	held := make(map[security.Capability]bool, len(ProfileCapabilities(profileID)))
	for _, capability := range ProfileCapabilities(profileID) {
		held[capability] = true
	}
	if len(held) == 0 {
		return tools
	}
	filtered := make([]string, 0, len(tools))
	for _, tool := range tools {
		if toolExecutableByProfile(tool, held) {
			filtered = append(filtered, tool)
		}
	}
	return filtered
}

// toolExecutableByProfile reports whether any probed argument shape maps the tool onto a
// capability the profile holds.
func toolExecutableByProfile(tool string, held map[security.Capability]bool) bool {
	for _, probe := range toolCapabilityProbes {
		capability := effectCapabilityGuard.Scan(tool, probe).Capability
		if capability == "" || held[capability] {
			return true
		}
	}
	return false
}

// CapabilityEffects exposes the mandatory, verified effects of an objective. Transport
// layers and composition tests use it to check that the profile a request resolves to can
// actually satisfy what the request requires.
func CapabilityEffects(objective string, sphereActive bool) []string {
	return capabilityEffects(objective, sphereActive)
}

// CapabilityRoutes exposes every tool an objective matched, mandatory or merely
// suggested. The prompt offers these as routes, so the profile a request resolves to has
// to be able to execute all of them — a suggested route the profile cannot use is an
// invitation to a capability denial, which fails the run by design.
func CapabilityRoutes(objective string, sphereActive bool) []string {
	routes := []string{}
	for _, capability := range capabilitiesForObjective(objective, sphereActive) {
		if strings.TrimSpace(capability.Tool) != "" {
			routes = append(routes, capability.Tool)
		}
	}
	return uniqueStrings(routes)
}

// ProfileToolBaseline exposes the least-privilege cross-domain surface of a
// profile. Transport layers must use it instead of maintaining their own tool
// list: a duplicated list silently drifts and removes authority the profile was
// granted, which is exactly how Sphere Travel, Planner and Research became
// unreachable from Sphere mode.
func ProfileToolBaseline(profileID string) []string {
	return profileToolBaseline(profileID)
}

// CatalogTools returns every tool name the capability catalog can route to.
// Composition tests use it to prove that no advertised capability is missing
// from the registered tool surface.
func CatalogTools() []string {
	tools := make([]string, 0, len(runtimeCapabilities))
	for _, capability := range runtimeCapabilities {
		tools = append(tools, capability.Tool)
	}
	return uniqueStrings(tools)
}

// ProfileBaselines returns the advertised tool baseline of every profile.
func ProfileBaselines() map[string][]string {
	profiles := defaultAgentProfiles()
	result := make(map[string][]string, len(profiles))
	for id := range profiles {
		if baseline := profileToolBaseline(id); len(baseline) > 0 {
			result[id] = baseline
		}
	}
	return result
}

// DelegatableProfiles returns the closed set of profiles a sub-agent may hold.
func DelegatableProfiles() []string {
	ids := make([]string, 0, len(delegatableProfiles))
	for id := range delegatableProfiles {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ProfileCapabilities returns the least-privilege capability boundary of a
// named profile. Transport and policy layers use it to verify that an
// advertised tool is actually executable by that profile.
func ProfileCapabilities(profileID string) []security.Capability {
	profile, ok := defaultAgentProfiles()[profileID]
	if !ok {
		return nil
	}
	return append([]security.Capability(nil), profile.AllowedCapabilities...)
}
