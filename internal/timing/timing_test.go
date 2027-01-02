package timing

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestSleepHonorsContextCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	err := Sleep(ctx, 5*time.Second)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Sleep() error = %v, want context.Canceled", err)
	}
	if elapsed > time.Second {
		t.Errorf("Sleep() took %v to notice cancellation", elapsed)
	}

	// Already cancelled context returns immediately even for 0 duration.
	if err := Sleep(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("Sleep(cancelled, 0) = %v, want context.Canceled", err)
	}
}

func TestBarLeadBeats(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		tempo       float64
		beatsPerBar float64
		want        float64
	}{
		{60, 4, 1},
		{120, 4, 1},
		{180, 4, 1.5},
		{480, 4, 3.5},
		{120, 3.5, 1},
		{120, 1, 0.5},
		{120, 0.5, 0.25},
		{120, 0.25, 0.125},
	} {
		if got := BarLeadBeats(tc.tempo, tc.beatsPerBar); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("BarLeadBeats(%v, %v) = %v, want %v", tc.tempo, tc.beatsPerBar, got, tc.want)
		}
	}
}

type fakeClockTransport struct {
	songTime float64
	tempo    float64
	playing  bool
	pollStep float64
}

func (f *fakeClockTransport) Send(context.Context, string, ...any) error { return nil }

func (f *fakeClockTransport) Query(_ context.Context, address string, _ ...any) ([]any, error) {
	f.songTime += f.pollStep
	switch address {
	case "/live/song/get/current_song_time":
		return []any{float32(f.songTime)}, nil
	case "/live/song/get/is_playing":
		if f.playing {
			return []any{int32(1)}, nil
		}
		return []any{int32(0)}, nil
	}
	return nil, errors.New("unexpected query: " + address)
}

func TestWaitUntilSongTimeDoesNotOvershoot(t *testing.T) {
	t.Parallel()

	for _, target := range []float64{7.7, 8, 9.13} {
		f := &fakeClockTransport{tempo: 120, playing: true, pollStep: 0.1 * 120 / 60}
		sleep := func(_ context.Context, d time.Duration) error {
			f.songTime += d.Seconds() * f.tempo / 60
			return nil
		}
		if err := WaitUntilSongTime(context.Background(), live.New(f), sleep, target, f.tempo); err != nil {
			t.Fatalf("WaitUntilSongTime() error = %v", err)
		}
		if late := f.songTime - target; late < -1e-6 || late > 0.02 {
			t.Errorf("target %v: returned at beat %.3f, %.3f beats late", target, f.songTime, late)
		}
	}
}

func TestWaitUntilSongTimeDetectsStoppedTransport(t *testing.T) {
	t.Parallel()

	f := &fakeClockTransport{tempo: 120, playing: false, songTime: 2.0}
	noopSleep := func(context.Context, time.Duration) error { return nil }
	err := WaitUntilSongTime(context.Background(), live.New(f), noopSleep, 8.0, f.tempo)
	if !errors.Is(err, ErrTransportStopped) {
		t.Fatalf("WaitUntilSongTime() error = %v, want ErrTransportStopped", err)
	}
	var ae *actionerr.Error
	if !errors.As(err, &ae) || ae.Code != "transport_stopped" {
		t.Errorf("error = %v, want actionable transport_stopped", err)
	}
}

func TestWaitUntilSongTimeCancelsDuringFinalStretchAndPolling(t *testing.T) {
	t.Parallel()

	t.Run("cancels during polling sleep", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		f := &fakeClockTransport{tempo: 120, playing: true, songTime: 0}
		go func() {
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()
		err := WaitUntilSongTime(ctx, live.New(f), nil, 16.0, f.tempo)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitUntilSongTime() error = %v, want context.Canceled", err)
		}
	})

	t.Run("cancels during final stretch sleep", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		// 0.4 beats remaining at 120 BPM = 200ms <= 300ms final stretch.
		f := &fakeClockTransport{tempo: 120, playing: true, songTime: 3.6}
		go func() {
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()
		err := WaitUntilSongTime(ctx, live.New(f), nil, 4.0, f.tempo)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("WaitUntilSongTime() final stretch error = %v, want context.Canceled", err)
		}
	})
}

func TestNextSafeBarLineLetsCloseLineGoBy(t *testing.T) {
	t.Parallel()

	f := &fakeClockTransport{tempo: 120, playing: true}
	c := live.New(f)
	sleep := func(_ context.Context, d time.Duration) error {
		f.songTime += d.Seconds() * f.tempo / 60
		return nil
	}

	f.songTime = 1.5
	_, line, err := NextSafeBarLine(context.Background(), c, sleep, f.tempo, 4)
	if err != nil || line != 4 {
		t.Errorf("from 1.5: line = %v, %v; want 4", line, err)
	}

	f.songTime = 3.9
	now, line, err := NextSafeBarLine(context.Background(), c, sleep, f.tempo, 4)
	if err != nil || line != 8 || now < 4 {
		t.Errorf("from 3.9: now = %v line = %v, %v; want past 4 aiming for 8", now, line, err)
	}
}

func TestCeilBarBeatOnFractionalBars(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ now, beatsPerBar, want float64 }{
		{0, 3.5, 3.5},
		{1.5, 3.5, 3.5},
		{3.5, 3.5, 7},
		{3.5 - SongTimeEpsilon/2, 3.5, 7},
		{8, 3, 9},
		{0.3, 0.25, 0.5},
		{1 - SongTimeEpsilon*0.9, 0.25, 1.25}, // where WaitUntilSongTime may stop waiting
	} {
		if got := CeilBarBeat(tc.now, tc.beatsPerBar); got != tc.want {
			t.Errorf("CeilBarBeat(%v, %v) = %v, want %v", tc.now, tc.beatsPerBar, got, tc.want)
		}
	}
}

type signatureTransport map[string]int32

func (signatureTransport) Send(context.Context, string, ...any) error { return nil }

func (s signatureTransport) Query(_ context.Context, address string, _ ...any) ([]any, error) {
	v, ok := s[address]
	if !ok {
		return nil, errors.New("unexpected query: " + address)
	}
	return []any{v}, nil
}

func TestBeatsPerBarReadsBothHalvesOfTheSignature(t *testing.T) {
	t.Parallel()

	read := func(num, den int32) (float64, error) {
		return BeatsPerBar(context.Background(), live.New(signatureTransport{
			"/live/song/get/signature_numerator":   num,
			"/live/song/get/signature_denominator": den,
		}))
	}
	for _, tc := range []struct {
		num, den int32
		want     float64
	}{{4, 4, 4}, {6, 8, 3}, {7, 8, 3.5}, {3, 2, 6}, {19, 16, 4.75}} {
		if got, err := read(tc.num, tc.den); err != nil || got != tc.want {
			t.Errorf("%d/%d: BeatsPerBar() = %v, %v; want %v", tc.num, tc.den, got, err, tc.want)
		}
	}
	if got, err := read(0, 4); err == nil {
		t.Errorf("0/4: BeatsPerBar() = %v, want an error", got)
	}
	onlyNumerator := live.New(signatureTransport{"/live/song/get/signature_numerator": 6})
	if got, err := BeatsPerBar(context.Background(), onlyNumerator); err == nil {
		t.Errorf("no denominator: BeatsPerBar() = %v, want an error", got)
	}
}
