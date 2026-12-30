# ableton-osc-mcp

![hero-image](./assets/hero.jpeg)

An MCP (Model Context Protocol) server for controlling **Ableton Live** via [AbletonOSC](https://github.com/ideoforms/AbletonOSC).

This enables AI assistants (Claude, Cursor, etc.) to interact with Ableton Live for beat-making, music production, and creative workflows.

**Primary development target: Ableton Live 11.0.12** (the Live Object Model reports `11.0`). Other Live 11/12 builds may work, but some tools depend on Live APIs that only exist (or behave differently) on newer versions — see [Supported Ableton Live versions](#supported-ableton-live-versions).

## Features

- Control Ableton Live from AI assistants via MCP (**42 cohesive tools** + **5 read-only MCP Resources**)
- Unified Track and Master operations (`track_index: -1` targets the Master track for levels, meters, devices, parameters, and Browser path loads)
- Create MIDI, audio, and return tracks, inspect or batch-edit track state, duplicate/delete tracks with built-in dry-run previews (`confirm=false`)
- Read and write MIDI clip contents as clip notation — one text format covering position, pitch, length, velocity and mute, with a stale-edit check and a round-trip check on every write
- Inspect tempo, playback state, scenes, return tracks, and indexed tracks (or full sounding/device/clip grid) in one snapshot (`ableton_snapshot`)
- Load Drum Racks, instruments, effects, and presets from Live's Browser by name or exact folder path (with the included AbletonOSC patch)
- Search the local synced Splice library and load samples onto audio tracks (Live 12.0.5+)
- Set up a drum track with kit + clip + pattern in one recipe (`ableton_setup_drum_track`)
- Audition 2–8 labelled variants back to back on bar lines — other clips, track volume changes in dB, devices on or off — with the current state (X) in the line-up, everything put back afterwards, and the winner written in on request (`ableton_audition`)
- Run drum / bass / scene A/B comparisons through one create→audition recipe (`ableton_compare_ab_variation`), then save taste and audition choices locally (`ableton_taste`)
- Capture and restore track volumes as mix snapshots (`ableton_mix_snapshot`)
- Edit audio clip pitch, warp/tempo-match, and markers/loop points (`ableton_clip_properties`), or extract non-destructive regions (`ableton_clip_extract_region`)
- Analyze a local `.wav`/`.aif` or an `http(s)`/YouTube URL with one unified tool (`ableton_analyze_audio`) for duration, levels, BPM/key alternatives, chords, section map, rhythm density, `rms_per_beat`, band balance, match axes, texture, and a mix profile (integrated LUFS, true peak, crest, 9-band spectrum, per-band stereo width) (URL streams in memory and is never saved; no melody extraction)
- Study a reference in depth (`deep: true`): its tuning, a beat and bar grid, extended chords with bass and scale degrees and the loop they make, and the drum pattern of kick/808, snare/clap and hats on sixteenths — from the full mix, no stem separation, no melody
- Save a track's mix profile as a named reference (numbers only, never audio) and compare your own bounce against a weighted blend of references
- Bounce a whole song in one pass — sections of different lengths, then a tail in which everything rings out — without an export dialog (`ableton_bounce_session_pass` with `sections`)
- Lay the same sections out in the Arrangement, with a `Sections` track that names them, and read the Arrangement back in bars (`ableton_write_arrangement`, `ableton_get_arrangement`)
- Turn a bounce into a delivery file — 44.1 kHz / 24-bit WAV under a true-peak ceiling, with gain only — and get it checked: clipped source, cut-off ending, true peak (`ableton_finalize_audio`, works without Live)
- Measure what Live is putting out — LUFS, true peak, crest, 9 bands, stereo width — from a Resampling pass, against saved references and per track group (`ableton_measure_mix`); no export dialog, no screen automation
- Autogain tracks toward a target meter level while audio is playing (`ableton_autogain`)
- Diagnose AbletonOSC connection and browser/master patch readiness (`ableton_diagnose`, with `quick: true` for a fast ping)
- Send raw OSC for advanced control (`ableton_osc_send`)

## Browser loading (AbletonOSC patch)

Stock [AbletonOSC](https://github.com/ideoforms/AbletonOSC) does not expose Live's Browser `load_item()` API.
This repo ships a small Remote Script patch under [`remote-script/`](remote-script/) that adds:

- `/live/browser/find`
- `/live/browser/list_folder`
- `/live/browser/load_at_path`
- `/live/track/load/browser_item`
- `/live/device/load/preset`
- `/live/clip_slot/create_audio_clip` (local audio file → session slot; Live 12.0.5+)
- `/live/device/get/parameters/value_string` (all parameter display strings in one reply)
- `/live/device/set/parameter/string` (set a parameter from a display string)
- `/live/device/delete` (delete a device; confirms with before/after device count)
- `/live/device/simpler/get` · `/set` · `/get/slices` (Simpler playback/slicing state, control, and slice map)
- `/live/device/simpler/set/slices` (restore a saved manual slice map onto the same sample)
- `/live/song/get/return_tracks` (list return tracks for send indices)
- `/live/device/get|set/input_routing_type|channel` (+ available lists) for Compressor sidechain
- `/live/clip/envelope/get|set_steps|clear|clear_all` (+ `/live/clip/get/has_envelopes`) for Session clip automation
- `/live/track/get/arrangement_clips` · `/live/track/delete_arrangement_clips` (read the Arrangement; delete the clips wholly inside a range)
- `/live/track/get/volume_db` · `volume_for_db` · `send_db` · `send_for_db`, `/live/song/get/track_volumes_db`, `/live/master/get/volume_db` · `volume_for_db` (mixer levels as Live displays them in dB, and the raw value for a dB target)

Install using the built-in CLI (embeds all patch files, no git clone required):

```bash
ableton-osc-mcp install-patch             # auto-detects AbletonOSC under User Library
ableton-osc-mcp install-patch --dry-run   # preview changes without modifying files
ableton-osc-mcp install-patch --target "/path/to/AbletonOSC"
```

Manual install steps and module breakdown: see [remote-script/README.md](remote-script/README.md).
After applying the patch, **restart Ableton Live** (a full restart is required the first time; `/live/api/reload` alone is not enough).

## How it Works

```mermaid
flowchart LR
    subgraph AI["AI Assistant"]
        Claude["Claude / Cursor"]
    end

    subgraph MCP["MCP Server"]
        Server["ableton-osc-mcp<br/>(Go + mcp-go)"]
    end

    subgraph Ableton["Ableton Live"]
        OSC["AbletonOSC<br/>(Python Remote Script)"]
        Live["Live Object Model"]
    end

    Claude <-->|"MCP (stdio)<br/>JSON-RPC"| Server
    Server <-->|"OSC / UDP<br/>port 11000-11001"| OSC
    OSC <--> Live
```

### What is OSC?

[OSC (Open Sound Control)](https://opensoundcontrol.stanford.edu/) is a network protocol designed for real-time communication between music software and hardware. It uses UDP for low-latency messaging, making it ideal for music applications where speed matters more than guaranteed delivery.

### Communication Flow

1. **AI Assistant → ableton-osc-mcp**: MCP protocol over stdio (JSON-RPC)
2. **ableton-osc-mcp → AbletonOSC**: OSC messages over UDP (port 11000)
3. **AbletonOSC → ableton-osc-mcp**: OSC responses over UDP (port 11001)
4. **AbletonOSC → Ableton Live**: Direct access to Live Object Model (internal API)

The MCP server acts as a **translator** between MCP tool calls and OSC messages.

### Comparison with ableton-mcp

There's another Ableton MCP implementation: [ableton-mcp](https://github.com/ahujasid/ableton-mcp). Here's how they differ:

| | ableton-osc-mcp (this project) | ableton-mcp |
|---|---|---|
| **Remote Script** | [AbletonOSC](https://github.com/ideoforms/AbletonOSC) (existing OSS) | Custom implementation |
| **Protocol** | OSC / UDP (standard) | JSON over TCP sockets |
| **Language** | Go | Python |
| **Approach** | Uses standard OSC protocol | Custom protocol |

From an MCP client's perspective, both may **feel similar** (tools that create clips, set tempo, etc.). The big difference is the **underlying transport + remote script** (AbletonOSC/OSC vs custom script/socket protocol).

**Which should you choose?**

- **ableton-osc-mcp**: If you prefer standard protocols or want to reuse AbletonOSC for other purposes
- **ableton-mcp**: If you want tighter integration or need features not available via OSC

Both work well — choose based on your preference.

## Prerequisites

- **Ableton Live 11+** (see version notes below)
- **AbletonOSC** installed and enabled in Live
- This repo's **Remote Script patch** applied (see [Browser loading](#browser-loading-abletonosc-patch))

## Supported Ableton Live versions

| Role | Version | Notes |
|------|---------|--------|
| **Primary target (developed & smoke-tested against)** | **Live 11.0.12** (API label `11.0`) | Default assumption for tool behavior and docs in this repo |
| Also intended to work | Live 11.x generally | Same LOM generation; minor UI/API differences may appear |
| Partially supported | Live 12.x | Extra APIs unlock some tools; others still need the patch |

Live's OSC/API only exposes a coarse version string (e.g. `11.0`), so this project documents the **full Suite build used in development** (11.0.12) separately from what `ableton_diagnose` reports.

**Version-gated or unavailable tools (examples):**

| Capability / tool area | Live 11.0.12 | Notes |
|------------------------|--------------|--------|
| Most transport, MIDI, browser load, Simpler slice, intents, routing, envelopes, FX bypass A/B, analysis | Available (with patch where noted) | Primary workflow |
| `ableton_splice_load` / `create_audio_clip` (path → Session slot) | **Not available** | Needs Live **12.0.5+** (`ClipSlot.create_audio_clip`) |
| Drum Rack pad ← one-shot file load | **Not available** | Live 11 LOM cannot load a raw sample onto a single pad without replacing the rack |
| Clip envelope breakpoint *lists* | Limited | Live 11 samples via `value_at_time`; full breakpoint lists need Live 12+ |
| Destructive audio edit (crop / reverse / split / consolidate) | **Not exposed** | No stable LOM path; use non-destructive region extract / warp / pitch instead |

Before relying on a gated feature, call **`ableton_diagnose`** and check `capabilities[]` (`ok` / `next_step`). A tool that exists in the MCP schema may still fail or be a no-op on your Live build if the underlying API or patch handler is missing.

## Installation

> **Note**: Ableton Live is officially supported on **macOS** and **Windows** only.

### 1. Install AbletonOSC

> **Tip**: If the clone directory already exists, delete it first or skip the `git clone` step.

#### macOS

```bash
git clone https://github.com/ideoforms/AbletonOSC.git /tmp/AbletonOSC
mkdir -p ~/Music/Ableton/User\ Library/Remote\ Scripts
cp -r /tmp/AbletonOSC ~/Music/Ableton/User\ Library/Remote\ Scripts/AbletonOSC
```

#### Windows (PowerShell)

```powershell
git clone https://github.com/ideoforms/AbletonOSC.git $env:TEMP\AbletonOSC
Copy-Item -Recurse $env:TEMP\AbletonOSC "$env:USERPROFILE\Documents\Ableton\User Library\Remote Scripts\AbletonOSC"
```

#### Windows (Command Prompt)

```cmd
git clone https://github.com/ideoforms/AbletonOSC.git %TEMP%\AbletonOSC
xcopy /E /I %TEMP%\AbletonOSC "%USERPROFILE%\Documents\Ableton\User Library\Remote Scripts\AbletonOSC"
```

### 2. Enable AbletonOSC in Ableton Live

1. Open Ableton Live
2. Go to **Preferences** → **Link / Tempo / MIDI**
3. Under **Control Surface**, select **AbletonOSC**
4. Restart Ableton Live

<img src="assets/preferences.png" alt="AbletonOSC Control Surface settings" width="450">

### 3. Install ableton-osc-mcp

Choose the installation method that best fits your environment:

#### Option A: Homebrew (macOS/Linux) — Recommended

```bash
brew tap nozomi-koborinai/tap
brew install ableton-osc-mcp
```

To upgrade an existing Homebrew installation to the latest release:

```bash
brew upgrade ableton-osc-mcp
```

The binary will be installed to `/opt/homebrew/bin/ableton-osc-mcp` (Apple Silicon) or `/usr/local/bin/ableton-osc-mcp` (Intel/Linux).

#### Option B: Download pre-built binary

Download from [GitHub Releases](https://github.com/nozomi-koborinai/ableton-osc-mcp/releases) for your platform:

| Binary | Platform | Architecture |
|--------|----------|--------------|
| `ableton-osc-mcp-darwin-arm64` | macOS | Apple Silicon |
| `ableton-osc-mcp-darwin-amd64` | macOS | Intel |
| `ableton-osc-mcp-linux-amd64` | Linux | x86_64 |
| `ableton-osc-mcp-windows-amd64.exe` | Windows | x86_64 |

> **macOS users**: After downloading, remove the quarantine attribute:
>
> ```bash
> chmod +x ableton-osc-mcp-darwin-*
> xattr -d com.apple.quarantine ableton-osc-mcp-darwin-*
> ```

#### Option C: Build from source

Requires Go 1.27+:

```bash
git clone https://github.com/nozomi-koborinai/ableton-osc-mcp.git
cd ableton-osc-mcp
go build -o ableton-osc-mcp .
```

#### Verify & install the Remote Script patch

```bash
ableton-osc-mcp --version
ableton-osc-mcp install-patch
```

Running `ableton-osc-mcp` with no arguments starts the stdio MCP server (used by Cursor / Claude Desktop below).

### 4. Configure MCP Client

Find your binary path first:

```bash
# If installed via Homebrew
which ableton-osc-mcp
# Output: /opt/homebrew/bin/ableton-osc-mcp (Apple Silicon)
#         /usr/local/bin/ableton-osc-mcp (Intel/Linux)
```

#### Cursor

Add to `.cursor/mcp.json` in your project or global config:

```json
{
  "mcpServers": {
    "ableton-osc-mcp": {
      "command": "/opt/homebrew/bin/ableton-osc-mcp"
    }
  }
}
```

#### Claude Desktop

Add to `~/Library/Application Support/Claude/claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "ableton-osc-mcp": {
      "command": "/opt/homebrew/bin/ableton-osc-mcp"
    }
  }
}
```

> **Note**: Replace `/opt/homebrew/bin/ableton-osc-mcp` with your actual binary path if different.

## Audition workflow

Decisions about a beat are made by ear, and the format that works is always the
same: the current state (X) next to a few variants that each change **one**
thing, played back to back, answered with one letter.

1. Make the variants. Clips have to exist before they can be played: write them
   with `ableton_clip_write` (or a variation tool) into free slots. Volume and
   device variants need nothing prepared.
2. `ableton_audition` — pass the variants, each with a short `label` and a
   `description` of the one thing it changes. A variant may name clips to play
   instead (`clips`), track volume changes relative to now (`mix`, `delta_db`),
   and devices to switch on or off (`devices`). A variant that names nothing is
   X, the current state.
3. Ask the listener which came closest. They answer with a label.
4. Optional: `ableton_audition` again with `commit` set to that label. It plays
   nothing, writes the variant into the set, and that state is X from then on.
   Then `ableton_taste` (`action: "record_audition_choice"`) keeps the choice,
   with everything it was chosen over, in the taste profile.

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

What it does in Live, so nothing comes as a surprise:

- It runs in real time and blocks until it is done: `play` × `bars_per_variant`
  bars, after up to a bar of waiting for the next bar line. `play` picks the
  order (`["A"]` to hear one again, `["J", "K", "J", "K"]` to alternate).
- Every variant is built from the state before the audition, never from the
  variant before it, so nothing leaks from one into the next.
- Clips switch on the bar line (1-bar launch quantization for the duration).
  Faders and devices are sent a moment early and land 40–140 ms before the line
  (measured on Live 11), so the downbeat already sounds like the new variant.
- It adds one audio track named `Audition` at the end of the set. While a
  variant sounds its name reads `Audition ▶ B: chords 3 dB down`. It is never
  selected, and you can move it wherever you like.
- When it ends, when a step fails, and when the listener stops playback halfway,
  faders, devices, playing clips and launch quantization are put back.
- All checks happen before anything moves: a missing clip or device
  (`audition_target_missing`), a dB change from a silent fader
  (`delta_from_silence`) or beyond the fader's range (`level_out_of_range`).
  dB changes need the dB mixer handlers of the patch.

For the drum / bass / scene variations this server can generate itself there is
a one-call recipe on the same engine:

1. Optional: `ableton_taste` (`action: "get"`) — see what to try next
2. `ableton_compare_ab_variation` — create one-axis B, play A→B, get a preference prompt
3. Ask the listener which they prefer, then `ableton_taste` (`action: "record_preference"`)

| When you need… | Use |
|---|---|
| Create B without auditioning yet (e.g. scene energy variation) | `ableton_compare_ab_variation` with `audition: false` (optional `fire: true`) |
| Compare anything that already exists: clips, levels, devices, 2 to 8 ways | `ableton_audition` |
| Keep a set of fader positions to come back to later | `ableton_mix_snapshot` (`action: "capture"` → … → `action: "restore"`) |

## From loops to a delivered song

A song is a list of sections: a scene, for so many bars, under a name. The same
list drives three tools, and it is passed in whole every time — nothing about it
is stored here, where it could drift away from what is in the Live set.

```jsonc
"sections": [
  { "scene_index": 2, "bars": 4,  "name": "Intro" },
  { "scene_index": 0, "bars": 8,  "name": "Hook 1" },
  { "scene_index": 1, "bars": 16, "name": "Verse" },
  { "scene_index": 0, "bars": 8,  "name": "Hook 2" }
]
```

1. `ableton_bounce_session_pass` with `sections` records the song in one pass:
   each scene is launched on its bar line, and after the last section every
   track is stopped while the recording runs on for `tail_bars` (2 by default),
   so reverb and delay ring out instead of being cut on the bar line. It runs in
   real time and returns the file Live wrote plus where each section starts in it.
2. `ableton_finalize_audio` turns that file into something to hand in: the
   silence after the last sound cut, DC out, a fade-out, 44.1 kHz / 24-bit WAV
   (or 48 kHz, or 16 bit), the level set against a true-peak ceiling of -1 dBTP
   with gain alone. No limiting: loudness is made on Live's master. The source is
   never touched. It measures the *written file* and reports what speaks against
   delivering it — a clipped source, an ending that is cut off (record more
   tail), a true peak over the ceiling give `ok: false`.
3. `ableton_write_arrangement` lays the same sections out on the timeline: every
   clip of a section's scene copied end to end, and a `Sections` track with one
   named, empty clip per section (Live 11 can set a locator but not name one).
   Nothing stops and the playhead stays put. What is in the way is listed and
   refused unless `overwrite` is set; `overwrite` deletes whole clips only, so a
   clip that lies across the song's first or last bar line is refused either way
   (Live 11 cannot cut one). A track without Session clips, such as a recorded
   vocal, is never touched. `ableton_get_arrangement` reads it all back
   in bars, also in a later session.

The bounce records from the scenes, not from the Arrangement: edits made on the
timeline by hand are not in it. A section has to be a whole number of times as
long as each clip of its scene (a 4-bar clip fits 8 bars, not 6); the refusal
names the clip.

## Audio analysis

`ableton_analyze_audio` accepts either a **local `.wav` / `.aif` `path`** (no
network access) or an **`http(s)` / YouTube `url`** (streamed in memory via
`yt-dlp` + `ffmpeg` and discarded, bounded to ~15 min, nothing written to disk).
It is **reference analysis only**: it extracts factual metadata and never
transcribes lyrics or extracts note-for-note MIDI of a performance.

Key/scale is a chroma-based estimate (Krumhansl profiles) reported with a
confidence; treat it as a starting hint, since dense mixes can fool it.

It also returns an approximate **chord progression**: the audio is split into
short windows, each matched to a major/minor triad, and consecutive matches are
merged into a timed sequence (`chord_progression`) plus a compact summary
(`chord_summary`, e.g. `C | G | Am | F`). Low-confidence spans are marked
`N.C.`. This covers only major/minor triads — extended chords, inversions, and
busy mixes will be approximated, so use it as a reference for building your own
part, not as a transcription.

Key and chords are corrected for the track's **tuning** (`tuning`: cents away
from A = 440, with a confidence and what A4 is in this track). Records are often
pitched as a whole; 45 cents flat puts every note half way between two pitch
classes, and a G major scale played that flat reads as B minor without the
correction. It is measured on every analysis and applied when it can be trusted.

With `deep: true` it goes further into a reference track, on up to two minutes
of the window (`start_sec` / `end_sec` choose which):

- `grid` — beats and bar lines: tempo, first beat, first downbeat with a
  confidence. An estimated tempo is often a simple ratio off (two thirds, on a
  swung drill beat), so related tempos are tried and the one whose sixteenths the
  onsets actually sit on wins. Pass `project_tempo` and `downbeat_sec` (0 for a
  bounce) when they are known; they are taken as they are.
- `harmony` — a chord for every half bar instead of every 0.75 s: the root from
  30–200 Hz, where an 808 says it plainly, the rest from 200–2000 Hz, fitted
  against triads, sus2/sus4, dim, 7, maj7, m7, add9, m(add9), maj9 and m9. Each
  chord carries its bar and beat, its bass (`G#m7/B`), a confidence, and its
  degree (`i`, `♭VI`, `♭VII`) measured from the loop's own home — the root it
  keeps coming back to — because the key estimate of a whole mix is easily led
  astray by a melody. `cycle_bars` and `summary` give the loop itself:
  `D#m(add9) | D#m(add9) | Badd9 | C#add9`.
- `drum_grid` — where the drums fall, on sixteenths folded over two bars, for
  three bands: `low` (kick and 808 attacks, not told apart), `mid` (the crack of
  snares, claps, rims), `high` (hats). One line per lane,
  `x.....x...x.....|x......o....x..x` (`x` in most rounds, `o` in some), plus
  how often and how hard each step sounds.

All of it is read from the full mix, without stem separation, and folded over
the track: statistics about a pattern and a harmony, not a transcription of any
bar, and still no melody. What blurs it is said in the result: a loud vocal
(extensions, the mid lane), a distorted 808 (its fifth harmonic makes a minor
chord read as major), an intro or a breakdown in the range (no loop found —
analyze the stretch that loops), a downbeat that is only a guess. A plain
analysis — and every mix measurement — computes none of this and is as fast as
before.

It also returns an approximate **section map** (`sections`): the track is
divided by a self-similarity/novelty analysis, and each span is labeled by
relative energy (`low` / `medium` / `high`) with its start time. Use it to spot
likely intros/breakdowns (low energy) versus drops/choruses (high energy). It is
a coarse structural map, not a semantic labeling of the song's form.

Finally, a few **texture indicators** describe the mix objectively:
`brightness_hz` (spectral centroid — higher is brighter), `crest_factor_db`
(peak-to-RMS — higher is more dynamic/transient, lower is more compressed), and
`stereo_width` (side/mid energy ratio — `0` is mono/centered, larger is wider).
URL sources are decoded in stereo so width can be measured, then downmixed for
the rest of the analysis.

It also returns a **mix profile** (`mix_profile`) for judging a mix against
another: `lufs_integrated` (ITU-R BS.1770-4), `true_peak_dbtp` (4x
oversampled), `crest_db`, `bands` (nine bands from 20 Hz to 16 kHz, each in dB
relative to their total), and `width` (left/right correlation and side-minus-mid
in three bands). It is measured over the whole file or window, not just the
first minute. Pass `start_sec` / `end_sec` to skip a long intro or a fade.

**Reference profiles.** `save_reference_as` keeps the numbers of an analysis —
never the audio — under a name. Passing `references: [{name, weight}]` with a
local `path` reports `reference`: per-band deltas (mine minus the blended
reference), the bands more than 3 dB out, and the LUFS, crest and width
differences. It reports differences and stops there; what to do about them is a
decision for ears. References with vocals read high between 1 and 8 kHz, and
every comparison says so.

Live on macOS records AIFF, so `.aif` files bounced inside Live are read
directly (PCM 8/16/24/32-bit, `sowt`, and `fl32`).

**Measuring inside Live.** `ableton_measure_mix` records Live's master output
onto a muted `Measure` audio track (input: Resampling) and analyzes the file
Live writes — no export dialog, no screen automation. Live records bar to bar,
so the file is exactly the bars you asked for. While a pass runs, the tool
disarms any other armed track and selects an unused scene row (Session Record
would otherwise record on those tracks too, and launching a scene would stop the
take); both are restored afterwards, and the recorded clip is deleted unless you
ask to keep it. The audio files stay in the Live project's recordings folder.

For production decisions (not melody extraction), `ableton_analyze_audio` also returns:
- `bpm_alternatives` / `key_alternatives` — half/double tempo and second-best key when in range
- `rhythm_density` — onsets per bar at the estimated tempo
- `rms_per_beat` — per-beat energy envelope (capped) for chop / fill placement
- `band_balance` — relative low / mid / high energy shares
- `match_axes` — three observation axes (`drum_density`, `low_end_role`, `space_amount`) with short hints

URL mode (`url`) requires `yt-dlp` and `ffmpeg` on `PATH`; this server never
downloads on its own. Accessing some sites may violate their terms of service,
and you are responsible for your right to use any source you analyze.

Use results with files you have rights to use, then load into Live and call
`ableton_clip_properties` with `match_tempo: true` if needed.

To turn a reference into a starting point, write the progression as clip
notation and send it with `ableton_clip_write`. A chord is just several notes
sharing a position, so a block-chord sketch is a few lines of text.

## Available Tools (42)

All tools declare accurate MCP annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`). Destructive operations return a rich dry-run preview when called with `confirm: false` (the default) and execute only when `confirm: true`.

### Diagnostics & Session

| Tool | Description |
|------|-------------|
| `ableton_diagnose` | Diagnose AbletonOSC connection, Live version, browser/master patches, and capabilities (`quick: true` for a fast connection ping) |
| `ableton_snapshot` | Snapshot the Live session: `detail: "basic"` (tempo, playback, scenes, track names, return tracks) or `detail: "full"` (adds mute/solo/playing slot, device chains, clip presence grid) |

### Song & Transport

| Tool | Description |
|------|-------------|
| `ableton_transport` | Transport control (`action`: `play`, `stop`, `stop_all_clips`) |
| `ableton_song` | Read or update song-level settings (`tempo_bpm`, `root_note` + `scale_name`, `metronome`, `session_record`) |

### Tracks

| Tool | Description |
|------|-------------|
| `ableton_track_create` | Create a new `midi`, `audio`, or `return` track (optional `name` and insert `index`) |
| `ableton_track_state` | Read or batch-update track state (`name`, `mute`, `solo`, `arm`, `monitoring`, `input_routing`) |
| `ableton_track_manage` | Manage track lifecycle (`action`: `duplicate`, `duplicate_for_processing` dry/wet pair, or `delete` with `confirm` preview) |

### Mixer & Master (`track_index: -1` = Master)

| Tool | Description |
|------|-------------|
| `ableton_mixer_level` | Read or set track volume, track send (`send_index`), or Master volume (`track_index: -1`) via `db`, `delta_db`, or raw `value`; reading a track also returns all sends and return track names |
| `ableton_meter` | Read real-time output meter (`level`, `left`, `right`) for any regular track or Master (`track_index: -1`) |
| `ableton_mix_snapshot` | Capture or restore track volume snapshots (`action`: `capture` or `restore`, with automatic rollback on failure) |
| `ableton_autogain` | Iteratively adjust track volumes toward a target meter level while audio is playing |

### Clips & Envelopes

| Tool | Description |
|------|-------------|
| `ableton_clip_read` | Read a MIDI clip's notes as clip notation |
| `ableton_clip_write` | Replace a MIDI clip's notes from clip notation (with stale-edit and round-trip verification) |
| `ableton_clip_action` | Clip slot actions (`action`: `fire`, `stop`, `duplicate` same-track or cross-track, `delete` with `confirm` preview) |
| `ableton_clip_properties` | Read or update clip properties: `pitch_coarse`, `pitch_fine`, `warping`, `warp_mode`, `match_tempo`, markers/loop region, and optional `fire` |
| `ableton_clip_extract_region` | Copy a region `[start_beats, end_beats]` of an audio clip into an empty slot (non-destructive chop) |
| `ableton_clip_envelope` | Session clip automation envelopes (`action`: `get`, `set_steps`, `clear`, `clear_all`; mixer or device target; requires browser patch) |
| `ableton_chop_draft` | Generate a non-copying MIDI chop draft rearranging Simpler slices (`avoid_copy`); apply with `ableton_clip_write` |

### Scenes

| Tool | Description |
|------|-------------|
| `ableton_scene_fire` | Fire a scene by index |
| `ableton_scene_manage` | Manage scenes (`action`: `create` named scenes, `rename`, or `set_clip_presence` subtractive arrangement with `confirm` preview) |

### Devices & Simpler

| Tool | Description |
|------|-------------|
| `ableton_devices` | List devices on a regular track or Master (`track_index: -1`), or `delete` a track device with `confirm` preview (requires patch) |
| `ableton_device_params` | Read all device parameters (with `display_value` and `is_quantized` when patched) or set one by raw `value` or `display_value` (Track or Master via `track_index: -1`) |
| `ableton_device_sidechain` | Read or set Compressor sidechain input routing (`routing_type`, `routing_channel`; requires browser patch) |
| `ableton_device_intent` | Apply human-readable parameter intents (`action: "apply"`, resolving params by name and optionally saving/loading named intents) or `list` saved intents (requires browser patch) |
| `ableton_simpler` | Inspect or configure Simpler (`action`: `get`, `get_slices`, or `set` playback mode / slicing style / beat division; requires browser patch) |
| `ableton_slice_preset` | Save, load, or list reusable Simpler manual slice-map presets (`action`: `save`, `load`, `list`; guards by sample length) |

### Browser & Local Splice

| Tool | Description |
|------|-------------|
| `ableton_browser_browse` | Search Live's Browser (`action: "find"`) or list Browser roots and folders (`action: "list_folder"`; requires browser patch) |
| `ableton_browser_load` | Load from Live's Browser (`mode`: `item` by name, `path` by exact path including Master via `track_index: -1`, or `preset` hotswap onto a device; requires patch) |
| `ableton_splice_search` | Locate and search the local synced Splice library (`info_only: true` returns folder metadata only; no cloud API) |
| `ableton_splice_load` | Load a local Splice audio file into an empty audio-track clip slot (Live 12.0.5+, requires browser patch) |

### Arrangement, Recording & Measurement

| Tool | Description |
|------|-------------|
| `ableton_get_arrangement` | Read the Arrangement timeline in bars: sections, locators, and folded track clips (requires patch) |
| `ableton_write_arrangement` | Lay `sections` out in the Arrangement with a `Sections` track and read-back verification (`overwrite` optional; requires patch) |
| `ableton_bounce_session_pass` | Record scenes or song `sections` (+ `tail_bars`) onto a Bounce track via Resampling in real time |
| `ableton_measure_mix` | Record N bars of Live's output and measure LUFS, true peak, crest, 9-band spectrum, and width against saved references and track groups (real time) |

### Audition, Variations, Recipes & Taste

| Tool | Description |
|------|-------------|
| `ableton_audition` | Play 2–8 labelled variants back to back on bar lines (clips, dB mix deltas, device on/off) with automatic restore and optional `commit` (real time) |
| `ableton_compare_ab_variation` | Create one drum/bass/scene variation and audition A→B (or set `audition: false` for create-only / scene energy variation) |
| `ableton_setup_drum_track` | Create a MIDI drum track, load a kit, and write a preset pattern in one recipe (requires browser patch) |
| `ableton_taste` | Manage taste profile (`action`: `get` summary & next suggestions, `record_preference` for A/B choices, or `record_audition_choice`) |

### Audio Analysis & Delivery

| Tool | Description |
|------|-------------|
| `ableton_analyze_audio` | Analyze a local `.wav`/`.aif` (`path`) or `http(s)`/YouTube `url`: BPM/key/tuning/chords, sections, texture, mix profile, optional `deep: true` grid/harmony/drum_grid, `save_reference_as`, and `references` comparison |
| `ableton_reference_profiles` | List saved reference mix profiles (name, source, LUFS, crest, 9 bands) |
| `ableton_finalize_audio` | Turn a recording (`.wav`/`.aif`) into a delivery WAV (trim tail, DC removal, fade-out, sample rate/bit depth, true-peak gain ceiling) with quality checks; works without Live |

### Raw OSC

| Tool | Description |
|------|-------------|
| `ableton_osc_send` | Send or query any raw AbletonOSC message |

## MCP Resources (Read-Only)

Clients that support MCP Resources can also read live session state and local stores directly via `resources/list` and `resources/read`. All of this information remains available through the tools above for tool-only MCP clients.

| URI | Description |
|-----|-------------|
| `ableton://session/snapshot` | Full live session snapshot (tempo, playback, scenes, tracks, devices, occupied clip slots, return tracks) |
| `ableton://profiles/taste` | Current taste profile summary, recent audition choices, and next suggested comparison |
| `ableton://profiles/references` | Saved reference mix profiles (numbers only) |
| `ableton://presets/intents` | Saved device parameter intents |
| `ableton://presets/slices` | Saved Simpler slice-map presets |

## Example Usage

Once configured, you can ask your AI assistant:

- "Set the tempo to 140 BPM"
- "Create a MIDI track, load Street Kit, and add a 4-bar clip"
- "Set up a Street Kit drum track with a four-on-floor pattern"
- "Compare a drum groove variation of clip 0 into empty slot 1, then ask which I prefer"
- "Check my taste profile and run the least-tried bass comparison next"
- "I prefer the variation; save that and suggest what to compare next"
- "Let me hear the 808 as it is, 2 dB down and 4 dB down, four bars each, and I'll tell you which"
- "Write three hat patterns into free slots and audition them against what's playing now"
- "Play me the lead with and without the chorus — then J and K again, back to back"
- "B it is. Write it in and remember that I picked it"
- "Bounce the song — intro 4, hook 8, verse 16, hook 8 — and make me a 44.1k/24-bit file to hand in"
- "Lay that structure out in the Arrangement so I can see it"
- "Turn the 808 down 2 dB and set the pad to -24 dB"
- "Humanize the drum clip with a bit of swing"
- "Warp that audio sample to the project tempo"
- "Analyze this local wav and tell me its BPM and how many bars it is at 128"
- "Analyze this YouTube track from 0:20 to 1:30 and keep it as the reference 'envy'"
- "Go deep on that reference: what is the loop in degrees, and where do the kicks and claps fall?"
- "Compare my bounce at ~/Music/mix_v3.aif with references envy (0.6) and crayon (0.4)"
- "Measure 8 bars of the hook scene against references envy (0.6) and crayon (0.4), with drums, 808 and tops as groups"
- "Autogain the drum and bass tracks while the beat is playing"
- "Search my local Splice library for a punchy kick and load one onto an audio track"
- "Find drum kits named Street in the browser"
- "List the Drums browser folder, then load Street Kit onto track 0"
- "Add a kick drum pattern on beats 1, 2, 3, 4"
- "What's the current tempo?"
- "Diagnose the AbletonOSC connection and patches"

## Built With

- [Go](https://go.dev/) - Programming language
- [mcp-go](https://github.com/mark3labs/mcp-go) - Native Go Model Context Protocol SDK
- [AbletonOSC](https://github.com/ideoforms/AbletonOSC) - OSC interface for Ableton Live

## License

MIT License - see [LICENSE](LICENSE) for details.

## Related Projects

- [AbletonOSC](https://github.com/ideoforms/AbletonOSC) - OSC interface for Ableton Live (used by this project)
- [ableton-mcp](https://github.com/ahujasid/ableton-mcp) - Alternative MCP implementation (see [comparison](#comparison-with-ableton-mcp))

## Advanced Configuration

<details>
<summary>Environment Variables (usually not needed)</summary>

In most cases, the default settings work fine. Change these only if:

- **Ableton Live is running on a different machine** → change `ABLETON_OSC_HOST`
- **Port conflicts with other software** → change port settings
- **Heavy projects cause timeout errors** → increase `ABLETON_OSC_TIMEOUT_MS`

| Variable | Default | Description |
|----------|---------|-------------|
| `ABLETON_OSC_HOST` | `127.0.0.1` | AbletonOSC host |
| `ABLETON_OSC_PORT` | `11000` | AbletonOSC listen port |
| `ABLETON_OSC_CLIENT_PORT` | `11001` | Port for receiving replies |
| `ABLETON_OSC_TIMEOUT_MS` | `500` | Query timeout in milliseconds |
| `ABLETON_OSC_TASTE_PROFILE_PATH` | OS user config directory / `ableton-osc-mcp/taste-profile.json` | Local path for saved A/B preferences and audition choices |
| `ABLETON_OSC_REFERENCE_PROFILES_PATH` | OS user config directory / `ableton-osc-mcp/reference-profiles.json` | Local path for saved reference mix profiles (numbers only) |
| `ABLETON_OSC_SPLICE_PATH` | _(auto: `~/Splice` or `~/Documents/Splice`)_ | Local Splice content folder for sample search/load |

</details>

## Running more than one session

AbletonOSC sends every reply to one fixed UDP port (`11001` by default), so only one process per machine can receive replies at a time. MCP clients usually start this server for every session, whether or not the session touches Live, so the server is careful with that port:

- it binds the port on the first tool call, not at startup — a session that never uses an Ableton tool never takes it
- it releases the port after 60 seconds without a tool call
- it keeps the port for the whole length of a tool call, however long the tool waits (auditions, bounces)

If a tool fails with `AbletonOSC reply port is in use`, another process is talking to Live right now — usually an `ableton-osc-mcp` started by a different Claude/Cursor session. Close that session or let it go quiet, then call again; no restart is needed. `ableton_diagnose` reports the same condition as `reply_port_busy: true`, and `lsof -nP -iUDP:11001` shows the holder.

## Splice samples (local library)

This does **not** call the Splice cloud API or download new sounds. It uses samples already synced by the Splice desktop app.

1. Sync/download sounds in the Splice app
2. Optional: set `ABLETON_OSC_SPLICE_PATH` if auto-detect misses your folder
3. Run `ableton-osc-mcp install-patch` (or copy `remote-script/abletonosc/*.py` into AbletonOSC) and restart Live
4. Use `ableton_splice_search` → `ableton_splice_load` on an **audio** track empty slot

Loading into a clip slot needs **Ableton Live 12.0.5+** (`ClipSlot.create_audio_clip`).

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.
