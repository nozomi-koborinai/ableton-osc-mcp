// Command measure_roundtrip writes a fixed set of notes into an empty Live clip,
// reads them back, and reports the largest difference seen in start time and
// duration. The number it prints is what the notation round-trip check may treat
// as a match; without it, "the round trip closes" is an unbacked claim.
//
// It also prints the song signature so we can confirm both the numerator and the
// denominator are reachable over OSC.
//
// Usage: go run ./cmd/measure_roundtrip -track 0 -slot 0
// The target slot must be empty and on a MIDI track.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// printSessionGrid reports which clip slots already hold something, so the
// destructive run can be aimed at an empty one instead of guessing.
func printSessionGrid(ctx context.Context, client *live.Client) error {
	names, err := client.TrackNames(ctx)
	if err != nil {
		return fmt.Errorf("track names: %w", err)
	}
	numScenes, err := client.NumScenes(ctx)
	if err != nil {
		return fmt.Errorf("num scenes: %w", err)
	}

	fmt.Printf("%d tracks, %d scenes. '.' is an empty slot, 'X' holds a clip.\n\n", len(names), numScenes)
	for t, name := range names {
		row := make([]byte, 0, numScenes)
		for s := 0; s < numScenes; s++ {
			has, err := client.SlotHasClip(ctx, t, s)
			if err != nil {
				row = append(row, '?')
				continue
			}
			if !has {
				row = append(row, '.')
				continue
			}
			row = append(row, 'X')
		}
		fmt.Printf("track %2d  %-24s %s\n", t, name, row)
	}
	return nil
}

// probe notes mix positions that sit on the grid with positions that do not,
// because rounding is most likely to show up off the grid. They also reach far
// into a long clip: OSC carries these values as float32, whose absolute error
// grows with magnitude, so a tolerance measured only near the clip start would
// be too tight for a note at bar 64.
var probeStarts = []float64{0, 0.5, 1.0 / 3.0, 1.25, 2.0 / 3.0, 3.7519, 127.3333, 255.0625, 511.7519}
var probeDurations = []float64{0.5, 0.25, 1.0 / 3.0, 0.75, 0.1875, 1.9377, 2.3333, 0.5, 1.9377}

// probeClipBeats has to be long enough to hold the farthest probe note.
const probeClipBeats = 520

func main() {
	host := flag.String("host", "127.0.0.1", "AbletonOSC host")
	port := flag.Int("port", 11000, "AbletonOSC port")
	localPort := flag.Int("local-port", 11001, "local reply port")
	track := flag.Int("track", 0, "MIDI track index")
	slot := flag.Int("slot", 0, "clip slot index; must be empty")
	inspect := flag.Bool("inspect", false, "only print the session grid and exit; writes nothing")
	flag.Parse()

	ctx := context.Background()
	transport, err := osc.NewClient(*host, *port, *localPort, 2*time.Second)
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer func() { _ = transport.Close() }()
	client := live.New(transport)

	if *inspect {
		if err := printSessionGrid(ctx, client); err != nil {
			log.Fatalf("inspect: %v", err)
		}
		return
	}

	if num, den, err := client.TimeSignature(ctx); err != nil {
		log.Printf("WARN time signature is not reachable: %v", err)
	} else {
		fmt.Printf("time signature = %d/%d\n", num, den)
	}

	has, err := client.SlotHasClip(ctx, *track, *slot)
	if err != nil {
		log.Fatalf("check slot: %v", err)
	}
	if has {
		log.Fatalf("slot [%d,%d] already holds a clip; pick an empty one (run with -inspect to see the grid)", *track, *slot)
	}

	if err := client.CreateClip(ctx, *track, *slot, probeClipBeats); err != nil {
		log.Fatalf("create clip: %v", err)
	}
	// The probe clip is scratch, so remove it on the way out and leave the set as
	// it was found.
	defer func() {
		if err := client.DeleteClip(ctx, *track, *slot); err != nil {
			log.Printf("WARN could not remove the probe clip at [%d,%d]: %v", *track, *slot, err)
		}
	}()
	time.Sleep(200 * time.Millisecond)

	notes := make([]live.Note, len(probeStarts))
	for i, start := range probeStarts {
		notes[i] = live.Note{Pitch: 60 + i, StartTime: start, Duration: probeDurations[i], Velocity: 100}
	}
	if err := client.AddClipNotes(ctx, *track, *slot, notes); err != nil {
		log.Fatalf("add notes: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	got, err := client.ClipNotes(ctx, *track, *slot)
	if err != nil {
		log.Fatalf("get notes: %v", err)
	}
	if len(got) != len(probeStarts) {
		log.Fatalf("expected %d notes, got %d back", len(probeStarts), len(got))
	}

	var worst float64
	for n, note := range got {
		ds := math.Abs(note.StartTime - probeStarts[n])
		dd := math.Abs(note.Duration - probeDurations[n])
		fmt.Printf("note %d: start %.9f -> %.9f (d=%.9f)  dur %.9f -> %.9f (d=%.9f)\n",
			n, probeStarts[n], note.StartTime, ds, probeDurations[n], note.Duration, dd)
		worst = math.Max(worst, math.Max(ds, dd))
	}

	fmt.Printf("\nlargest difference: %.9f beats\n", worst)
	if worst > 0.001 {
		fmt.Fprintln(os.Stderr, "difference is larger than 0.001 beats — stop and reconsider before baking this in")
	}
}
