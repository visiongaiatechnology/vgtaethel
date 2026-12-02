// STATUS: DIAMANT VGT SUPREME
package main

// VOICE SUBSYSTEM CONTRACT
//
// These assertions live in the root package on purpose. The voice engine links
// against native sherpa-onnx libraries, and Windows resolves a loaded DLL
// relative to the process working directory. `go test ./voice/...` runs the
// binary from the voice directory and fails before the first test with
// STATUS_DLL_NOT_FOUND; the root package test binary runs from the module root,
// where the libraries live.
//
// The contract itself is about tolerance: the primary engine needs CGO and local
// model data, so the operator UI must still render the voice panel and explain
// why the engine is unavailable instead of panicking.

import (
	"strings"
	"testing"

	"go-aethel/voice"
)

func TestVoiceRegistryToleratesMissingPrimaryEngine(t *testing.T) {
	registry := voice.NewVoiceRegistry(nil)

	if voices := registry.GetAvailableVoices(); len(voices) != 0 {
		t.Fatalf("a registry without a primary engine reported voices: %+v", voices)
	}

	health := registry.GetHealthStatus()
	if health["status"] == nil {
		t.Fatal("health status is missing")
	}
	sherpa, ok := health["sherpa_local"].(map[string]interface{})
	if !ok {
		t.Fatalf("sherpa health is not a report: %+v", health["sherpa_local"])
	}
	if configured, _ := sherpa["configured"].(bool); configured {
		t.Fatal("an absent engine reported itself as configured")
	}
	if strings.Contains(strings.ToLower(health["status"].(string)), "online") {
		t.Fatalf("an absent engine reported ONLINE: %v", health["status"])
	}
	if available, _ := health["groq_whisper_available"].(bool); available {
		t.Fatal("transcription reported available without credentials")
	}
}

func TestVoiceRegistryFailsClosedWithoutAnyEngine(t *testing.T) {
	registry := voice.NewVoiceRegistry(nil)
	if _, _, err := registry.SynthesizeWithFallback("Hallo", "sherpa-de"); err == nil {
		t.Fatal("synthesis without any engine did not fail closed")
	}
	if _, err := registry.Transcribe(nil, "speech.webm"); err == nil {
		t.Fatal("a nil audio payload was accepted")
	}
	if _, err := registry.Transcribe([]byte("audio"), "speech.webm"); err == nil {
		t.Fatal("transcription without credentials did not fail closed")
	}
}

func TestSAPI5FallbackIsDisabledByDefault(t *testing.T) {
	provider := &voice.Sapi5TTSProvider{}
	if provider.HealthCheck() {
		t.Fatal("the SAPI5 fallback is enabled by default")
	}
	if _, _, err := provider.Synthesize("Hallo", "sapi5-neutral"); err == nil {
		t.Fatal("a disabled SAPI5 provider still synthesized")
	}
}

func TestSAPI5FallbackTogglesExplicitly(t *testing.T) {
	registry := voice.NewVoiceRegistry(nil)
	if voices := registry.GetAvailableVoices(); len(voices) != 0 {
		t.Fatalf("SAPI5 voices appeared before the fallback was enabled: %+v", voices)
	}
	registry.EnableSAPI5()
	// The host is probed for German voices; on a machine without them the list
	// stays empty, which is a valid outcome. The invariant is that disabling the
	// fallback always withdraws the whole list: a voice that cannot synthesize
	// must never stay advertised.
	registry.DisableSAPI5()
	if voices := registry.GetAvailableVoices(); len(voices) != 0 {
		t.Fatalf("disabled SAPI5 voices stayed advertised: %+v", voices)
	}
	if _, _, err := registry.SynthesizeWithFallback("Hallo", "sapi5-neutral"); err == nil {
		t.Fatal("a disabled fallback still produced audio")
	}
}

func TestTranscriptionProviderFailsClosedWithoutCredentials(t *testing.T) {
	provider := &voice.GroqWhisperProvider{}
	if provider.HealthCheck() {
		t.Fatal("transcription reported healthy without a key")
	}
	if _, err := provider.Transcribe([]byte("audio"), "speech.webm"); err == nil {
		t.Fatal("transcription without a key did not fail closed")
	}
}

func TestTranscriptionRejectsOversizedAndUnsupportedPayloads(t *testing.T) {
	voice.InitState(func() string { return "gsk_test" })
	t.Cleanup(func() { voice.InitState(nil) })

	provider := &voice.GroqWhisperProvider{}
	if !provider.HealthCheck() {
		t.Fatal("transcription did not pick up the configured key")
	}
	if _, err := provider.Transcribe(nil, "speech.webm"); err == nil {
		t.Fatal("empty audio was accepted")
	}
	if _, err := provider.Transcribe(make([]byte, 10*1024*1024+1), "speech.webm"); err == nil {
		t.Fatal("oversized audio was accepted")
	}
	if _, err := provider.Transcribe([]byte("audio"), "../../etc/passwd"); err == nil {
		t.Fatal("an arbitrary filename was accepted")
	}
	if _, err := provider.Transcribe([]byte("audio"), "payload.exe"); err == nil {
		t.Fatal("an unsupported filename was accepted")
	}
}

func TestVoiceStateAccessorsToleratePartialConfiguration(t *testing.T) {
	voice.InitState(nil)
	t.Cleanup(func() { voice.InitState(nil) })
	// A nil accessor must read as "not configured", never as a panic.
	if (&voice.GroqWhisperProvider{}).HealthCheck() {
		t.Fatal("a nil key accessor reported a configured provider")
	}
	if _, err := (&voice.GroqWhisperProvider{}).Transcribe([]byte("audio"), "speech.webm"); err == nil {
		t.Fatal("a nil key accessor did not fail closed")
	}
}
