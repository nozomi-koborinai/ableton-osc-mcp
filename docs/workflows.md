# Workflows & Audio Analysis

In-depth guides for bar-synced auditions, song bouncing and arrangement delivery, deep audio analysis, mix measurement, and local Splice usage.

> Back to [README](../README.md) · See also [Tools & MCP Resources](tools.md) · [Configuration & Versions](configuration.md) · [Remote Script Patch](../remote-script/README.md)

## Contents

- [Audition workflow](#audition-workflow)
- [From loops to a delivered song](#from-loops-to-a-delivered-song)
- [Audio analysis & mix measurement](#audio-analysis--mix-measurement)
- [Splice samples (local library)](#splice-samples-local-library)
- [Example prompt gallery](#example-prompt-gallery)

---

## Audition workflow

Decisions about a beat are made by ear, and the format that works is always the same: the current state (`X`) next to a few variants that each change **one** thing, played back to back, answered with one letter.

1. Make the variants. Clips have to exist before they can be played: write them with `ableton_clip_write` (or a variation tool) into free slots. Volume and device variants need nothing prepared.
2. Call `ableton_audition` — pass the variants, each with a short `label` and a `description` of the one thing it changes. A variant may name clips to play instead (`clips`), track volume changes relative to now (`mix`, `delta_db`), and devices to switch on or off (`devices`). A variant that names nothing is `X`, the current state.
3. Ask the listener which came closest. They answer with a label.
4. Optional: call `ableton_audition` again with `commit` set to that label. It plays nothing, writes the variant into the set, and that state is `X` from then on. Then `ableton_taste` (`action: "record_audition_choice"`) keeps the choice, with everything it was chosen over, in the taste profile.

```jsonc
// ableton_audition
{
  "bars_per_variant": 4,
  "variants": [
    { "label": "X", "description": "as it is" },
    { "label": "A", "description": "808 bounces on the and of 2", "clips": [{ "track_index": 2, "clip_index": 3 }] },
    { "label": "B", "description": "chords 3 dB down", "mix": [{ "track_index": 4, "delta_db": -3 }] },
    { "label": "C", "description": "lead without the chorus", "devices": [{ "track_index": 5, "device_index": 1, "active": false }] }
  ]
}
```

### What `ableton_audition` does in Live

- Runs in real time and blocks until done: `play` × `bars_per_variant` bars, after up to a bar of waiting for the next bar line. `play` picks the order (`["A"]` to hear one again, `["J", "K", "J", "K"]` to alternate).
- Every variant is built from the state before the audition, never from the variant before it, so nothing leaks from one into the next.
- Clips switch on the bar line (1-bar launch quantization for the duration). Faders and devices are sent a moment early and land 40–140 ms before the line (measured on Live 11), so the downbeat already sounds like the new variant.
- Adds one audio track named `Audition` at the end of the set. While a variant sounds its name reads `Audition ▶ B: chords 3 dB down`. It is never selected, and you can move it wherever you like.
- When it ends, when a step fails, and when the listener stops playback halfway, faders, devices, playing clips, and launch quantization are put back.
- All checks happen before anything moves: a missing clip or device (`audition_target_missing`), a dB change from a silent fader (`delta_from_silence`), or beyond the fader's range (`level_out_of_range`). dB changes need the dB mixer handlers of the patch.

### One-call variation recipes & tool selection

For the drum / bass / scene variations this server can generate itself there is a one-call recipe on the same engine:

1. Optional: `ableton_taste` (`action: "get"`) — see what to try next
2. `ableton_compare_ab_variation` — create one-axis B, play A→B, get a preference prompt
3. Ask the listener which they prefer, then `ableton_taste` (`action: "record_preference"`)

| When you need… | Use |
|----------------|-----|
| Create B without auditioning yet (e.g. scene energy variation) | `ableton_compare_ab_variation` with `audition: false` (optional `fire: true`) |
| Compare anything that already exists: clips, levels, devices, 2 to 8 ways | `ableton_audition` |
| Keep a set of fader positions to come back to later | `ableton_mix_snapshot` (`action: "capture"` → … → `action: "restore"`) |

---

## From loops to a delivered song

A song is a list of sections: a scene, for so many bars, under a name. The same list drives three tools, and it is passed in whole every time — nothing about it is stored here, where it could drift away from what is in the Live set.

```jsonc
"sections": [
  { "scene_index": 2, "bars": 4,  "name": "Intro" },
  { "scene_index": 0, "bars": 8,  "name": "Hook 1" },
  { "scene_index": 1, "bars": 16, "name": "Verse" },
  { "scene_index": 0, "bars": 8,  "name": "Hook 2" }
]
```

1. **`ableton_bounce_session_pass`** with `sections` records the song in one pass: each scene is launched on its bar line, and after the last section every track is stopped while the recording runs on for `tail_bars` (2 by default), so reverb and delay ring out instead of being cut on the bar line. It runs in real time and returns the file Live wrote plus where each section starts in it.
2. **`ableton_finalize_audio`** turns that file into something to hand in: the silence after the last sound cut, DC out, a fade-out, 44.1 kHz / 24-bit WAV (or 48 kHz, or 16 bit), the level set against a true-peak ceiling of -1 dBTP with gain alone. No limiting: loudness is made on Live's master. The source is never touched. It measures the *written file* and reports what speaks against delivering it — a clipped source, an ending that is cut off (record more tail), or a true peak over the ceiling give `ok: false`. Works without Live.
3. **`ableton_write_arrangement`** lays the same sections out on the timeline: every clip of a section's scene copied end to end, and a `Sections` track with one named, empty clip per section (Live 11 can set a locator but not name one). Nothing stops and the playhead stays put. What is in the way is listed and refused unless `overwrite` is set; `overwrite` deletes whole clips only, so a clip that lies across the song's first or last bar line is refused either way (Live 11 cannot cut one). A track without Session clips, such as a recorded vocal, is never touched. **`ableton_get_arrangement`** reads it all back in bars, also in a later session.

> **Caveats:** The bounce records from the scenes, not from the Arrangement — edits made on the timeline by hand are not in it. A section has to be a whole number of times as long as each clip of its scene (a 4-bar clip fits 8 bars, not 6); the refusal names the clip.

A bar follows the Live set's time signature in auditions, bounces, measurements, and the Arrangement. Live counts time in quarter notes, so one bar is 4 beats in 4/4, 3 in 6/8, and 3.5 in 7/8; `ableton_get_arrangement` reports this as `beats_per_bar`. One signature applies to the whole call: time signature changes inside the Arrangement or on individual scenes are not followed.

---

## Audio analysis & mix measurement

### Inputs & streaming behavior

`ableton_analyze_audio` accepts either a **local `.wav` / `.aif` `path`** (no network access) or an **`http(s)` / YouTube `url`** (streamed in memory via `yt-dlp` + `ffmpeg` and discarded, nothing written to disk). It is **reference analysis only**: it extracts factual metadata and never transcribes lyrics or extracts note-for-note MIDI of a performance.

- WAV files are read as 16/24-bit PCM or 32-bit float, including the `WAVE_FORMAT_EXTENSIBLE` header that ffmpeg and many DAWs write. Metadata stored after the audio is ignored.
- Live on macOS records AIFF, so `.aif` files bounced inside Live are read directly (PCM 8/16/24/32-bit, `sowt`, and `fl32`).
- One analysis reads up to **20 minutes** of audio (less above 192 kHz). The limit applies to the window, so a file of any size works when `start_sec` / `end_sec` pick a part of it. A longer local request fails with `audio_too_long`. A longer URL source is cut at 20 minutes: `source_truncated` is set, `range_start_sec` / `range_end_sec` say what was read, and passing `range_end_sec` as `start_sec` continues from there.
- Tempo, tuning, key, onset count, rhythm density, band balance, sections, texture, and the mix profile describe the whole file or window. The lists of onsets and chords show only their beginning on long audio; `truncated` then names each shortened list with `shown`, `total`, and `until_sec`, the time of the first entry left out.
- Analysis is largely independent of the sample rate: tempo, onsets, key, chords, sections, texture, and the deep analysis read the audio converted to 44.1 kHz, so the same recording reads alike at 44.1, 48, or 96 kHz. Levels and `mix_profile` are measured on the original samples, and `sample_rate` reports the file's own rate.
- URL mode (`url`) requires `yt-dlp` and `ffmpeg` on `PATH`; this server never downloads on its own. Accessing some sites may violate their terms of service, and you are responsible for your right to use any source you analyze. If the download breaks off or times out partway, the analysis fails instead of reporting on the part that arrived.

### Key, tuning & chord progression

- **Key/scale** is a chroma-based estimate (Krumhansl profiles) reported with a confidence; treat it as a starting hint, since dense mixes can fool it.
- **Chord progression**: the audio is split into short windows, each matched to a major/minor triad, and consecutive matches are merged into a timed sequence (`chord_progression`) plus a compact summary (`chord_summary`, e.g. `C | G | Am | F`). At most 100 segments are listed. Low-confidence spans are marked `N.C.`. This covers only major/minor triads — extended chords, inversions, and busy mixes will be approximated, so use it as a reference for building your own part, not as a transcription.
- **Tuning correction** (`tuning`): cents away from A = 440, with a confidence and what A4 is in this track. Records are often pitched as a whole; 45 cents flat puts every note halfway between two pitch classes, and a G major scale played that flat reads as B minor without the correction. It is measured on every analysis and applied when it can be trusted.

### Deep reference analysis (`deep: true`)

With `deep: true`, `ableton_analyze_audio` goes further into a reference track on the first two minutes of the window (`start_sec` / `end_sec` choose which). `deep_analyzed_sec` says how many seconds `grid`, `harmony`, and `drum_grid` describe, and `deep_note` points it out when that is less than the whole. The tempo estimate, tuning, and key they start from come from the whole window.

- **`grid`** — beats and bar lines: tempo, first beat, first downbeat with a confidence. An estimated tempo is often a simple ratio off (two thirds, on a swung drill beat), so related tempos are tried and the one whose sixteenths the onsets actually sit on wins. Pass `project_tempo` and `downbeat_sec` (`0` for a bounce) when they are known; they are taken as they are.
- **`harmony`** — a chord for every half bar instead of every 0.75 s: the root from 30–200 Hz, where an 808 says it plainly, the rest from 200–2000 Hz, fitted against triads, sus2/sus4, dim, 7, maj7, m7, add9, m(add9), maj9, and m9. Each chord carries its bar and beat, its bass (`G#m7/B`), a confidence, and its degree (`i`, `♭VI`, `♭VII`) measured from the loop's own home — the root it keeps coming back to — because the key estimate of a whole mix is easily led astray by a melody. `cycle_bars` and `summary` give the loop itself: `D#m(add9) | D#m(add9) | Badd9 | C#add9`.
- **`drum_grid`** — where the drums fall, on sixteenths folded over two bars, for three bands: `low` (kick and 808 attacks, not told apart), `mid` (the crack of snares, claps, rims), `high` (hats). One line per lane, `x.....x...x.....|x......o....x..x` (`x` in most rounds, `o` in some), plus how often and how hard each step sounds.

All of it is read from the full mix, without stem separation, and folded over the track: statistics about a pattern and a harmony, not a transcription of any bar, and still no melody. What blurs it is reported in the result: a loud vocal (extensions, the mid lane), a distorted 808 (its fifth harmonic makes a minor chord read as major), an intro or breakdown in the range (no loop found — analyze the stretch that loops), or a downbeat that is only a guess. A plain analysis — and every mix measurement — computes none of this and remains fast.

### Structure, texture & production hints

- **Section map (`sections`)**: divides the track via self-similarity/novelty analysis and labels each span by relative energy (`low` / `medium` / `high`) with its start time. Use it to spot likely intros/breakdowns versus drops/choruses (coarse structural map, not semantic form).
- **Texture indicators**: `brightness_hz` (spectral centroid — higher is brighter), `crest_factor_db` (peak-to-RMS — higher is more dynamic/transient, lower is more compressed), and `stereo_width` (side/mid energy ratio — `0` is mono/centered, larger is wider). URL sources are decoded in stereo so width can be measured, then downmixed for the rest of the analysis.
- **Additional production fields**:
  - `bpm_alternatives` / `key_alternatives` — half/double tempo and second-best key when in range
  - `onset_count` / `rhythm_density` — all onsets in the analyzed audio, and onsets per bar at the estimated tempo. `onsets` lists the first 512 (local files only)
  - `rms_per_beat` — energy envelope over the whole analyzed audio for chop / fill placement. Past 128 beats each value spans several beats, given in `rms_beats_per_point`; ask for a shorter window to get single beats
  - `band_balance` — relative low / mid / high energy shares
  - `match_axes` — three observation axes (`drum_density`, `low_end_role`, `space_amount`) with short hints

### Mix profiles & reference comparisons

`ableton_analyze_audio` returns a **`mix_profile`** for judging one mix against another: `lufs_integrated` (ITU-R BS.1770-4), `true_peak_dbtp` (4× oversampled), `crest_db`, `bands` (nine bands from 20 Hz to 16 kHz, each in dB relative to their total), and `width` (left/right correlation and side-minus-mid in three bands). It is measured over the whole file or window; pass `start_sec` / `end_sec` to skip a long intro or fade.

- **`save_reference_as`** keeps the numbers of an analysis — never the audio — under a name (list saved profiles with `ableton_reference_profiles` or `ableton://profiles/references`).
- Passing **`references: [{name, weight}]`** with a local `path` reports `reference`: per-band deltas (mine minus the blended reference), bands more than 3 dB out, and LUFS, crest, and width differences. It reports differences and stops there; what to do about them is a decision for ears. References with vocals read high between 1 and 8 kHz, and every comparison notes this.

### Measuring inside Live (`ableton_measure_mix`)

`ableton_measure_mix` records Live's master output onto a muted `Measure` audio track (input: Resampling) and analyzes the file Live writes — no export dialog, no screen automation. Live records bar to bar, so the file is exactly the bars requested. While a pass runs, the tool disarms any other armed track and selects an unused scene row (Session Record would otherwise record on those tracks too, and launching a scene would stop the take); both are restored afterwards, and the recorded clip is deleted unless you ask to keep it. The audio files stay in the Live project's recordings folder.

### Turning a reference into a starting point

- Use results with files you have rights to use, then load into Live and call `ableton_clip_properties` with `match_tempo: true` if needed.
- Write a progression as clip notation and send it with `ableton_clip_write`. A chord is just several notes sharing a position, so a block-chord sketch is a few lines of text.

---

## Splice samples (local library)

This does **not** call the Splice cloud API or download new sounds. It uses samples already synced by the Splice desktop app.

1. Sync/download sounds in the Splice app
2. Optional: set `ABLETON_OSC_SPLICE_PATH` if auto-detect (`~/Splice` or `~/Documents/Splice`) misses your folder
3. Run `ableton-osc-mcp install-patch` (or copy `remote-script/abletonosc/*.py` into AbletonOSC) and restart Live
4. Use `ableton_splice_search` → `ableton_splice_load` on an **audio** track empty slot

> Loading into a clip slot needs **Ableton Live 12.0.5+** (`ClipSlot.create_audio_clip`). On Live 11.x, `ableton_splice_search` still works for browsing local samples, while `ableton_splice_load` is unavailable.

---

## Example prompt gallery

### Setup, Browser & Diagnostics
- "Diagnose the AbletonOSC connection and patches"
- "What's the current tempo?"
- "Set the tempo to 140 BPM"
- "Find drum kits named Street in the browser"
- "List the Drums browser folder, then load Street Kit onto track 0"
- "Search my local Splice library for a punchy kick and load one onto an audio track"

### Composition & Clips
- "Create a MIDI track, load Street Kit, and add a 4-bar clip"
- "Set up a Street Kit drum track with a four-on-floor pattern"
- "Add a kick drum pattern on beats 1, 2, 3, 4"
- "Humanize the drum clip with a bit of swing"
- "Warp that audio sample to the project tempo"

### Audition, Variations & Mixing
- "Compare a drum groove variation of clip 0 into empty slot 1, then ask which I prefer"
- "Check my taste profile and run the least-tried bass comparison next"
- "I prefer the variation; save that and suggest what to compare next"
- "Let me hear the 808 as it is, 2 dB down and 4 dB down, four bars each, and I'll tell you which"
- "Write three hat patterns into free slots and audition them against what's playing now"
- "Play me the lead with and without the chorus — then J and K again, back to back"
- "B it is. Write it in and remember that I picked it"
- "Turn the 808 down 2 dB and set the pad to -24 dB"
- "Autogain the drum and bass tracks while the beat is playing"

### Audio Analysis, Reference & Delivery
- "Analyze this local wav and tell me its BPM and how many bars it is at 128"
- "Analyze this YouTube track from 0:20 to 1:30 and keep it as the reference 'envy'"
- "Go deep on that reference: what is the loop in degrees, and where do the kicks and claps fall?"
- "Compare my bounce at ~/Music/mix_v3.aif with references envy (0.6) and crayon (0.4)"
- "Measure 8 bars of the hook scene against references envy (0.6) and crayon (0.4), with drums, 808 and tops as groups"
- "Bounce the song — intro 4, hook 8, verse 16, hook 8 — and make me a 44.1k/24-bit file to hand in"
- "Lay that structure out in the Arrangement so I can see it"
