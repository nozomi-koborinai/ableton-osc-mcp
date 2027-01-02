# AbletonOSC Modular Patch

Adds Live Browser `load_item()`, extended device/Simpler/envelope/Arrangement/dB mixer handlers, and master-track mix helpers so MCP tools can control Live without drag-and-drop.

Developed and smoke-tested against **Ableton Live 11.0.12** (API label `11.0`). Some handlers (notably `create_audio_clip`) require Live **12.0.5+**; see the [supported-versions guide](../docs/configuration.md#supported-ableton-live-versions).

## Modules

| Module | Handler class | Responsibility |
|--------|---------------|----------------|
| `abletonosc/patch_common.py` | _(shared helpers)_ | dB display parsing/binary search, Arrangement range helpers, track/device resolution |
| `abletonosc/browser.py` | `BrowserHandler` | Browser search/list/load, preset hotswap, `create_audio_clip` |
| `abletonosc/device_ext.py` | `DeviceExtHandler` | Parameter display strings, string-based param setter, confirmed device delete, sidechain routing |
| `abletonosc/simpler.py` | `SimplerHandler` | Simpler playback/slicing state and slice maps |
| `abletonosc/envelope.py` | `EnvelopeHandler` | Session clip automation envelopes |
| `abletonosc/arrangement.py` | `ArrangementHandler` | Arrangement clip query, copy from Session, and range delete |
| `abletonosc/mixer_db.py` | `MixerDBHandler` | Track/send/song dB mixer queries and return tracks |
| `abletonosc/master.py` | `MasterHandler` | Master track volume, dB helpers, meters, devices, and parameters |

## What it adds

| OSC address | Args | Purpose |
|-------------|------|---------|
| `/live/browser/find` | `query` | Search loadable items (up to 20 paths) |
| `/live/track/load/browser_item` | `track_index`, `item_name` | Load by name onto a track |
| `/live/device/load/preset` | `track_index`, `device_index`, `preset_name` | Hotswap preset onto a device |
| `/live/browser/list_folder` | _(none)_ or `root_name`, `*path_parts` | List roots, or children under a folder |
| `/live/browser/load_at_path` | `track_index` (`-1`=master), `device_index`, `root_name`, `*path_parts`, `item_name` | Load by exact path |
| `/live/browser/debug` | _(none)_ | Dump browser roots (debug) |
| `/live/clip_slot/create_audio_clip` | `track_index`, `clip_index`, `absolute_path` | Create a session audio clip from a local file (Live 12.0.5+) |
| `/live/device/get/parameters/value_string` | `track_index`, `device_index` | All parameter display strings in one reply (e.g. `37.0 Hz`, `1/2`, `Ins`) |
| `/live/device/set/parameter/string` | `track_index`, `device_index`, `parameter_index`, `value` | Set a parameter from a display string (enum name, or numeric with unit like `180 Hz`) |
| `/live/device/delete` | `track_index`, `device_index` | Delete a device; replies with the device name and count before/after (stock delete is silent) |
| `/live/device/simpler/get` | `track_index`, `device_index` | Simpler state: playback_mode, slicing_playback_mode, slicing_style, slicing_beat_division, num_slices, has_sample |
| `/live/device/simpler/set` | `track_index`, `device_index`, `property`, `value` | Set a Simpler property (playback_mode / slicing_playback_mode / slicing_style / slicing_beat_division) |
| `/live/device/simpler/get/slices` | `track_index`, `device_index` | Slice map: sample_rate, sample_length, then slice start positions in samples |
| `/live/device/simpler/set/slices` | `track_index`, `device_index`, `*slice_samples` | Restore a manual slice map onto the same sample |
| `/live/clip/get/has_envelopes` | `track_index`, `clip_index` | Whether the Session clip has any envelopes |
| `/live/clip/envelope/get` | `track`, `clip`, `device_index` (`-1`=mixer), `param_index` [, `start`, `end`, `step`] | Sample envelope via `value_at_time` |
| `/live/clip/envelope/set_steps` | `track`, `clip`, `device_index`, `param_index`, `clear`, `*(time,duration,value)` | Create/write envelope steps |
| `/live/clip/envelope/clear` | `track`, `clip`, `device_index`, `param_index` | Clear one envelope |
| `/live/clip/envelope/clear_all` | `track`, `clip` | Clear all envelopes on the clip |
| `/live/song/get/return_tracks` | — | `(count, *names)` for return tracks (send indices) |
| `/live/track/get/arrangement_clips` | `track_index`, `from_beat`, `to_beat` (optional; negative = open) | Arrangement clips that overlap the range: `(track, count, name, start, end, ...)` in time order |
| `/live/track/delete_arrangement_clips` | `track_index`, `from_beat`, `to_beat` | Delete the Arrangement clips wholly inside the range (a clip that sticks out stays whole): `(track, "ok", deleted, still_touching)` |
| `/live/song/duplicate_clips_to_arrangement` | `"check"` or `"copy"`, `*(track_index, clip_index, start_beat)` | Copy Session clips into the Arrangement of their own track. `"check"` validates without changing anything (`clip_index` -1 checks room for a new MIDI clip on that track). Reply: `("ok", mode, count)` or `("error", mode, copied, track, clip, detail)` |
| `/live/track/get/volume_db` | `track_index` | Track volume as Live displays it: `(track, "-6.0 dB", raw)` |
| `/live/track/get/volume_for_db` | `track_index`, `db` | Raw fader value for a dB target (binary search over `str_for_value`; changes nothing): `(track, raw, display_at_raw, "ok"\|"out_of_range")` |
| `/live/track/get/send_db` / `send_for_db` | `track_index`, `send_index` [, `db`] | The same two for a send |
| `/live/song/get/track_volumes_db` | — | `(count, display0, raw0, …)` for every track in one reply |
| `/live/master/get/volume_db` / `volume_for_db` | — / `db` | The same two for the master volume |
| `/live/device/get/available_input_routing_types` | `track_index`, `device_index` | Sidechain sources (Compressor on Live 11+) |
| `/live/device/get/available_input_routing_channels` | `track_index`, `device_index` | Sidechain channels for the current source |
| `/live/device/get/input_routing_type` | `track_index`, `device_index` | Current sidechain source |
| `/live/device/set/input_routing_type` | `track_index`, `device_index`, `type_name` | Set sidechain source by display name |
| `/live/device/get/input_routing_channel` | `track_index`, `device_index` | Current sidechain channel |
| `/live/device/set/input_routing_channel` | `track_index`, `device_index`, `channel_name` | Set sidechain channel by display name |
| `/live/master/get/volume` | — | Master volume |
| `/live/master/set/volume` | `volume` | Set master volume |
| `/live/master/get/output_meter_level` / `left` / `right` | — | Master meters |
| `/live/master/get/devices/name` / `class_name` / `type` | — | Master devices |
| `/live/master/device/get/parameters/{name,value,min,max}` | `device_index` | Master device params |
| `/live/master/device/set/parameter/value` | `device_index`, `parameter_index`, `value` | Set master device param |

## Install (recommended: built-in CLI)

The `ableton-osc-mcp` binary embeds all patch files and patches `manager.py` / `abletonosc/__init__.py` directly — no git clone or Python required:

```bash
# Auto-detect default AbletonOSC folder under User Library
ableton-osc-mcp install-patch

# Preview changes without modifying disk
ableton-osc-mcp install-patch --dry-run

# Or specify a custom AbletonOSC path
ableton-osc-mcp install-patch --target "/path/to/AbletonOSC"
```

## Install (manual / from git checkout)

Assumes stock [AbletonOSC](https://github.com/ideoforms/AbletonOSC) is already at:

`~/Music/Ableton/User Library/Remote Scripts/AbletonOSC`

From this repository root:

```bash
ABLETONOSC="$HOME/Music/Ableton/User Library/Remote Scripts/AbletonOSC"

cp remote-script/abletonosc/*.py "$ABLETONOSC/abletonosc/"
python3 remote-script/apply_manager_patch.py "$ABLETONOSC"
```

Then **fully restart Ableton Live** (hot-reload is not enough after `manager.py` changes).

## Checking OSC addresses against upstream

AbletonOSC silently drops addresses it has no handler for. CI fetches a pinned AbletonOSC commit, applies this patch, and fails when an address the Go code sends is not registered. To run the same check locally:

```bash
ABLETONOSC_UPSTREAM_CHECK=1 go test . -run TestOSCAddresses -v -count=1
```

The pinned commit is `upstreamAbletonOSC` in `osc_addresses_test.go`.
