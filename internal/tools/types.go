package tools

type EmptyInput struct{}

type MidiNote struct {
	Pitch     int     `json:"pitch" jsonschema:"MIDI note number" schema:"minimum=0,maximum=127"`
	StartTime float64 `json:"start_time" jsonschema:"Start time in beats (float)" schema:"minimum=0"`
	Duration  float64 `json:"duration" jsonschema:"Duration in beats (float)" schema:"minimum=0.01"`
	Velocity  int     `json:"velocity" jsonschema:"Velocity 1-127" schema:"minimum=1,maximum=127"`
	Mute      *bool   `json:"mute,omitempty" jsonschema:"Optional mute flag"`
}
