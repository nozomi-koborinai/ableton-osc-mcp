"""Simpler playback, slicing, and slice-map OSC handlers."""

from typing import Any, Tuple

from .handler import AbletonOSCHandler
from .patch_common import resolve_device


class SimplerHandler(AbletonOSCHandler):
    def __init__(self, manager):
        super().__init__(manager)
        self.class_identifier = "simpler"

    def init_api(self):
        def _resolve_simpler(track_index: int, device_index: int):
            """Return (simpler_device, None) or (None, error_status)."""
            device, err = resolve_device(self.song, track_index, device_index)
            if err is not None:
                return None, err
            # Simpler (class_name "OriginalSimpler") exposes playback_mode; other
            # devices do not, so this doubles as a type guard.
            if not hasattr(device, "playback_mode"):
                return None, "not_simpler"
            return device, None

        def device_simpler_get_handler(params: Tuple[Any]):
            """Params: track_index, device_index.

            Reply: (track, device, "ok", playback_mode, slicing_playback_mode,
                    slicing_style, slicing_beat_division, num_slices, has_sample).
            slicing_style / slicing_beat_division are -1 when no sample is loaded.
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = _resolve_simpler(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            slicing_style = -1
            slicing_beat_division = -1
            num_slices = 0
            has_sample = 0
            try:
                sample = device.sample
            except Exception:
                sample = None
            if sample is not None:
                has_sample = 1
                try:
                    slicing_style = int(sample.slicing_style)
                except Exception:
                    pass
                try:
                    slicing_beat_division = int(sample.slicing_beat_division)
                except Exception:
                    pass
                try:
                    num_slices = len(sample.slices)
                except Exception:
                    pass
            return (
                track_index,
                device_index,
                "ok",
                int(device.playback_mode),
                int(device.slicing_playback_mode),
                slicing_style,
                slicing_beat_division,
                num_slices,
                has_sample,
            )

        def device_simpler_set_handler(params: Tuple[Any]):
            """Params: track_index, device_index, property, value (int).

            property in {playback_mode, slicing_playback_mode, slicing_style,
            slicing_beat_division}. Reply: (track, device, "set", property, value).
            """
            if len(params) < 4:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            prop = str(params[2])
            value = int(params[3])
            device, err = _resolve_simpler(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            try:
                if prop == "playback_mode":
                    device.playback_mode = value
                elif prop == "slicing_playback_mode":
                    device.slicing_playback_mode = value
                elif prop in ("slicing_style", "slicing_beat_division"):
                    sample = device.sample
                    if sample is None:
                        return (track_index, device_index, "no_sample", prop)
                    setattr(sample, prop, value)
                else:
                    return (track_index, device_index, "unknown_property", prop)
            except Exception as exc:
                return (track_index, device_index, "error", prop, str(exc))
            return (track_index, device_index, "set", prop, value)

        def device_simpler_get_slices_handler(params: Tuple[Any]):
            """Params: track_index, device_index.

            Reply: (track, device, "ok", sample_rate, sample_length, *slice_samples)
            where each slice value is a start position in samples; divide by
            sample_rate for seconds. Available since Live 11.
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = _resolve_simpler(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            try:
                sample = device.sample
            except Exception:
                sample = None
            if sample is None:
                return (track_index, device_index, "no_sample")
            try:
                sample_rate = int(sample.sample_rate)
            except Exception:
                sample_rate = 0
            try:
                sample_length = int(sample.length)
            except Exception:
                sample_length = 0
            try:
                slices = [int(s) for s in sample.slices]
            except Exception:
                slices = []
            return (track_index, device_index, "ok", sample_rate, sample_length, *slices)

        def device_simpler_set_slices_handler(params: Tuple[Any]):
            """Params: track_index, device_index, *slice_samples.

            Replaces the Simpler's manual slices with the provided list (sample
            frames): switches slicing_style to Manual (3), clears existing
            slices, then inserts each. Used to restore a saved slice preset onto
            the same sample. Reply: (track, device, "ok", num_slices) or
            (track, device, err[, detail]).
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            slice_samples = [int(p) for p in params[2:]]
            device, err = _resolve_simpler(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            try:
                sample = device.sample
            except Exception:
                sample = None
            if sample is None:
                return (track_index, device_index, "no_sample")
            try:
                sample.slicing_style = 3  # Manual
            except Exception:
                pass
            try:
                sample.clear_slices()
            except Exception as exc:
                return (track_index, device_index, "error", "clear_slices", str(exc))
            for value in slice_samples:
                try:
                    sample.insert_slice(int(value))
                except Exception as exc:
                    return (track_index, device_index, "error", "insert_slice", str(exc))
            try:
                num = len(sample.slices)
            except Exception:
                num = 0
            return (track_index, device_index, "ok", num)

        self.osc_server.add_handler("/live/device/simpler/get", device_simpler_get_handler)
        self.osc_server.add_handler("/live/device/simpler/set", device_simpler_set_handler)
        self.osc_server.add_handler("/live/device/simpler/get/slices", device_simpler_get_slices_handler)
        self.osc_server.add_handler("/live/device/simpler/set/slices", device_simpler_set_slices_handler)
