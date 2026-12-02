// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/command_router_test.go
// Purpose: Tests for the central Sphere command plane (SPH-014).

package sphere

import (
	"context"
	"errors"
	"testing"
)

func testCommand() Command {
	return Command{
		ID:         "sphere.test.create",
		Title:      "Test create",
		AppID:      "writer",
		Capability: "document.write",
		Params: []CommandParam{
			{Name: "title", Type: "string", Required: true},
			{Name: "mode", Type: "string", Default: "draft"},
		},
		Execute: func(_ context.Context, req CommandRequest) (CommandResult, error) {
			return CommandResult{
				ObjectID: "DOC-" + req.Params["title"],
				Data:     map[string]interface{}{"mode": req.Params["mode"]},
			}, nil
		},
	}
}

func TestRegisterRejectsCommandsWithoutAuthorityOrExecutor(t *testing.T) {
	cases := map[string]Command{
		"missing id":         {ID: "", Title: "x", Capability: "c", Execute: func(context.Context, CommandRequest) (CommandResult, error) { return CommandResult{}, nil }},
		"missing title":      {ID: "x", Title: "", Capability: "c", Execute: func(context.Context, CommandRequest) (CommandResult, error) { return CommandResult{}, nil }},
		"missing capability": {ID: "x", Title: "x", Capability: ""},
		"missing executor":   {ID: "x", Title: "x", Capability: "c"},
	}
	for name, command := range cases {
		if name == "missing capability" {
			// The capability case needs an executor so it fails for the intended reason.
			command.Execute = func(context.Context, CommandRequest) (CommandResult, error) { return CommandResult{}, nil }
		}
		router := NewCommandRouter()
		if err := router.Register(command); err == nil {
			t.Fatalf("%s: Register accepted an unsafe command", name)
		}
	}
}

func TestRegisterRejectsDuplicateID(t *testing.T) {
	router := NewCommandRouter()
	if err := router.Register(testCommand()); err != nil {
		t.Fatalf("first registration failed: %v", err)
	}
	if err := router.Register(testCommand()); err == nil {
		t.Fatal("duplicate command ID was accepted and would silently replace the first")
	}
}

func TestDispatchAppliesDefaultsAndCompletesTheResult(t *testing.T) {
	router := NewCommandRouter()
	if err := router.Register(testCommand()); err != nil {
		t.Fatalf("register: %v", err)
	}

	result, err := router.Dispatch(context.Background(), CommandRequest{
		CommandID: "sphere.test.create",
		Params:    map[string]string{"title": "quartal"},
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if result.ObjectID != "DOC-quartal" {
		t.Fatalf("object id = %q", result.ObjectID)
	}
	if result.Status != "ok" {
		t.Fatalf("status = %q, want ok", result.Status)
	}
	if result.CommandID != "sphere.test.create" {
		t.Fatalf("result command id = %q", result.CommandID)
	}
	if result.AppID != "writer" {
		t.Fatalf("result app id = %q, want writer", result.AppID)
	}
	if mode, _ := result.Data["mode"].(string); mode != "draft" {
		t.Fatalf("default parameter was not applied: mode = %q", mode)
	}
}

func TestDispatchClassifiesFailures(t *testing.T) {
	router := NewCommandRouter()
	if err := router.Register(testCommand()); err != nil {
		t.Fatalf("register: %v", err)
	}
	failing := testCommand()
	failing.ID = "sphere.test.fail"
	failing.Execute = func(context.Context, CommandRequest) (CommandResult, error) {
		return CommandResult{}, errors.New("engine refused")
	}
	if err := router.Register(failing); err != nil {
		t.Fatalf("register failing command: %v", err)
	}

	if _, err := router.Dispatch(context.Background(), CommandRequest{CommandID: "nope"}); !errors.Is(err, ErrUnknownCommand) {
		t.Fatalf("unknown command error = %v, want ErrUnknownCommand", err)
	}
	if _, err := router.Dispatch(context.Background(), CommandRequest{CommandID: "sphere.test.create"}); !errors.Is(err, ErrCommandParameter) {
		t.Fatalf("missing parameter error = %v, want ErrCommandParameter", err)
	}
	if _, err := router.Dispatch(context.Background(), CommandRequest{CommandID: "sphere.test.fail", Params: map[string]string{"title": "x"}}); !errors.Is(err, ErrCommandFailed) {
		t.Fatalf("executor failure error = %v, want ErrCommandFailed", err)
	}
}

func TestListIsSortedAndLookupFindsCommands(t *testing.T) {
	router := NewCommandRouter()
	second := testCommand()
	second.ID = "sphere.test.alpha"
	second.AppID = "travel"
	third := testCommand()
	third.ID = "sphere.test.beta"
	third.AppID = "travel"
	for _, command := range []Command{testCommand(), second, third} {
		if err := router.Register(command); err != nil {
			t.Fatalf("register: %v", err)
		}
	}

	listed := router.List()
	if len(listed) != 3 {
		t.Fatalf("listed %d commands, want 3", len(listed))
	}
	// travel sorts before writer, and inside travel alpha sorts before beta.
	if listed[0].ID != "sphere.test.alpha" || listed[1].ID != "sphere.test.beta" || listed[2].ID != "sphere.test.create" {
		t.Fatalf("unexpected order: %s, %s, %s", listed[0].ID, listed[1].ID, listed[2].ID)
	}
	if _, exists := router.Lookup("sphere.test.alpha"); !exists {
		t.Fatal("Lookup did not find a registered command")
	}
	if _, exists := router.Lookup("sphere.test.missing"); exists {
		t.Fatal("Lookup reported an unregistered command")
	}
}
