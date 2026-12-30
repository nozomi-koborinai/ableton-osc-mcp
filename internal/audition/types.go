// Package audition implements Ableton Live's N-way bar-synchronized audition
// engine: validating variant plans, capturing baseline state, switching clips,
// mix levels, and devices on bar boundaries, and guaranteeing state restoration.
package audition

const (
	DefaultBars = 8
	MaxBars     = 32
	MinVariants = 2
	MaxVariants = 8
	MaxPlays    = 16
	MaxDeltaDB  = 24.0
	MaxLabelLen = 8
	MaxDescLen  = 60
)

// Request describes an N-way audition pass or a commit of one chosen variant.
type Request struct {
	Variants       []Variant
	BarsPerVariant int
	Play           []string
	Commit         string
	StopAfter      bool
}

// Variant is one named alternative layered on top of the current set state.
type Variant struct {
	Label       string
	Description string
	Clips       []Clip
	Mix         []Mix
	Devices     []Device
}

// Clip selects a Session clip slot to play on a track during a variant.
type Clip struct {
	TrackIndex int
	ClipIndex  int
}

// Mix specifies a relative dB volume delta on a track during a variant.
type Mix struct {
	TrackIndex int
	DeltaDB    float64
}

// Device sets a device's on/off state during a variant.
type Device struct {
	TrackIndex  int
	DeviceIndex int
	Active      bool
}

// Played records when one variant sounded during an audition pass.
type Played struct {
	Label       string
	Description string
	StartBar    int
	StartSec    float64
}

// CommittedMix reports a track's resulting dB display after committing a variant.
type CommittedMix struct {
	TrackIndex int
	VolumeDB   string
}

// Commit describes the variant written permanently into the Live set.
type Commit struct {
	Label   string
	Clips   []Clip
	Mix     []CommittedMix
	Devices []Device
}

// Result is the outcome of running or committing an audition.
type Result struct {
	Played          []Played
	BarsPerVariant  int
	TempoBPM        float64
	DurationSec     float64
	PlaybackStarted bool
	Restored        bool
	Committed       *Commit
	Prompt          string
}

// Order is the validated execution plan for an audition Request.
type Order struct {
	Bars   int
	Play   []int // indices into Request.Variants in playback order
	Commit int   // index of the variant to commit, or -1 for playback
}
