// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/handlers/sphere_commands.go
// Purpose: Registration of the deterministic Sphere commands (SPH-014 backend actions).
//
// Every command here wraps a service that already existed. The point is not new capability but
// one validated entry point: the UI palette, the sidecar and (later) an agent tool dispatch the
// same command ID with the same parameter names and get the same persisted object, instead of
// each path re-implementing the call with its own defaults.

package handlers

import (
	"context"
	"fmt"
	"strings"

	"go-aethel/sphere"
	"go-aethel/sphere/documents"
	"go-aethel/sphere/planner"
	"go-aethel/sphere/research"
	"go-aethel/sphere/travel"
)

// registerSphereCommands adds the built-in command set to the kernel router.
//
// Manifests name these IDs in their Commands field, so a manifest cannot advertise an action
// the router does not have: registerSphereApps runs first and the test
// TestEveryManifestCommandIsRegistered asserts the two lists agree.
func registerSphereCommands(
	kernel *sphere.Kernel,
	documentsEngine *documents.Engine,
	plannerEngine *planner.Engine,
	researchEngine *research.Engine,
	travelEngine *travel.Engine,
	service *sphere.Service,
) error {
	router := kernel.Commands()

	register := func(command sphere.Command) error {
		if err := router.Register(command); err != nil {
			return err
		}
		return nil
	}

	commands := []sphere.Command{
		{
			ID: "sphere.document.create", Title: "Neues Dokument", AppID: "writer",
			Description: "Legt ein persistentes Dokument an und gibt seine ID zurück.",
			Capability:  "document.write",
			Params: []sphere.CommandParam{
				{Name: "title", Type: "string", Description: "Titel des Dokuments", Required: true},
				{Name: "content", Type: "string", Description: "Optionale anfängliche HTML-Inhalte"},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if documentsEngine == nil {
					return sphere.CommandResult{}, fmt.Errorf("document engine is not initialised")
				}
				document, err := documentsEngine.CreateDocument(
					strings.TrimSpace(req.Params["title"]),
					req.Params["content"],
					operatorActor(req.Actor),
				)
				if err != nil {
					return sphere.CommandResult{}, err
				}
				return sphere.CommandResult{
					ObjectID: document.ID,
					Message:  "Dokument angelegt",
				}, nil
			},
		},
		{
			ID: "sphere.plan.create", Title: "Neuer Plan", AppID: "planner",
			Description: "Legt einen Plan mit Ziel an.",
			Capability:  "planner.write",
			Params: []sphere.CommandParam{
				{Name: "title", Type: "string", Description: "Planname", Required: true},
				{Name: "objective", Type: "string", Description: "Ziel des Plans"},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if plannerEngine == nil {
					return sphere.CommandResult{}, fmt.Errorf("planner engine is not initialised")
				}
				plan, err := plannerEngine.CreatePlan(&sphere.PlanObject{
					Title:     strings.TrimSpace(req.Params["title"]),
					Objective: strings.TrimSpace(req.Params["objective"]),
				})
				if err != nil {
					return sphere.CommandResult{}, err
				}
				return sphere.CommandResult{ObjectID: plan.ID, Message: "Plan angelegt"}, nil
			},
		},
		{
			ID: "sphere.research.project.create", Title: "Neues Research-Projekt", AppID: "research",
			Description: "Eröffnet ein Research-Projekt für Quellen und Evidence.",
			Capability:  "research.write",
			Params: []sphere.CommandParam{
				{Name: "title", Type: "string", Description: "Projekttitel", Required: true},
				{Name: "description", Type: "string", Description: "Kurzbeschreibung"},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if researchEngine == nil {
					return sphere.CommandResult{}, fmt.Errorf("research engine is not initialised")
				}
				project, err := researchEngine.CreateProject(
					strings.TrimSpace(req.Params["title"]),
					strings.TrimSpace(req.Params["description"]),
					nil,
				)
				if err != nil {
					return sphere.CommandResult{}, err
				}
				return sphere.CommandResult{ObjectID: project.ID, Message: "Research-Projekt angelegt"}, nil
			},
		},
		{
			ID: "sphere.research.clip.add", Title: "Quelle als Evidence erfassen", AppID: "research",
			Description: "Fügt einem Research-Projekt einen belegten Auszug hinzu.",
			Capability:  "research.write",
			Params: []sphere.CommandParam{
				{Name: "project_id", Type: "string", Description: "ID des Research-Projekts", Required: true},
				{Name: "text", Type: "string", Description: "Exzerpt aus der Quelle", Required: true},
				{Name: "title", Type: "string", Description: "Titel des Auszugs"},
				{Name: "source_url", Type: "string", Description: "URL der Quelle"},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if researchEngine == nil {
					return sphere.CommandResult{}, fmt.Errorf("research engine is not initialised")
				}
				item, err := researchEngine.AddClip(
					strings.TrimSpace(req.Params["project_id"]),
					strings.TrimSpace(req.Params["title"]),
					strings.TrimSpace(req.Params["source_url"]),
					"",
					req.Params["text"],
					"",
					operatorActor(req.Actor),
				)
				if err != nil {
					return sphere.CommandResult{}, err
				}
				return sphere.CommandResult{ObjectID: item.ID, Message: "Evidence erfasst"}, nil
			},
		},
		{
			ID: "sphere.trip.create", Title: "Neue Reise", AppID: "travel",
			Description: "Legt ein Reise-Projekt an. Ohne Daten bleibt es ein leerer Entwurf.",
			Capability:  "travel.write",
			Params: []sphere.CommandParam{
				{Name: "title", Type: "string", Description: "Reisetitel", Required: true},
				{Name: "destination", Type: "string", Description: "Ziel", Required: true},
				{Name: "start_date", Type: "string", Description: "Startdatum YYYY-MM-DD"},
				{Name: "end_date", Type: "string", Description: "Enddatum YYYY-MM-DD"},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if travelEngine == nil {
					return sphere.CommandResult{}, fmt.Errorf("travel engine is not initialised")
				}
				trip, err := travelEngine.CreateTrip(&sphere.TripObject{
					Title:       strings.TrimSpace(req.Params["title"]),
					Destination: strings.TrimSpace(req.Params["destination"]),
					StartDate:   strings.TrimSpace(req.Params["start_date"]),
					EndDate:     strings.TrimSpace(req.Params["end_date"]),
				})
				if err != nil {
					return sphere.CommandResult{}, err
				}
				return sphere.CommandResult{ObjectID: trip.ID, Message: "Reise angelegt"}, nil
			},
		},
		{
			ID: "sphere.object.delete", Title: "Objekt in den Papierkorb", AppID: "",
			Description: "Markiert ein Sphere-Objekt als gelöscht. Wiederherstellen bleibt möglich.",
			Capability:  "object.write",
			Params: []sphere.CommandParam{
				{Name: "id", Type: "string", Description: "Objekt-ID", Required: true},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if service == nil {
					return sphere.CommandResult{}, fmt.Errorf("sphere service is not initialised")
				}
				deleted, err := service.GetStore().Delete(strings.TrimSpace(req.Params["id"]))
				if err != nil {
					return sphere.CommandResult{}, err
				}
				if !deleted {
					return sphere.CommandResult{}, fmt.Errorf("object %q not found or already deleted", req.Params["id"])
				}
				return sphere.CommandResult{ObjectID: req.Params["id"], Message: "Objekt gelöscht"}, nil
			},
		},
		{
			ID: "sphere.object.restore", Title: "Objekt wiederherstellen", AppID: "",
			Description: "Hebt die Löschmarkierung eines Sphere-Objekts auf.",
			Capability:  "object.write",
			Params: []sphere.CommandParam{
				{Name: "id", Type: "string", Description: "Objekt-ID", Required: true},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if service == nil {
					return sphere.CommandResult{}, fmt.Errorf("sphere service is not initialised")
				}
				restored, err := service.GetStore().Restore(strings.TrimSpace(req.Params["id"]))
				if err != nil {
					return sphere.CommandResult{}, err
				}
				if !restored {
					return sphere.CommandResult{}, fmt.Errorf("object %q not found or not deleted", req.Params["id"])
				}
				return sphere.CommandResult{ObjectID: req.Params["id"], Message: "Objekt wiederhergestellt"}, nil
			},
		},
		{
			ID: "sphere.search", Title: "Workspace durchsuchen", AppID: "dashboard",
			Description: "Sucht Objekte nach Titel, Zusammenfassung und Tags.",
			Capability:  "object.read",
			ReadOnly:    true,
			Params: []sphere.CommandParam{
				{Name: "query", Type: "string", Description: "Suchbegriff", Required: true},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if service == nil {
					return sphere.CommandResult{}, fmt.Errorf("sphere service is not initialised")
				}
				objects := service.GetStore().Search(strings.TrimSpace(req.Params["query"]), 20)
				results := make([]map[string]interface{}, 0, len(objects))
				for _, object := range objects {
					results = append(results, map[string]interface{}{
						"id":      object.ID,
						"type":    string(object.Type),
						"title":   object.Title,
						"summary": object.Summary,
					})
				}
				return sphere.CommandResult{
					Message: fmt.Sprintf("%d Treffer", len(results)),
					Data:    map[string]interface{}{"count": len(results), "results": results},
				}, nil
			},
		},
		{
			ID: "sphere.send_to", Title: "An andere App senden", AppID: "aethel",
			Description: "Überträgt strukturierte Inhalte zwischen Sphere-Apps.",
			Capability:  "object.transfer",
			Params: []sphere.CommandParam{
				{Name: "target_app", Type: "string", Description: "writer, research, travel, planner", Required: true},
				{Name: "title", Type: "string", Description: "Titel des übertragenen Inhalts", Required: true},
				{Name: "content", Type: "string", Description: "Inhalt"},
				{Name: "object_id", Type: "string", Description: "ID eines bereits existierenden Zielobjekts"},
				{Name: "source_app", Type: "string", Description: "Herkunfts-App", Default: "aethel"},
			},
			Execute: func(_ context.Context, req sphere.CommandRequest) (sphere.CommandResult, error) {
				if service == nil {
					return sphere.CommandResult{}, fmt.Errorf("sphere service is not initialised")
				}
				object, err := service.DispatchSendTo(&sphere.SendToPayload{
					SourceApp: strings.TrimSpace(req.Params["source_app"]),
					TargetApp: strings.TrimSpace(req.Params["target_app"]),
					Title:     strings.TrimSpace(req.Params["title"]),
					Content:   req.Params["content"],
					ObjectID:  strings.TrimSpace(req.Params["object_id"]),
				})
				if err != nil {
					return sphere.CommandResult{}, err
				}
				return sphere.CommandResult{ObjectID: object.ID, Message: "Übertragen"}, nil
			},
		},
	}

	for _, command := range commands {
		if err := register(command); err != nil {
			return err
		}
	}
	return nil
}

// operatorActor normalises the recorded actor. An empty actor is the local operator UI, which
// is the only surface this router serves today; an agent caller passes its own name and that
// name is what the event log keeps.
func operatorActor(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return "OPERATOR"
	}
	return actor
}

// registerSphereApps installs the server-side manifests for the fifteen registered apps.
func registerSphereApps(kernel *sphere.Kernel) error {
	for _, manifest := range sphere.DefaultAppManifests() {
		if err := kernel.RegisterApp(manifest); err != nil {
			return err
		}
	}
	return nil
}
