# Tools & MCP Resources Reference

Complete reference for the **42 MCP tools** and **5 read-only MCP Resources** exposed by `ableton-osc-mcp`.

> Back to [README](../README.md) · See also [Workflows](workflows.md) · [Configuration & Versions](configuration.md) · [Remote Script Patch](../remote-script/README.md)

## Conventions

- **MCP Annotations:** Every tool declares accurate annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`).
- **Input Validation:** The server checks every call's arguments against the tool's input schema before running it. Unknown or missing arguments, wrong types, values outside an enum, and out-of-range values return a tool error (`input schema validation failed: ...`) and change nothing in Live. Enum values must match exactly, and an optional argument that should take its default is left out.
- **Dry-Run Previews:** Destructive operations return a rich dry-run preview when called with `confirm: false` (the default) and execute only when `confirm: true`.
- **Master Track Targeting:** Mixer, meter, device, parameter, and Browser path-load tools accept `track_index: -1` to target Live's Master track.
- **Patch & Version Requirements:** Tools marked *requires patch* or *requires browser patch* need `ableton-osc-mcp install-patch` (see [`remote-script/README.md`](../remote-script/README.md)). Run `ableton_diagnose` to inspect live `capabilities[]` on your Ableton Live build (see [Supported Ableton Live versions](configuration.md#supported-ableton-live-versions)).

---

## Available Tools (42)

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
| `ableton_clip_action` | Clip slot actions (`action`: `fire`, `stop`, `duplicate` same-track or cross-track, `delete`; deleting or overwriting an occupied slot needs `confirm`) |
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
| `ableton_analyze_audio` | Analyze a local `.wav`/`.aif` (`path`) or `http(s)`/YouTube `url`: BPM/key/tuning/chords, sections, texture, mix profile, optional `deep: true` grid/harmony/drum_grid, `save_reference_as`, and `references` comparison. Up to 20 minutes per call |
| `ableton_reference_profiles` | List saved reference mix profiles (name, source, LUFS, crest, 9 bands) |
| `ableton_finalize_audio` | Turn a recording (`.wav`/`.aif`) into a delivery WAV (trim tail, DC removal, fade-out, sample rate/bit depth, true-peak gain ceiling) with quality checks; works without Live |

### Raw OSC

| Tool | Description |
|------|-------------|
| `ableton_osc_send` | Send or query any raw AbletonOSC message |

---

## MCP Resources (Read-Only)

Clients that support MCP Resources can read live session state and local stores directly via `resources/list` and `resources/read`. All of this information remains available through the tools above for tool-only MCP clients.

| URI | Description |
|-----|-------------|
| `ableton://session/snapshot` | Full live session snapshot (tempo, playback, scenes, tracks, devices, occupied clip slots, return tracks) |
| `ableton://profiles/taste` | Current taste profile summary, recent audition choices, and next suggested comparison |
| `ableton://profiles/references` | Saved reference mix profiles (numbers only) |
| `ableton://presets/intents` | Saved device parameter intents |
| `ableton://presets/slices` | Saved Simpler slice-map presets |
