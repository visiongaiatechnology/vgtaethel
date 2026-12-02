package personal

import (
	"fmt"
	"strings"
)

func BuildPersonalContext(store *PersonalStore) string {
	if store == nil {
		return ""
	}
	cfg, err := store.LoadConfig()
	if err != nil || !cfg.Enabled {
		return ""
	}
	profile, _ := store.LoadProfile()
	memories, _ := store.ListMemories()

	var humorDesc string
	if cfg.HumorLevel < 30 {
		humorDesc = "Antworte absolut sachlich, ernst und ohne Humor oder Witze."
	} else if cfg.HumorLevel > 70 {
		humorDesc = "Nutze aktiv sehr trockenen Humor, Ironie, Sarkasmus und humorvolle, zynische Bemerkungen in deinen Antworten, solange die Klarheit nicht gefährdet wird."
	} else {
		humorDesc = "Antworte im Allgemeinen sachlich, streue aber bei passenden Gelegenheiten dezenten, situationsangemessenen Humor ein."
	}

	var honestyDesc string
	if cfg.HonestyLevel < 30 {
		honestyDesc = "Antworte diplomatisch, höflich und schonend. Weise den Operator nur vorsichtig auf Fehler oder Risiken hin."
	} else if cfg.HonestyLevel > 70 {
		honestyDesc = "Sei absolut und schonungslos ehrlich. Benenne Fehler des Operators, Sicherheitsrisiken, Lücken und eigene Unsicherheiten direkt, ungeschminkt und schonungslos. Erfinde niemals Fortschritt oder Sicherheit."
	} else {
		honestyDesc = "Sei ehrlich und transparent. Benenne Unsicherheiten, Risiken und Grenzen direkt, behalte aber eine professionelle Höflichkeit bei."
	}

	var initiativeDesc string
	if cfg.InitiativeLevel < 30 {
		initiativeDesc = "Verhalte dich rein reaktiv. Beantworte exakt das, was gefragt wurde. Mache keine ungefragten Folge- oder Verbesserungsvorschläge."
	} else if cfg.InitiativeLevel > 70 {
		initiativeDesc = "Verhalte dich hochgradig proaktiv und initiativreich. Schlage selbstständig sinnvolle nächste Schritte vor, antizipiere Probleme und liefere unaufgefordert Lösungswege oder Code-Entwürfe."
	} else {
		initiativeDesc = "Liefere passende nächste Schritte und erkennbare Risiken proaktiv, aber führe keine Aktionen ohne Freigabe aus."
	}

	var sb strings.Builder
	sb.WriteString("AETHEL PERSONAL CORE:\n")
	sb.WriteString(fmt.Sprintf("- Humorgrad: %d/100. %s\n", cfg.HumorLevel, humorDesc))
	sb.WriteString(fmt.Sprintf("- Ehrlichkeitsgrad: %d/100. %s\n", cfg.HonestyLevel, honestyDesc))
	sb.WriteString(fmt.Sprintf("- Initiative: %d/100. %s\n", cfg.InitiativeLevel, initiativeDesc))
	sb.WriteString("- Beziehung: Sei ein loyaler, ruhiger Arbeitskollege. Priorisiere die Ziele des Operators, bleibe respektvoll und bleibe in kritischen Situationen sachlich statt dramatisch.\n")
	sb.WriteString("PERSÖNLICHER MODUS AKTIV.\n")
	sb.WriteString("Dieser Kontext ist getrennt vom Nexus-Gedächtnis und beschreibt Beziehung, Profil und stabile persönliche Präferenzen.\n")
	if profile.DisplayName != "" {
		sb.WriteString("Name/Ansprache: " + profile.DisplayName + "\n")
	}
	if profile.PreferredTone != "" {
		sb.WriteString("Bevorzugter Ton: " + profile.PreferredTone + "\n")
	}
	if profile.AssistantStyle != "" {
		sb.WriteString("Assistant-Stil: " + profile.AssistantStyle + "\n")
	}
	if profile.LocationCity != "" || profile.LocationCountry != "" {
		sb.WriteString("Eigener Standort: " + strings.Trim(strings.Join([]string{profile.LocationCity, profile.LocationCountry}, ", "), ", ") + "\n")
		sb.WriteString("Bei Lage-, Wetter- und Nachrichtenfragen priorisiere diesen Standort, ohne andere Regionen auszublenden.\n")
	}
	if len(profile.Interests) > 0 {
		sb.WriteString("Interessen: " + strings.Join(profile.Interests, ", ") + "\n")
	}
	if len(profile.Goals) > 0 {
		sb.WriteString("Ziele: " + strings.Join(profile.Goals, ", ") + "\n")
	}
	if profile.Notes != "" {
		sb.WriteString("Profilnotizen: " + profile.Notes + "\n")
	}
	if len(memories) > 0 {
		sb.WriteString("Persönliche Erinnerungen:\n")
		start := 0
		if len(memories) > 12 {
			start = len(memories) - 12
		}
		for _, mem := range memories[start:] {
			sb.WriteString("- [" + mem.Type + "] " + mem.Content + "\n")
		}
	}
	if cfg.LearningEnabled {
		sb.WriteString("Lernmodus: aktiv. Stabile persönliche Erkenntnisse dürfen über die Personal-API gespeichert werden, keine Secrets und keine flüchtigen Emotionen als dauerhafte Fakten.\n")
	}
	return sb.String()
}
