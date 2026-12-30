"""Extended device OSC handlers: parameter display strings, delete, and sidechain routing."""

import re
from typing import Any, Tuple

from .handler import AbletonOSCHandler
from .patch_common import resolve_device, track_or_none


class DeviceExtHandler(AbletonOSCHandler):
    def __init__(self, manager):
        super().__init__(manager)
        self.class_identifier = "device_ext"

    def init_api(self):
        def device_get_parameters_value_string_handler(params: Tuple[Any]):
            """Params: track_index, device_index.

            Returns UI-friendly display strings for every parameter of a device
            (e.g. "37.0 Hz", "1/2", "Ins"). Stock AbletonOSC only exposes this per
            single parameter (/live/device/get/parameter/value_string), which is too
            many round-trips for devices with many parameters (e.g. EQ Eight has 84).
            Reply: (track_index, device_index, *display_strings) aligned with the
            /live/device/get/parameters/* lists.
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = resolve_device(self.song, track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            strings = []
            for parameter in device.parameters:
                try:
                    strings.append(str(parameter.str_for_value(parameter.value)))
                except Exception:
                    strings.append("")
            return (track_index, device_index, *strings)

        def device_set_parameter_string_handler(params: Tuple[Any]):
            """Params: track_index, device_index, parameter_index, target_string.

            Sets a device parameter from a human-readable string. Three strategies:
            1. Enum params with value_items (e.g. Mix Type) -> match by name.
            2. Stepped params (e.g. Interval "1/2", Filter On "On") -> integer scan
               for an exact display match.
            3. Continuous params (e.g. "180 Hz", "-3.5 dB", "50 %") -> monotonic
               binary search over str_for_value, normalizing Hz/kHz.
            Reply: (track_index, device_index, parameter_index, status, value, display),
            or (..., "no_match", target, *options) when an enum value is not found.
            """
            if len(params) < 4:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            parameter_index = int(params[2])
            target = str(params[3]).strip()
            device, err = resolve_device(self.song, track_index, device_index)
            if err is not None:
                return (track_index, device_index, parameter_index, err)
            if parameter_index < 0 or parameter_index >= len(device.parameters):
                return (track_index, device_index, parameter_index, "invalid_parameter_index")
            parameter = device.parameters[parameter_index]

            def display_of(value):
                try:
                    return str(parameter.str_for_value(value))
                except Exception:
                    return ""

            def numeric_in(text):
                text = str(text)
                match = re.search(r"-?\d+(?:\.\d+)?", text)
                if match is None:
                    return None
                value = float(match.group())
                lowered = text.lower()
                if "khz" in lowered:
                    value *= 1000.0
                return value

            # Strategy 1: enumerated parameter with named items.
            try:
                items = [str(x) for x in parameter.value_items]
            except Exception:
                items = []
            if items:
                target_lower = target.lower()
                chosen = None
                for i, item in enumerate(items):
                    if item == target:
                        chosen = i
                        break
                if chosen is None:
                    for i, item in enumerate(items):
                        if item.lower() == target_lower:
                            chosen = i
                            break
                if chosen is None and target_lower:
                    for i, item in enumerate(items):
                        if target_lower in item.lower():
                            chosen = i
                            break
                if chosen is None:
                    return (track_index, device_index, parameter_index, "no_match", target, *items)
                try:
                    parameter.value = float(parameter.min) + chosen
                except Exception as exc:
                    return (track_index, device_index, parameter_index, "error", str(exc))
                return (track_index, device_index, parameter_index, "set", parameter.value, display_of(parameter.value))

            # Strategy 2: stepped integer parameter matched by exact display string.
            steps = int(round(float(parameter.max) - float(parameter.min)))
            if 1 <= steps <= 512:
                target_lower = target.lower()
                for step in range(steps + 1):
                    candidate = float(parameter.min) + step
                    if display_of(candidate).lower() == target_lower:
                        try:
                            parameter.value = candidate
                        except Exception as exc:
                            return (track_index, device_index, parameter_index, "error", str(exc))
                        return (track_index, device_index, parameter_index, "set", parameter.value, display_of(parameter.value))

            # Strategy 3: continuous parameter resolved by monotonic binary search.
            target_num = numeric_in(target)
            if target_num is not None:
                lo = float(parameter.min)
                hi = float(parameter.max)
                lo_num = numeric_in(display_of(lo))
                hi_num = numeric_in(display_of(hi))
                if lo_num is not None and hi_num is not None and lo_num != hi_num:
                    increasing = hi_num >= lo_num
                    best = lo
                    for _ in range(48):
                        mid = (lo + hi) / 2.0
                        mid_num = numeric_in(display_of(mid))
                        if mid_num is None:
                            break
                        best = mid
                        if abs(mid_num - target_num) < 1e-6:
                            break
                        if (mid_num < target_num) == increasing:
                            lo = mid
                        else:
                            hi = mid
                    try:
                        parameter.value = best
                    except Exception as exc:
                        return (track_index, device_index, parameter_index, "error", str(exc))
                    return (track_index, device_index, parameter_index, "set", parameter.value, display_of(parameter.value))

            return (track_index, device_index, parameter_index, "no_match", target)

        def device_delete_handler(params: Tuple[Any]):
            """Params: track_index, device_index.

            Deletes a device and reports the device count before/after so the caller
            can confirm success. Stock /live/track/delete_device returns nothing,
            which makes success indistinguishable from a timeout.
            Reply: (track_index, device_index, status, device_name, before, after).
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            track = track_or_none(self.song, track_index)
            if track is None:
                return (track_index, device_index, "invalid_track_index")
            if device_index < 0 or device_index >= len(track.devices):
                return (track_index, device_index, "invalid_device_index")
            devices_before = len(track.devices)
            device_name = str(track.devices[device_index].name)
            try:
                track.delete_device(device_index)
            except Exception as exc:
                return (track_index, device_index, "error", str(exc))
            return (track_index, device_index, "deleted", device_name, devices_before, len(track.devices))

        def _resolve_routable_device(track_index, device_index):
            device, err = resolve_device(self.song, track_index, device_index)
            if err is not None:
                return None, err
            if not hasattr(device, "available_input_routing_types"):
                return None, "unsupported"
            return device, None

        def device_get_available_input_routing_types_handler(params: Tuple[Any]):
            """Params: track_index, device_index.
            Reply: (track, device, "ok", *type_names) or (track, device, err).
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = _resolve_routable_device(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            names = [str(t.display_name) for t in device.available_input_routing_types]
            return (track_index, device_index, "ok") + tuple(names)

        def device_get_available_input_routing_channels_handler(params: Tuple[Any]):
            """Params: track_index, device_index.
            Reply: (track, device, "ok", *channel_names) or (track, device, err).
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = _resolve_routable_device(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            if not hasattr(device, "available_input_routing_channels"):
                return (track_index, device_index, "unsupported")
            names = [str(c.display_name) for c in device.available_input_routing_channels]
            return (track_index, device_index, "ok") + tuple(names)

        def device_get_input_routing_type_handler(params: Tuple[Any]):
            """Params: track_index, device_index.
            Reply: (track, device, "ok", type_name) or (track, device, err).
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = _resolve_routable_device(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            try:
                name = str(device.input_routing_type.display_name)
            except Exception as exc:
                return (track_index, device_index, "error", str(exc))
            return (track_index, device_index, "ok", name)

        def device_set_input_routing_type_handler(params: Tuple[Any]):
            """Params: track_index, device_index, type_name.
            Reply: (track, device, "set", type_name) or (track, device, "not_found", type_name, *options)
            or (track, device, err).
            """
            if len(params) < 3:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            type_name = str(params[2])
            device, err = _resolve_routable_device(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            for routing_type in device.available_input_routing_types:
                if str(routing_type.display_name) == type_name:
                    try:
                        device.input_routing_type = routing_type
                    except Exception as exc:
                        return (track_index, device_index, "error", str(exc))
                    return (track_index, device_index, "set", type_name)
            options = [str(t.display_name) for t in device.available_input_routing_types]
            return (track_index, device_index, "not_found", type_name) + tuple(options)

        def device_get_input_routing_channel_handler(params: Tuple[Any]):
            """Params: track_index, device_index.
            Reply: (track, device, "ok", channel_name) or (track, device, err).
            """
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            device, err = _resolve_routable_device(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            if not hasattr(device, "input_routing_channel"):
                return (track_index, device_index, "unsupported")
            try:
                name = str(device.input_routing_channel.display_name)
            except Exception as exc:
                return (track_index, device_index, "error", str(exc))
            return (track_index, device_index, "ok", name)

        def device_set_input_routing_channel_handler(params: Tuple[Any]):
            """Params: track_index, device_index, channel_name.
            Reply: (track, device, "set", channel_name) or (track, device, "not_found", ...).
            """
            if len(params) < 3:
                return ("error", "missing_args")
            track_index = int(params[0])
            device_index = int(params[1])
            channel_name = str(params[2])
            device, err = _resolve_routable_device(track_index, device_index)
            if err is not None:
                return (track_index, device_index, err)
            if not hasattr(device, "available_input_routing_channels"):
                return (track_index, device_index, "unsupported")
            for channel in device.available_input_routing_channels:
                if str(channel.display_name) == channel_name:
                    try:
                        device.input_routing_channel = channel
                    except Exception as exc:
                        return (track_index, device_index, "error", str(exc))
                    return (track_index, device_index, "set", channel_name)
            options = [str(c.display_name) for c in device.available_input_routing_channels]
            return (track_index, device_index, "not_found", channel_name) + tuple(options)

        self.osc_server.add_handler(
            "/live/device/get/parameters/value_string",
            device_get_parameters_value_string_handler,
        )
        self.osc_server.add_handler(
            "/live/device/set/parameter/string",
            device_set_parameter_string_handler,
        )
        self.osc_server.add_handler("/live/device/delete", device_delete_handler)
        self.osc_server.add_handler(
            "/live/device/get/available_input_routing_types",
            device_get_available_input_routing_types_handler,
        )
        self.osc_server.add_handler(
            "/live/device/get/available_input_routing_channels",
            device_get_available_input_routing_channels_handler,
        )
        self.osc_server.add_handler(
            "/live/device/get/input_routing_type",
            device_get_input_routing_type_handler,
        )
        self.osc_server.add_handler(
            "/live/device/set/input_routing_type",
            device_set_input_routing_type_handler,
        )
        self.osc_server.add_handler(
            "/live/device/get/input_routing_channel",
            device_get_input_routing_channel_handler,
        )
        self.osc_server.add_handler(
            "/live/device/set/input_routing_channel",
            device_set_input_routing_channel_handler,
        )
