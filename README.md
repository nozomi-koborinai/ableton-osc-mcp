# ableton-osc-mcp

![ableton-osc-mcp banner](assets/hero.png)

An MCP (Model Context Protocol) server for controlling **Ableton Live** via [AbletonOSC](https://github.com/ideoforms/AbletonOSC), written in Go with [`mcp-go`](https://github.com/mark3labs/mcp-go). It lets AI assistants (Claude, Cursor, etc.) compose MIDI, shape mixes, audition variants, analyze audio references, and arrange songs directly inside Live.

[![Go 1.27+](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Releases](https://img.shields.io/github/v/release/nozomi-koborinai/ableton-osc-mcp)](https://github.com/nozomi-koborinai/ableton-osc-mcp/releases)

**[Quick Start](#quick-start)** · **[Features](#features)** · **[Tools (42) & Resources (5)](docs/tools.md)** · **[Workflows](docs/workflows.md)** · **[Configuration & Versions](docs/configuration.md)** · **[Remote Script Patch](remote-script/README.md)**

---

## Quick Start

> **Requirements:** macOS or Windows with **Ableton Live 11+** (primary development target: **Live 11.0.12** — see [Supported Ableton Live versions](docs/configuration.md#supported-ableton-live-versions)).

### 1. Install `ableton-osc-mcp`

**Homebrew (macOS/Linux — recommended):**

```bash
brew tap nozomi-koborinai/tap
brew install ableton-osc-mcp
```

Verify the install (and upgrade future releases with `brew upgrade ableton-osc-mcp`):

```bash
ableton-osc-mcp --version
```

<details>
<summary>Alternative installs: Pre-built binaries &amp; building from source (Go 1.27+)</summary>

**Pre-built binaries** from [GitHub Releases](https://github.com/nozomi-koborinai/ableton-osc-mcp/releases): `ableton-osc-mcp-darwin-arm64`, `ableton-osc-mcp-darwin-amd64`, `ableton-osc-mcp-linux-amd64`, `ableton-osc-mcp-windows-amd64.exe`. On macOS, clear quarantine before running:

```bash
chmod +x ableton-osc-mcp-darwin-*
xattr -d com.apple.quarantine ableton-osc-mcp-darwin-*
```

**From source (Go 1.27+):**

```bash
git clone https://github.com/nozomi-koborinai/ableton-osc-mcp.git
cd ableton-osc-mcp
go build -o ableton-osc-mcp .
```

</details>

### 2. Set up AbletonOSC & apply the patch

Install [AbletonOSC](https://github.com/ideoforms/AbletonOSC) into Live's Remote Scripts folder, then run `install-patch` to apply the embedded handlers (Browser loading, dB mixer, Simpler, envelopes, Arrangement, and Master — no `git clone` of this repo required):

```bash
# macOS
git clone https://github.com/ideoforms/AbletonOSC.git /tmp/AbletonOSC
mkdir -p ~/Music/Ableton/User\ Library/Remote\ Scripts
cp -r /tmp/AbletonOSC ~/Music/Ableton/User\ Library/Remote\ Scripts/AbletonOSC

# Apply the embedded patch
ableton-osc-mcp install-patch
```

<details>
<summary>Windows installation commands (PowerShell / Command Prompt)</summary>

**PowerShell:**
```powershell
git clone https://github.com/ideoforms/AbletonOSC.git $env:TEMP\AbletonOSC
Copy-Item -Recurse $env:TEMP\AbletonOSC "$env:USERPROFILE\Documents\Ableton\User Library\Remote Scripts\AbletonOSC"
ableton-osc-mcp install-patch
```

**Command Prompt:**
```cmd
git clone https://github.com/ideoforms/AbletonOSC.git %TEMP%\AbletonOSC
xcopy /E /I %TEMP%\AbletonOSC "%USERPROFILE%\Documents\Ableton\User Library\Remote Scripts\AbletonOSC"
ableton-osc-mcp install-patch
```

</details>

Then enable it in Ableton Live:

1. Open (or **fully restart**) Ableton Live → **Preferences** → **Link / Tempo / MIDI**
2. Under **Control Surface**, select **AbletonOSC**
3. If Live was already open, restart it once so the patched `manager.py` loads (`/live/api/reload` alone is not enough on first install)

See [`remote-script/README.md`](remote-script/README.md) for `--dry-run`, `--target`, manual installation, and the full OSC endpoint list.

<img src="assets/preferences.png" alt="AbletonOSC Control Surface settings" width="480">

### 3. Connect your MCP client

Check your binary path with `which ableton-osc-mcp` (`/opt/homebrew/bin/ableton-osc-mcp` on Apple Silicon, `/usr/local/bin/ableton-osc-mcp` on Intel/Linux). Running `ableton-osc-mcp` with no arguments starts the stdio MCP server.

- **Cursor** (`.cursor/mcp.json`) or **Claude Desktop** (`~/Library/Application Support/Claude/claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "ableton-osc-mcp": {
      "command": "/opt/homebrew/bin/ableton-osc-mcp"
    }
  }
}
```

- **Claude Code:** `claude mcp add ableton-osc-mcp -- /opt/homebrew/bin/ableton-osc-mcp`

Ask your assistant *"Diagnose the AbletonOSC connection and patches"* (`ableton_diagnose`) to verify everything is connected.

## Features

- **42 cohesive MCP tools + 5 read-only MCP Resources** with accurate MCP annotations and `confirm: false` dry-run previews on destructive operations.
- **Session, tracks & unified Master control**: full session snapshots (`ableton_snapshot`), MIDI/audio/return track lifecycle, and `track_index: -1` for Master levels, meters, devices, and Browser loads.
- **MIDI clip notation, audio editing & Browser loading**: text-based MIDI read/write with stale-edit and round-trip checks, audio pitch/warp/region chops, clip envelopes, Simpler slicing, Live Browser loads, and local Splice search/load (Live 12.0.5+).
- **Bar-synced auditions & taste memory**: audition 2–8 clip, dB mix, or device bypass variants back to back with automatic restore and one-call commit (`ableton_audition`), A/B variation recipes, mix snapshots, and local taste profiles.
- **Arrangement, bouncing & delivery**: lay out song sections on the Arrangement timeline (`ableton_write_arrangement`), bounce whole songs with reverb/delay tails (`ableton_bounce_session_pass`), and finalize delivery WAVs (`ableton_finalize_audio`, works without Live).
- **Audio analysis & mix measurement**: analyze local `.wav`/`.aif` files or `http(s)`/YouTube URLs (`ableton_analyze_audio`, including `deep: true` beat grid, extended harmony, and drum grid), compare against saved reference mix profiles, and measure Live's master output via Resampling (`ableton_measure_mix`).
- **Diagnostics & raw OSC**: check connection, Live version, and patch readiness (`ableton_diagnose`), autogain tracks, or send raw OSC messages (`ableton_osc_send`).

## How it Works

```mermaid
flowchart LR
    AI["AI Assistant<br/>(Claude / Cursor)"] <-->|"MCP (stdio)<br/>JSON-RPC"| Server["ableton-osc-mcp<br/>(Go + mcp-go)"]
    Server <-->|"OSC / UDP<br/>ports 11000–11001"| OSC["AbletonOSC<br/>(Python Remote Script)"]
    OSC <--> Live["Ableton Live<br/>(Live Object Model)"]
```

`ableton-osc-mcp` translates MCP tool calls and resource reads into standard OSC/UDP messages handled by AbletonOSC inside Live. See [How OSC works & comparison with `ableton-mcp`](docs/configuration.md#how-osc-works--comparison-with-ableton-mcp) for details.

## Example Prompts

- **Setup & Diagnostics:** *"Diagnose the AbletonOSC connection and patches"* · *"Set the tempo to 140 BPM and set up a Street Kit drum track with a four-on-floor pattern"*
- **Composition & Clips:** *"Write three hat patterns into free slots and audition them against what's playing now"* · *"Warp that audio sample to the project tempo"*
- **Audition & Mixing:** *"Let me hear the 808 as it is, 2 dB down and 4 dB down, four bars each"* · *"B it is — commit it and remember that I picked it"* · *"Autogain the drum and bass tracks while the beat is playing"*
- **Analysis & Reference:** *"Analyze this YouTube track from 0:20 to 1:30 and save it as reference 'envy'"* · *"Go deep on that reference: what is the chord loop in degrees, and where do the kicks and claps fall?"* · *"Measure 8 bars of the hook scene against references envy (0.6) and crayon (0.4)"*
- **Arrangement & Delivery:** *"Bounce the song — intro 4, hook 8, verse 16, hook 8 — and finalize a 44.1k/24-bit WAV"* · *"Lay that structure out in the Arrangement"*

## Documentation

| Guide | Contents |
|-------|----------|
| **[Tools & MCP Resources](docs/tools.md)** | Complete reference for all 42 MCP tools and 5 read-only MCP Resources |
| **[Workflows & Audio Analysis](docs/workflows.md)** | Audition workflow, song bounce/arrangement/delivery, deep audio analysis, Splice, and full prompt gallery |
| **[Configuration & Versions](docs/configuration.md)** | Supported Live versions, env vars, multi-session port `11001`, troubleshooting, and `ableton-mcp` comparison |
| **[Remote Script Patch](remote-script/README.md)** | Modular patch architecture, CLI/manual install, and full list of added OSC endpoints |

## Built With

- [Go](https://go.dev/) — Native single-binary implementation
- [mcp-go](https://github.com/mark3labs/mcp-go) — Go Model Context Protocol SDK
- [AbletonOSC](https://github.com/ideoforms/AbletonOSC) — Open-source OSC Remote Script for Ableton Live

## Related Projects

- [AbletonOSC](https://github.com/ideoforms/AbletonOSC) — OSC interface for Ableton Live (used by this project)
- [ableton-mcp](https://github.com/ahujasid/ableton-mcp) — Alternative MCP implementation ([comparison](docs/configuration.md#comparison-with-ableton-mcp))

## Contributing

Contributions are welcome — feel free to open an issue or submit a Pull Request.

## License

MIT License — see [LICENSE](LICENSE) for details.
