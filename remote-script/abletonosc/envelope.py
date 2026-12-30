"""Session clip automation envelope OSC handlers."""

from typing import Any, Tuple

from .handler import AbletonOSCHandler
from .patch_common import track_or_none


class EnvelopeHandler(AbletonOSCHandler):
    def __init__(self, manager):
        super().__init__(manager)
        self.class_identifier = "envelope"

    def init_api(self):
        # Session clip automation envelopes (Live 11: insert_step / value_at_time)
        # device_index=-1 selects mixer: param 0=volume, 1=panning, 2+N=send N.
        def _resolve_clip(track_index, clip_index):
            track = track_or_none(self.song, track_index)
            if track is None:
                return None, None, "invalid_track_index"
            if clip_index < 0 or clip_index >= len(track.clip_slots):
                return None, None, "invalid_clip_index"
            clip = track.clip_slots[clip_index].clip
            if clip is None:
                return track, None, "no_clip"
            return track, clip, None

        def _resolve_envelope_param(track, device_index, parameter_index):
            if device_index == -1:
                mixer = track.mixer_device
                if parameter_index == 0:
                    return mixer.volume, None
                if parameter_index == 1:
                    return mixer.panning, None
                send_i = int(parameter_index) - 2
                if send_i < 0 or send_i >= len(mixer.sends):
                    return None, "invalid_send_index"
                return mixer.sends[send_i], None
            if device_index < 0 or device_index >= len(track.devices):
                return None, "invalid_device_index"
            device = track.devices[device_index]
            if parameter_index < 0 or parameter_index >= len(device.parameters):
                return None, "invalid_parameter_index"
            return device.parameters[parameter_index], None

        def clip_get_has_envelopes_handler(params: Tuple[Any]):
            """Params: track_index, clip_index. Reply: (t, c, has_envelopes)."""
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            clip_index = int(params[1])
            _track, clip, err = _resolve_clip(track_index, clip_index)
            if err is not None:
                return (track_index, clip_index, err)
            try:
                has = bool(clip.has_envelopes)
            except Exception:
                has = False
            return (track_index, clip_index, has)

        def clip_envelope_get_handler(params: Tuple[Any]):
            """Params: track, clip, device_index, param_index [, start, end, step].
            Samples value_at_time across [start,end] (default 0..clip.length, step 0.25).
            Reply: (t, c, "ok"|"missing"|err, param_name, *time,value pairs)
            """
            if len(params) < 4:
                return ("error", "missing_args")
            track_index = int(params[0])
            clip_index = int(params[1])
            device_index = int(params[2])
            parameter_index = int(params[3])
            track, clip, err = _resolve_clip(track_index, clip_index)
            if err is not None:
                return (track_index, clip_index, err)
            param, perr = _resolve_envelope_param(track, device_index, parameter_index)
            if perr is not None:
                return (track_index, clip_index, perr)
            try:
                env = clip.automation_envelope(param)
            except Exception as exc:
                return (track_index, clip_index, "error", str(exc))
            pname = str(param.name)
            if env is None:
                return (track_index, clip_index, "missing", pname)
            try:
                length = float(clip.length)
            except Exception:
                length = 4.0
            start = float(params[4]) if len(params) > 4 else 0.0
            end = float(params[5]) if len(params) > 5 else length
            step = float(params[6]) if len(params) > 6 else 0.25
            if step <= 0:
                step = 0.25
            if end < start:
                start, end = end, start
            samples = []
            t = start
            # Cap samples to keep OSC replies bounded.
            max_points = 257
            while t <= end + 1e-9 and len(samples) < max_points * 2:
                try:
                    v = float(env.value_at_time(t))
                except Exception:
                    v = 0.0
                samples.append(t)
                samples.append(v)
                t += step
            return (track_index, clip_index, "ok", pname) + tuple(samples)

        def clip_envelope_set_steps_handler(params: Tuple[Any]):
            """Params: track, clip, device_index, param_index, clear_flag,
            then repeating (time, duration, value).
            clear_flag: 1 clears the envelope before inserting.
            Reply: (t, c, "ok", num_steps, param_name) or (t, c, err[, detail]).
            """
            if len(params) < 5:
                return ("error", "missing_args")
            track_index = int(params[0])
            clip_index = int(params[1])
            device_index = int(params[2])
            parameter_index = int(params[3])
            clear_flag = int(params[4])
            steps_raw = params[5:]
            if len(steps_raw) % 3 != 0:
                return (track_index, clip_index, "error", "steps_must_be_triples")
            track, clip, err = _resolve_clip(track_index, clip_index)
            if err is not None:
                return (track_index, clip_index, err)
            param, perr = _resolve_envelope_param(track, device_index, parameter_index)
            if perr is not None:
                return (track_index, clip_index, perr)
            pname = str(param.name)
            try:
                env = clip.automation_envelope(param)
            except Exception:
                env = None
            if env is None:
                try:
                    env = clip.create_automation_envelope(param)
                except Exception as exc:
                    return (track_index, clip_index, "error", "create", str(exc))
            if clear_flag:
                try:
                    clip.clear_envelope(param)
                    env = clip.create_automation_envelope(param)
                except Exception as exc:
                    return (track_index, clip_index, "error", "clear", str(exc))
            count = 0
            for i in range(0, len(steps_raw), 3):
                time_b = float(steps_raw[i])
                duration = float(steps_raw[i + 1])
                value = float(steps_raw[i + 2])
                try:
                    env.insert_step(time_b, duration, value)
                except Exception as exc:
                    return (track_index, clip_index, "error", "insert_step", str(exc), count)
                count += 1
            return (track_index, clip_index, "ok", count, pname)

        def clip_envelope_clear_handler(params: Tuple[Any]):
            """Params: track, clip, device_index, param_index.
            Reply: (t, c, "cleared"|"missing"|err, param_name?).
            """
            if len(params) < 4:
                return ("error", "missing_args")
            track_index = int(params[0])
            clip_index = int(params[1])
            device_index = int(params[2])
            parameter_index = int(params[3])
            track, clip, err = _resolve_clip(track_index, clip_index)
            if err is not None:
                return (track_index, clip_index, err)
            param, perr = _resolve_envelope_param(track, device_index, parameter_index)
            if perr is not None:
                return (track_index, clip_index, perr)
            pname = str(param.name)
            try:
                env = clip.automation_envelope(param)
            except Exception:
                env = None
            if env is None:
                return (track_index, clip_index, "missing", pname)
            try:
                clip.clear_envelope(param)
            except Exception as exc:
                return (track_index, clip_index, "error", str(exc))
            return (track_index, clip_index, "cleared", pname)

        def clip_envelope_clear_all_handler(params: Tuple[Any]):
            """Params: track, clip. Reply: (t, c, "cleared"|"noop"|err)."""
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            clip_index = int(params[1])
            _track, clip, err = _resolve_clip(track_index, clip_index)
            if err is not None:
                return (track_index, clip_index, err)
            try:
                has = bool(clip.has_envelopes)
            except Exception:
                has = False
            if not has:
                return (track_index, clip_index, "noop")
            try:
                clip.clear_all_envelopes()
            except Exception as exc:
                return (track_index, clip_index, "error", str(exc))
            return (track_index, clip_index, "cleared")

        self.osc_server.add_handler("/live/clip/get/has_envelopes", clip_get_has_envelopes_handler)
        self.osc_server.add_handler("/live/clip/envelope/get", clip_envelope_get_handler)
        self.osc_server.add_handler("/live/clip/envelope/set_steps", clip_envelope_set_steps_handler)
        self.osc_server.add_handler("/live/clip/envelope/clear", clip_envelope_clear_handler)
        self.osc_server.add_handler("/live/clip/envelope/clear_all", clip_envelope_clear_all_handler)
