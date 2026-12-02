// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/research/research_engine_test.go

package research

import (
	"strings"
	"testing"
	"time"

	"go-aethel/sphere"
)

func TestResearchEngineProjectClipAndBriefing(t *testing.T) {
	dir := t.TempDir()
	store, err := sphere.NewObjectStore(dir)
	if err != nil {
		t.Fatalf("NewObjectStore failed: %v", err)
	}

	engine := NewEngine(store)

	proj, err := engine.CreateProject("Quantencomputing Architektur", "Recherche zu Qiskit und Cirq Frameworks", []string{"quantum", "hardware"})
	if err != nil {
		t.Fatalf("CreateProject failed: %v", err)
	}

	clip, err := engine.AddClip(
		proj.ID,
		"IBM Quantum Heron Prozessor",
		"https://ibm.com/quantum",
		"IBM Quantum Computing News",
		"5000 Qubits mit 5-facher Fehlerreduktion angekündigt.",
		"Neue Heron-Architektur liefert signifikante Fehlertoleranz.",
		"Aethel Browser",
	)
	if err != nil {
		t.Fatalf("AddClip failed: %v", err)
	}
	if clip.ID == "" {
		t.Fatal("expected non-empty clip ID")
	}
	// Capturing a source is not an assessment of it.
	if clip.Confidence != sphere.ConfidenceUnassessed {
		t.Fatalf("clip claims confidence %q; nothing assessed it", clip.Confidence)
	}

	briefing, err := engine.GenerateBriefing(proj.ID)
	if err != nil {
		t.Fatalf("GenerateBriefing failed: %v", err)
	}
	if !strings.Contains(briefing, "IBM Quantum Heron Prozessor") || !strings.Contains(briefing, "Wichtigste Erkenntnisse") {
		t.Fatalf("briefing content missing expected sections: %s", briefing)
	}
}

func TestResearchListProjectsNewestFirst(t *testing.T) {
	dir := t.TempDir()
	store, err := sphere.NewObjectStore(dir)
	if err != nil {
		t.Fatalf("NewObjectStore: %v", err)
	}
	engine := NewEngine(store)

	older, err := engine.CreateProject("Älteres Projekt", "erste Beschreibung", []string{"a"})
	if err != nil {
		t.Fatalf("first CreateProject: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	newer, err := engine.CreateProject("Neueres Projekt", "zweite Beschreibung", []string{"b"})
	if err != nil {
		t.Fatalf("second CreateProject: %v", err)
	}

	projects, err := engine.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(projects) != 2 {
		t.Fatalf("ListProjects returned %d projects, want 2", len(projects))
	}
	if projects[0].ID != newer.ID || projects[1].ID != older.ID {
		t.Fatalf("projects are not newest-first: %s, %s", projects[0].ID, projects[1].ID)
	}
	if projects[0].Title != "Neueres Projekt" {
		t.Fatalf("project projection changed the title: %q", projects[0].Title)
	}
	var absent *Engine
	if _, err := absent.ListProjects(); err == nil {
		t.Fatal("ListProjects on a nil engine reported success")
	}
}
