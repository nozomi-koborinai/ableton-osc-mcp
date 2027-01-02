package audioanalyze

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	// urlAnalyzeTimeout bounds the whole fetch+decode. The track is streamed
	// up to MaxAnalyzeSec, analyzed in memory, and discarded; nothing is
	// written to disk.
	urlAnalyzeTimeout = 240 * time.Second
	urlSampleRate     = analysisRate
	urlFrameBytes     = 4 // 16-bit stereo
)

// AnalyzeURL streams a short window of audio referenced by a URL through
// yt-dlp and ffmpeg, analyzes it in memory, and discards it. No audio is ever
// written to disk. It extracts only factual metadata (tempo, length, levels)
// and never transcribes melodies or notes.
//
// The user is responsible for the legality of accessing the URL: yt-dlp
// touches the source site directly and some sites' terms prohibit this.
func AnalyzeURL(ctx context.Context, rawURL string, opts Options) (Result, error) {
	clean, err := validateAudioURL(rawURL)
	if err != nil {
		return Result{}, err
	}
	if err := checkWindow(opts); err != nil {
		return Result{}, err
	}
	ytdlp, err := exec.LookPath("yt-dlp")
	if err != nil {
		return Result{}, errors.New("yt-dlp not found on PATH; install yt-dlp to analyze URLs (this server never downloads on its own)")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return Result{}, errors.New("ffmpeg not found on PATH; install ffmpeg to analyze URLs")
	}

	fetchCtx, cancel := context.WithTimeout(ctx, urlAnalyzeTimeout)
	defer cancel()

	dlCtx, stopDl := context.WithCancel(fetchCtx)
	defer stopDl()
	dl := exec.CommandContext(dlCtx, ytdlp, ytDlpArgs(clean)...)
	ff := exec.CommandContext(fetchCtx, ffmpeg, ffmpegArgs()...)

	dlOut, err := dl.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("pipe yt-dlp output: %w", err)
	}
	ff.Stdin = dlOut
	ffOut, err := ff.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("pipe ffmpeg output: %w", err)
	}

	var dlErr, ffErr bytes.Buffer
	dl.Stderr = &dlErr
	ff.Stderr = &ffErr

	if err := ff.Start(); err != nil {
		return Result{}, fmt.Errorf("start ffmpeg: %w", err)
	}
	if err := dl.Start(); err != nil {
		cancel()
		_ = ff.Wait()
		return Result{}, fmt.Errorf("start yt-dlp: %w", err)
	}

	stream, readErr := readStream(ffOut, opts, maxAnalyzeSec(urlSampleRate))

	var fetchErr error
	if readErr == nil && !stream.complete {
		// The stream ended by itself, so how both processes ended says whether
		// the audio is whole.
		ffWaitErr := ff.Wait()
		if ffWaitErr == nil {
			// ffmpeg may leave trailing bytes unread. Taking them lets yt-dlp
			// finish instead of failing on a broken pipe. A child of yt-dlp can
			// hold the pipe open past the deadline, so close it then.
			stop := context.AfterFunc(fetchCtx, func() { _ = dlOut.Close() })
			_, _ = io.Copy(io.Discard, dlOut)
			stop()
		} else {
			stopDl()
		}
		dlWaitErr := dl.Wait()
		switch {
		case ffWaitErr != nil:
			fetchErr = fmt.Errorf("ffmpeg: %s", firstNonEmpty(strings.TrimSpace(ffErr.String()), ffWaitErr.Error()))
		case dlWaitErr != nil:
			msg := strings.TrimSpace(dlErr.String())
			if i := strings.LastIndex(msg, "ERROR:"); i >= 0 {
				msg = msg[i:] // skip the warnings before it
			}
			fetchErr = fmt.Errorf("yt-dlp: %s", firstNonEmpty(msg, dlWaitErr.Error()))
		}
	} else {
		// Enough audio (the end of the window or the length limit): stop both.
		cancel()
		_ = dl.Wait()
		_ = ff.Wait()
	}
	timedOut := fetchCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil

	if stream.total == 0 {
		if timedOut {
			return Result{}, errors.New("timed out fetching audio from URL")
		}
		return Result{}, fmt.Errorf("no audio decoded from URL: %s", firstNonEmpty(strings.TrimSpace(dlErr.String()), strings.TrimSpace(ffErr.String()), "yt-dlp/ffmpeg produced no output"))
	}
	if readErr != nil {
		return Result{}, fmt.Errorf("read decoded audio: %w", readErr)
	}
	if !stream.complete {
		got := seconds(round2(float64(stream.total) / urlSampleRate))
		if timedOut {
			return Result{}, fmt.Errorf("timed out fetching audio from URL after %s s of it; pass end_sec to analyze a shorter part", got)
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if fetchErr != nil {
			return Result{}, fmt.Errorf("audio from URL broke off after %s s: %w", got, fetchErr)
		}
	}

	out, err := stream.analyze(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	out.Path = clean
	out.Note = urlNote(out)
	return out, nil
}

// ytDlpArgs streams best available audio to stdout without touching disk.
func ytDlpArgs(u string) []string {
	return []string{
		"-q",
		"--no-playlist",
		"--no-part",
		"-f", "bestaudio/best",
		"-o", "-",
		u,
	}
}

func urlNote(out Result) string {
	note := "URL reference analysis: streamed in memory, analyzed, and discarded. Nothing was saved and no melody/notes were extracted. You are responsible for your right to use the source."
	if out.SourceTruncated {
		from, to := seconds(out.RangeStartSec), seconds(out.RangeEndSec)
		note = fmt.Sprintf("The source is longer than one analysis reads: only %s s to %s s were analyzed. Pass start_sec=%s for the next part. ", from, to, to) + note
	}
	return note
}

// urlStream is the part of a decoded stream that one analysis needs.
type urlStream struct {
	pcm       chunkedBytes
	start     int // frame of the stream pcm begins at
	total     int // frames read or skipped
	truncated bool
	complete  bool // reading stopped because all that was wanted had arrived
}

// maxStreamStartSec keeps an absurd start_sec from overflowing.
const maxStreamStartSec = 1 << 24

// readStream keeps the window opts asks for out of raw 16-bit stereo, at most
// limitSec of it. What lies before the window is skipped without being kept.
func readStream(r io.Reader, opts Options, limitSec int) (urlStream, error) {
	var s urlStream
	start := int(min(opts.StartSec, maxStreamStartSec) * urlSampleRate)
	skipped, err := io.CopyN(io.Discard, r, int64(start)*urlFrameBytes)
	s.start = int(skipped / urlFrameBytes)
	s.total = s.start
	if errors.Is(err, io.EOF) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	limit := limitSec * urlSampleRate
	want, cut := limit, true
	if opts.EndSec != 0 && opts.EndSec-opts.StartSec <= float64(limitSec) {
		want, cut = min(limit, int(opts.EndSec*urlSampleRate)-start), false
	}
	if err := s.pcm.fill(io.LimitReader(r, int64(want)*urlFrameBytes)); err != nil {
		return s, err
	}
	frames := s.pcm.size / urlFrameBytes
	s.total += frames
	if !cut && frames == want {
		s.complete = true
	}
	if cut && frames == want {
		// One more byte tells a stream that ends here from one that goes on.
		var b [1]byte
		n, err := io.ReadFull(r, b[:])
		if err != nil && !errors.Is(err, io.EOF) {
			return s, err
		}
		s.truncated = n > 0
		s.complete = s.truncated
	}
	return s, nil
}

const streamChunk = 1 << 20

// chunkedBytes collects a stream of unknown length without copying what it
// already holds.
type chunkedBytes struct {
	chunks [][]byte
	size   int
}

func (c *chunkedBytes) fill(r io.Reader) error {
	for {
		buf := make([]byte, streamChunk)
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			c.chunks = append(c.chunks, buf[:n])
			c.size += n
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (c *chunkedBytes) ReadAt(p []byte, off int64) (int, error) {
	done := 0
	for done < len(p) {
		at := int(off) + done
		if at >= c.size {
			return done, io.EOF
		}
		done += copy(p[done:], c.chunks[at/streamChunk][at%streamChunk:])
	}
	return done, nil
}

func (s urlStream) analyze(ctx context.Context, opts Options) (Result, error) {
	src := &audioSource{r: &s.pcm, offset: -int64(s.start) * urlFrameBytes,
		format: "wav", enc: encS16LE, channels: 2, sampleRate: urlSampleRate, frames: s.total}
	if s.truncated {
		opts.EndSec = float64(s.total) / urlSampleRate
	}
	out, err := analyzeSource(ctx, src, opts)
	out.SourceTruncated = s.truncated
	return out, err
}

// ffmpegArgs decodes stdin to raw 16-bit stereo at 44.1kHz (stereo so mix
// width can be measured; the analyzer downmixes to mono for the rest).
func ffmpegArgs() []string {
	return []string{
		"-hide_banner",
		"-loglevel", "error",
		"-i", "pipe:0",
		"-vn",
		"-ac", "2",
		"-ar", strconv.Itoa(urlSampleRate),
		"-f", "s16le",
		"pipe:1",
	}
}

func validateAudioURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid url: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", errors.New("url must start with http:// or https://")
	}
	if u.Host == "" {
		return "", errors.New("url has no host")
	}
	return u.String(), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
