package dashboard

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func okWidget(value, detail string) func() (SourceResult, error) {
	return func() (SourceResult, error) { return SourceResult{Value: value, Detail: detail}, nil }
}

func TestSnapshotAllSourcesOK(t *testing.T) {
	service := NewService(Sources{
		Travel: func() (SourceResult, error) {
			return SourceResult{Value: "Bilbao", Detail: "9 Tage", ObjectID: "TRIP-1"}, nil
		},
		Plans:    okWidget("Release", "42 %"),
		Research: okWidget("Lieferkette", "7 Quellen"),
		Runs:     okWidget("2 Runs", "1 aktiv"),
		Markets:  okWidget("BTC 61.234", "coingecko"),
		Weather: func(city string) (SourceResult, error) {
			return SourceResult{Value: "14.2 °C", Detail: city}, nil
		},
	})
	snapshot := service.Snapshot("Bilbao")

	if snapshot.Summary.Total != 6 || snapshot.Summary.OK != 6 {
		t.Fatalf("summary after all sources answered: %+v", snapshot.Summary)
	}
	if snapshot.Summary.UpdatedAt.IsZero() {
		t.Fatal("summary has no timestamp")
	}
	if snapshot.City != "Bilbao" {
		t.Fatalf("city was not echoed: %q", snapshot.City)
	}
	wantOrder := []string{"travel", "planner", "research", "runs", "markets", "weather"}
	if len(snapshot.Widgets) != len(wantOrder) {
		t.Fatalf("widget count = %d, want %d", len(snapshot.Widgets), len(wantOrder))
	}
	for index, id := range wantOrder {
		widget := snapshot.Widgets[index]
		if widget.ID != id {
			t.Fatalf("widget %d is %q, want %q (stable order)", index, widget.ID, id)
		}
		if widget.Status != StatusOK || widget.Value == "" || widget.UpdatedAt.IsZero() {
			t.Fatalf("widget %s is not a complete ok ViewModel: %+v", widget.ID, widget)
		}
		if widget.AppID == "" {
			t.Fatalf("widget %s carries no quick-action app id", widget.ID)
		}
	}
	// Only a widget backed by a stored entity may offer a deep link; a source without an
	// object id must leave the field empty rather than fabricate one.
	if snapshot.Widgets[0].ObjectID != "TRIP-1" {
		t.Fatalf("travel widget lost its entity id: %+v", snapshot.Widgets[0])
	}
	if snapshot.Widgets[2].ObjectID != "" {
		t.Fatalf("a source without an object id gained one: %+v", snapshot.Widgets[2])
	}
}

func TestSnapshotMixedStatesAndPanicContainment(t *testing.T) {
	weatherCity := ""
	service := NewService(Sources{
		Travel: func() (SourceResult, error) {
			return SourceResult{}, errors.New("trips: HTTP 503\nconnection refused")
		},
		Plans: func() (SourceResult, error) {
			return SourceResult{Value: "Kein Plan erfasst", Detail: "Lege einen Plan an.", Empty: true}, nil
		},
		Research: nil,
		Runs: func() (SourceResult, error) {
			panic("provider exploded")
		},
		Markets: okWidget("BTC 61.234", "coingecko"),
		Weather: func(city string) (SourceResult, error) {
			weatherCity = city
			return SourceResult{Value: "14.2 °C", Detail: "Bewölkt"}, nil
		},
	})
	snapshot := service.Snapshot("Lissabon")

	byID := make(map[string]Widget, len(snapshot.Widgets))
	for _, widget := range snapshot.Widgets {
		byID[widget.ID] = widget
	}
	if byID["travel"].Status != StatusError {
		t.Fatalf("travel status = %q, want error", byID["travel"].Status)
	}
	if strings.Contains(byID["travel"].Error, "\n") {
		t.Fatalf("error text still contains a newline: %q", byID["travel"].Error)
	}
	if byID["planner"].Status != StatusEmpty || byID["planner"].Value != "Kein Plan erfasst" {
		t.Fatalf("empty widget lost its honest state: %+v", byID["planner"])
	}
	if byID["research"].Status != StatusUnavailable {
		t.Fatalf("nil source status = %q, want unavailable", byID["research"].Status)
	}
	if byID["runs"].Status != StatusError || !strings.Contains(byID["runs"].Error, "panicked") {
		t.Fatalf("a panicking source did not become an error widget: %+v", byID["runs"])
	}
	if byID["markets"].Status != StatusOK {
		t.Fatalf("healthy source was affected by failures: %+v", byID["markets"])
	}
	if weatherCity != "Lissabon" {
		t.Fatalf("city did not reach the weather source: %q", weatherCity)
	}
	if snapshot.Summary.OK != 2 || snapshot.Summary.Empty != 1 || snapshot.Summary.Error != 2 || snapshot.Summary.Unavailable != 1 {
		t.Fatalf("summary counts are wrong: %+v", snapshot.Summary)
	}
}

func TestSnapshotNilServiceIsUnavailableNotAPanic(t *testing.T) {
	var service *Service
	snapshot := service.Snapshot("")
	if snapshot.Summary.Unavailable != 6 || snapshot.Summary.Total != 6 {
		t.Fatalf("nil service summary: %+v", snapshot.Summary)
	}
	for _, widget := range snapshot.Widgets {
		if widget.Status != StatusUnavailable {
			t.Fatalf("nil service widget %s = %q", widget.ID, widget.Status)
		}
	}
}

func TestBoundedError(t *testing.T) {
	long := strings.Repeat("x", 500)
	service := NewService(Sources{
		Travel: func() (SourceResult, error) { return SourceResult{}, errors.New(long) },
	})
	snapshot := service.Snapshot("")
	travel := snapshot.Widgets[0]
	if utf8.RuneCountInString(travel.Error) > 241 {
		t.Fatalf("error was not bounded: %d runes", utf8.RuneCountInString(travel.Error))
	}
	if !strings.HasSuffix(travel.Error, "…") {
		t.Fatalf("bounded error lost its truncation marker: %q", travel.Error)
	}
	// Regression from the fuzz campaign: control bytes are not whitespace, so strings.Fields
	// alone passed them through into the widget error.
	noise := boundedError("\x00\x01\x02 provider\x07 failed\r\nnext")
	if strings.ContainsAny(noise, "\x00\x01\x02\x07\r\n") {
		t.Fatalf("control noise survived the bounded error projection: %q", noise)
	}
	if strings.TrimSpace(noise) != noise || noise == "" {
		t.Fatalf("bounded error is not a clean single line: %q", noise)
	}
}
