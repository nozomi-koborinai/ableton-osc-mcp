# Configuration, Supported Versions & Troubleshooting

Reference for supported Ableton Live builds, environment variables, multi-session UDP port behavior, diagnostics, and protocol details.

> Back to [README](../README.md) · See also [Tools & MCP Resources](tools.md) · [Workflows](workflows.md) · [Remote Script Patch](../remote-script/README.md)

## Contents

- [Supported Ableton Live versions](#supported-ableton-live-versions)
- [Environment variables](#environment-variables)
- [Running more than one session](#running-more-than-one-session)
- [Troubleshooting & diagnostics](#troubleshooting--diagnostics)
- [How OSC works & comparison with `ableton-mcp`](#how-osc-works--comparison-with-ableton-mcp)

---

## Supported Ableton Live versions

| Role | Version | Notes |
|------|---------|-------|
| **Primary target (developed & smoke-tested against)** | **Live 11.0.12** (API label `11.0`) | Default assumption for tool behavior and docs in this repo |
| Also intended to work | Live 11.x generally | Same LOM generation; minor UI/API differences may appear |
| Partially supported | Live 12.x | Extra APIs unlock some tools; others still need the patch |

Live's OSC/API only exposes a coarse version string (e.g. `11.0`), so this project documents the **full Suite build used in development** (11.0.12) separately from what `ableton_diagnose` reports.

### Version-gated or unavailable capabilities

| Capability / tool area | Live 11.0.12 | Notes |
|------------------------|--------------|-------|
| Most transport, MIDI, browser load, Simpler slice, intents, routing, envelopes, FX bypass A/B, analysis | Available (with patch where noted) | Primary workflow |
| `ableton_splice_load` / `create_audio_clip` (path → Session slot) | **Not available** | Needs Live **12.0.5+** (`ClipSlot.create_audio_clip`) |
| Drum Rack pad ← one-shot file load | **Not available** | Live 11 LOM cannot load a raw sample onto a single pad without replacing the rack |
| Clip envelope breakpoint *lists* | Limited | Live 11 samples via `value_at_time`; full breakpoint lists need Live 12+ |
| Destructive audio edit (crop / reverse / split / consolidate) | **Not exposed** | No stable LOM path; use non-destructive region extract / warp / pitch instead |

Before relying on a gated feature, call **`ableton_diagnose`** and check `capabilities[]` (`ok` / `next_step`). A tool that exists in the MCP schema may still fail or be a no-op on your Live build if the underlying API or patch handler is missing.

---

## Environment variables

In most cases the defaults work out of the box. Override these only when:

- **Ableton Live runs on a different machine** → change `ABLETON_OSC_HOST`
- **Port conflicts with other software** → change `ABLETON_OSC_PORT` / `ABLETON_OSC_CLIENT_PORT`
- **Heavy projects cause query timeouts** → increase `ABLETON_OSC_TIMEOUT_MS`
- **Custom storage paths** → set the profile or Splice path variables below

| Variable | Default | Description |
|----------|---------|-------------|
| `ABLETON_OSC_HOST` | `127.0.0.1` | AbletonOSC host |
| `ABLETON_OSC_PORT` | `11000` | AbletonOSC listen port |
| `ABLETON_OSC_CLIENT_PORT` | `11001` | Port for receiving OSC replies |
| `ABLETON_OSC_TIMEOUT_MS` | `500` | Query timeout in milliseconds |
| `ABLETON_OSC_TASTE_PROFILE_PATH` | OS user config directory / `ableton-osc-mcp/taste-profile.json` | Local path for saved A/B preferences and audition choices |
| `ABLETON_OSC_REFERENCE_PROFILES_PATH` | OS user config directory / `ableton-osc-mcp/reference-profiles.json` | Local path for saved reference mix profiles (numbers only) |
| `ABLETON_OSC_SPLICE_PATH` | _(auto: `~/Splice` or `~/Documents/Splice`)_ | Local Splice content folder for sample search/load |

---

## Running more than one session

AbletonOSC sends every reply to one fixed UDP port (`11001` by default), so only one process per machine can receive replies at a time. MCP clients usually start this server for every session, whether or not the session touches Live, so the server manages that port lazily:

- Binds port `11001` on the **first tool call**, not at startup — a session that never calls an Ableton tool never holds it.
- Releases the port after **60 seconds** without a tool call.
- Keeps the port for the full duration of an active tool call, however long it waits (auditions, bounces, mix measurements).

If a tool fails with `AbletonOSC reply port is in use`, another process is talking to Live right now — usually an `ableton-osc-mcp` started by a different Claude/Cursor session. Close that session or let it sit idle for 60 seconds, then retry; no restart is needed. `ableton_diagnose` reports the same condition as `reply_port_busy: true`, and `lsof -nP -iUDP:11001` shows the holder.

---

## Troubleshooting & diagnostics

- **First check:** Run `ableton_diagnose` (or `ableton_diagnose` with `quick: true` for a fast ping). It reports AbletonOSC connectivity, Live API version, `reply_port_busy`, and per-capability patch readiness (`capabilities[]`).
- **Patch handlers not responding after `install-patch`:** **Fully restart Ableton Live.** Live caches `manager.py` imports at launch, so `/live/api/reload` alone is not enough the first time the patch is installed. Preview or target a non-standard directory with:
  ```bash
  ableton-osc-mcp install-patch --dry-run
  ableton-osc-mcp install-patch --target "/path/to/AbletonOSC"
  ```
  See [`remote-script/README.md`](../remote-script/README.md) for manual installation steps and the complete endpoint list.
- **macOS "cannot be opened because the developer cannot be verified" (pre-built binary):** Remove the quarantine attribute:
  ```bash
  chmod +x ableton-osc-mcp-darwin-*
  xattr -d com.apple.quarantine ableton-osc-mcp-darwin-*
  ```
- **URL analysis fails:** `ableton_analyze_audio` in `url` mode requires `yt-dlp` and `ffmpeg` on `PATH`. Local `.wav`/`.aif` analysis has no external binary dependencies.

---

## How OSC works & comparison with `ableton-mcp`

### What is OSC?

[OSC (Open Sound Control)](https://opensoundcontrol.stanford.edu/) is a network protocol designed for real-time communication between music software and hardware. It uses UDP for low-latency messaging, making it ideal for music applications where speed matters more than guaranteed delivery.

### Communication Flow

1. **AI Assistant → `ableton-osc-mcp`**: MCP protocol over stdio (JSON-RPC)
2. **`ableton-osc-mcp` → AbletonOSC**: OSC messages over UDP (port `11000`)
3. **AbletonOSC → `ableton-osc-mcp`**: OSC responses over UDP (port `11001`)
4. **AbletonOSC → Ableton Live**: Direct access to Live Object Model (internal API)

The MCP server acts as a **translator** between MCP tool calls and OSC messages.

### Comparison with `ableton-mcp`

There is another Ableton MCP implementation: [ableton-mcp](https://github.com/ahujasid/ableton-mcp). Here is how they differ:

| | `ableton-osc-mcp` (this project) | `ableton-mcp` |
|---|---|---|
| **Remote Script** | [AbletonOSC](https://github.com/ideoforms/AbletonOSC) (existing OSS + modular patch) | Custom implementation |
| **Protocol** | OSC / UDP (standard) | JSON over TCP sockets |
| **Language** | Go | Python |
| **Approach** | Uses standard OSC protocol | Custom protocol |

From an MCP client's perspective, both feel similar for basic session operations. The main difference is the underlying transport and Remote Script:

- **Choose `ableton-osc-mcp`** if you prefer standard OSC/UDP, a single zero-dependency Go binary, or want to reuse AbletonOSC alongside other tools.
- **Choose `ableton-mcp`** if you prefer a Python codebase or a custom socket protocol tailored specifically to its own script.
