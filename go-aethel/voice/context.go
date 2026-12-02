package voice

type voiceState struct {
	getAPIKey func() string
}

var state *voiceState

func InitState(getAPIKeyFn func() string) {
	state = &voiceState{
		getAPIKey: getAPIKeyFn,
	}
}

// apiKey returns the configured transcription credential. The accessor is
// nil-safe: a voice handler can run before InitState or after a partial
// configuration, and that must read as "not configured", never as a panic.
func (s *voiceState) apiKey() string {
	if s == nil || s.getAPIKey == nil {
		return ""
	}
	return s.getAPIKey()
}
