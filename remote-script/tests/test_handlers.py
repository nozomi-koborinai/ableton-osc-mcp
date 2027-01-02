"""Unit tests for all modular Remote Script OSC handlers using mocked Live objects."""

import sys
import types
import unittest

from test_mixer_db import fake_fader_display, load_patch_module


class _FakeLogger:
    def __init__(self):
        self.messages = []

    def info(self, msg):
        self.messages.append(("info", msg))

    def warning(self, msg):
        self.messages.append(("warning", msg))


class _FakeOSCServer:
    def __init__(self):
        self.handlers = {}
        self.duplicates = []

    def add_handler(self, address, fn):
        if address in self.handlers:
            self.duplicates.append(address)
        self.handlers[address] = fn


class _FakeParam:
    def __init__(self, name, value=0.5, lo=0.0, hi=1.0, str_fn=None, value_items=None):
        self.name = name
        self.value = value
        self.min = lo
        self.max = hi
        self._str_fn = str_fn or (lambda v: "%.2f" % v)
        if value_items is not None:
            self.value_items = value_items

    def str_for_value(self, v):
        return self._str_fn(v)


class _FakeRoutingOption:
    def __init__(self, display_name):
        self.display_name = display_name


class _FakeDevice:
    def __init__(self, name, class_name="AudioEffect", dev_type=2, parameters=None):
        self.name = name
        self.class_name = class_name
        self.type = dev_type
        self.parameters = list(parameters or [])


class _FakeCompressor(_FakeDevice):
    def __init__(self, name="Compressor"):
        super().__init__(name, class_name="Compressor2")
        self.available_input_routing_types = [
            _FakeRoutingOption("No Input"),
            _FakeRoutingOption("1-Kick"),
        ]
        self.available_input_routing_channels = [
            _FakeRoutingOption("Pre FX"),
            _FakeRoutingOption("Post FX"),
        ]
        self.input_routing_type = self.available_input_routing_types[0]
        self.input_routing_channel = self.available_input_routing_channels[0]


class _FakeSample:
    def __init__(self, sample_rate=44100, length=88200, slices=None):
        self.sample_rate = sample_rate
        self.length = length
        self.slicing_style = 0
        self.slicing_beat_division = 4
        self.slices = list(slices or [0, 22050, 44100])

    def clear_slices(self):
        self.slices = []

    def insert_slice(self, pos):
        self.slices.append(pos)


class _FakeSimpler(_FakeDevice):
    def __init__(self, sample=None):
        super().__init__("Simpler", class_name="OriginalSimpler", dev_type=1)
        self.playback_mode = 2
        self.slicing_playback_mode = 0
        self.sample = sample


class _FakeEnvelope:
    def __init__(self):
        self.steps = []

    def value_at_time(self, t):
        for start, dur, val in reversed(self.steps):
            if start <= t < start + dur:
                return val
        return 0.0

    def insert_step(self, t, duration, value):
        self.steps.append((t, duration, value))


class _FakeClip:
    def __init__(self, length=4.0):
        self.length = length
        self._envelopes = {}

    @property
    def has_envelopes(self):
        return bool(self._envelopes)

    def automation_envelope(self, param):
        return self._envelopes.get(id(param))

    def create_automation_envelope(self, param):
        env = _FakeEnvelope()
        self._envelopes[id(param)] = env
        return env

    def clear_envelope(self, param):
        self._envelopes.pop(id(param), None)

    def clear_all_envelopes(self):
        self._envelopes.clear()


class _FakeClipSlot:
    def __init__(self, clip=None, support_create_audio=True):
        self.clip = clip
        self.created_paths = []
        if support_create_audio:
            self.create_audio_clip = self._create_audio_clip

    def _create_audio_clip(self, path):
        self.created_paths.append(path)


class _FakeArrangementClip:
    def __init__(self, name, start_time, end_time):
        self.name = name
        self.start_time = start_time
        self.end_time = end_time


class _FakeMixerDevice:
    def __init__(self, volume=0.85, sends=None):
        self.volume = _FakeParam("Track Volume", volume, 0.0, 1.0, fake_fader_display)
        self.panning = _FakeParam("Track Panning", 0.0, -1.0, 1.0)
        self.sends = [
            _FakeParam(f"Send {i}", s, 0.0, 1.0, fake_fader_display)
            for i, s in enumerate(sends if sends is not None else [0.0])
        ]


class _FakeTrack:
    def __init__(self, name, has_midi_input=False, devices=None, clip_slots=None, arrangement_clips=None, volume=0.85):
        self.name = name
        self.has_midi_input = has_midi_input
        self.devices = list(devices or [])
        self.clip_slots = list(clip_slots or [])
        self.arrangement_clips = list(arrangement_clips or [])
        self.mixer_device = _FakeMixerDevice(volume=volume, sends=[0.5])
        self.output_meter_level = 0.42
        self.output_meter_left = 0.40
        self.output_meter_right = 0.44

    def delete_device(self, idx):
        del self.devices[idx]

    def delete_clip(self, clip):
        self.arrangement_clips.remove(clip)

    def duplicate_clip_to_arrangement(self, clip, destination_time):
        if not isinstance(clip, _FakeClip):
            raise TypeError("expected a Clip")
        self.arrangement_clips.append(_FakeArrangementClip("copy", destination_time, destination_time + clip.length))


class _FakeBrowserItem:
    def __init__(self, name, is_loadable=False, is_folder=False, children=None):
        self.name = name
        self.is_loadable = is_loadable
        self.is_folder = is_folder
        self.children = list(children or [])


class _FakeBrowser:
    def __init__(self):
        self.drums = _FakeBrowserItem(
            "Drums",
            is_folder=True,
            children=[_FakeBrowserItem("Street Kit.adg", is_loadable=True)],
        )
        self.audio_effects = _FakeBrowserItem(
            "Audio Effects",
            is_folder=True,
            children=[
                _FakeBrowserItem(
                    "EQ Eight",
                    is_folder=True,
                    children=[_FakeBrowserItem("Low Cut.adv", is_loadable=True)],
                )
            ],
        )
        self.user_folders = []
        self.user_library = _FakeBrowserItem("User Library", is_folder=True, children=[])
        self.loaded = []

    def load_item(self, item):
        self.loaded.append(item.name)


class _FakeSongView:
    def __init__(self):
        self.selected_track = None
        self.hotswap_target = None


class _FakeSong:
    def __init__(self, tracks, master_track, return_tracks=None):
        self.tracks = list(tracks)
        self.master_track = master_track
        self.return_tracks = list(return_tracks or [])
        self.view = _FakeSongView()


class _FakeManager:
    def __init__(self, song):
        self.song = song
        self.osc_server = _FakeOSCServer()
        self.logger = _FakeLogger()


class ModularHandlersTest(unittest.TestCase):
    def setUp(self):
        self.browser_obj = _FakeBrowser()
        live_mod = types.ModuleType("Live")
        app = types.SimpleNamespace(browser=self.browser_obj)
        live_mod.Application = types.SimpleNamespace(get_application=lambda: app)
        sys.modules["Live"] = live_mod

        self.enum_param = _FakeParam(
            "Mix Type",
            value=0.0,
            lo=0.0,
            hi=2.0,
            str_fn=lambda v: ["Ins", "Send", "Aux"][int(round(v))],
            value_items=["Ins", "Send", "Aux"],
        )
        self.step_param = _FakeParam(
            "Filter On",
            value=0.0,
            lo=0.0,
            hi=1.0,
            str_fn=lambda v: "On" if int(round(v)) == 1 else "Off",
        )
        self.freq_param = _FakeParam(
            "Frequency",
            value=0.5,
            lo=0.0,
            hi=1.0,
            str_fn=lambda v: "%.1f Hz" % (20.0 + v * 1980.0),
        )
        self.eq_device = _FakeDevice("EQ Eight", parameters=[self.enum_param, self.step_param, self.freq_param])
        self.compressor = _FakeCompressor()
        self.simpler = _FakeSimpler(sample=_FakeSample())
        self.clip = _FakeClip(length=4.0)

        self.track0 = _FakeTrack(
            "Drums",
            has_midi_input=True,
            devices=[self.eq_device, self.compressor, self.simpler],
            clip_slots=[_FakeClipSlot(clip=self.clip)],
            arrangement_clips=[
                _FakeArrangementClip("Intro", 0.0, 16.0),
                _FakeArrangementClip("Hook", 16.0, 24.0),
                _FakeArrangementClip("Vocal", 20.0, 40.0),
            ],
            volume=0.85,
        )
        self.track1 = _FakeTrack(
            "Audio",
            has_midi_input=False,
            clip_slots=[_FakeClipSlot(support_create_audio=True), _FakeClipSlot(support_create_audio=False)],
            volume=0.7,
        )
        self.master = _FakeTrack(
            "Master",
            devices=[_FakeDevice("Limiter", class_name="Limiter", dev_type=2, parameters=[_FakeParam("Gain", 0.5)])],
            volume=0.85,
        )
        self.song = _FakeSong(
            tracks=[self.track0, self.track1],
            master_track=self.master,
            return_tracks=[_FakeTrack("A-Reverb"), _FakeTrack("B-Delay")],
        )
        self.manager = _FakeManager(self.song)

        # Load and register every modular patch handler.
        self.modules = {
            name: load_patch_module(name)
            for name in ("patch_common", "browser", "device_ext", "simpler", "envelope", "arrangement", "mixer_db", "master")
        }
        # Point browser module's Live reference at this test's fake Live module.
        self.modules["browser"].Live = live_mod

        handler_classes = [
            self.modules["browser"].BrowserHandler,
            self.modules["device_ext"].DeviceExtHandler,
            self.modules["simpler"].SimplerHandler,
            self.modules["envelope"].EnvelopeHandler,
            self.modules["arrangement"].ArrangementHandler,
            self.modules["mixer_db"].MixerDBHandler,
            self.modules["master"].MasterHandler,
        ]
        for cls in handler_classes:
            h = cls(self.manager)
            h.init_api()

        self.h = self.manager.osc_server.handlers

    def test_no_duplicate_osc_addresses_and_master_is_single_source_of_truth(self):
        self.assertEqual(self.manager.osc_server.duplicates, [])
        self.assertEqual(len(self.h), 50)

        # Verify BrowserHandler alone registers zero /live/master/* addresses.
        browser_only = _FakeManager(self.song)
        self.modules["browser"].BrowserHandler(browser_only).init_api()
        master_addrs = [a for a in browser_only.osc_server.handlers if a.startswith("/live/master/")]
        self.assertEqual(master_addrs, [])

    def test_browser_handlers_and_create_audio_clip(self):
        self.assertEqual(self.h["/live/browser/find"](("street",)), ("Drums/Street Kit.adg",))
        roots = self.h["/live/browser/list_folder"](())
        self.assertEqual(roots[0], "roots")

        loaded = self.h["/live/browser/load_at_path"]((-1, -1, "Audio Effects", "EQ Eight", "Low Cut"))
        self.assertEqual(loaded[0:3], (-1, "loaded", "Low Cut.adv"))
        self.assertIs(self.song.view.selected_track, self.master)

        preset = self.h["/live/device/load/preset"]((0, 0, "Low Cut"))
        self.assertEqual(preset, (0, 0, "loaded", "Low Cut.adv"))
        self.assertIs(self.song.view.hotswap_target, self.eq_device)

        self.assertEqual(
            self.h["/live/clip_slot/create_audio_clip"]((1, 0, "/tmp/kick.wav")),
            (1, 0, "created", "/tmp/kick.wav"),
        )
        self.assertEqual(
            self.h["/live/clip_slot/create_audio_clip"]((1, 1, "/tmp/kick.wav"))[2],
            "unsupported",
        )
        self.assertEqual(
            self.h["/live/clip_slot/create_audio_clip"]((0, 0, "/tmp/kick.wav")),
            (0, 0, "not_audio_track"),
        )

    def test_device_ext_handlers_and_sidechain(self):
        strs = self.h["/live/device/get/parameters/value_string"]((0, 0))
        self.assertEqual(strs, (0, 0, "Ins", "Off", "1010.0 Hz"))

        # Enum, stepped, and continuous string setters
        self.assertEqual(self.h["/live/device/set/parameter/string"]((0, 0, 0, "Aux"))[3], "set")
        self.assertEqual(self.enum_param.value, 2.0)
        self.assertEqual(self.h["/live/device/set/parameter/string"]((0, 0, 1, "On"))[3], "set")
        self.assertEqual(self.step_param.value, 1.0)
        res = self.h["/live/device/set/parameter/string"]((0, 0, 2, "1.0 kHz"))
        self.assertEqual(res[3], "set")
        self.assertAlmostEqual(20.0 + self.freq_param.value * 1980.0, 1000.0, places=1)
        before = self.freq_param.value
        res = self.h["/live/device/set/parameter/string"]((0, 0, 2, "5 kHz"))
        self.assertEqual(res[3:], ("out_of_range", "5 kHz", "20.0 Hz", "2000.0 Hz"))
        self.assertEqual(self.freq_param.value, before)

        # Sidechain routing
        self.assertEqual(
            self.h["/live/device/get/available_input_routing_types"]((0, 1)),
            (0, 1, "ok", "No Input", "1-Kick"),
        )
        self.assertEqual(
            self.h["/live/device/set/input_routing_type"]((0, 1, "1-Kick")),
            (0, 1, "set", "1-Kick"),
        )
        self.assertEqual(
            self.h["/live/device/get/input_routing_type"]((0, 1)),
            (0, 1, "ok", "1-Kick"),
        )
        self.assertEqual(
            self.h["/live/device/set/input_routing_channel"]((0, 1, "Post FX")),
            (0, 1, "set", "Post FX"),
        )
        self.assertEqual(
            self.h["/live/device/get/available_input_routing_types"]((0, 0)),
            (0, 0, "unsupported"),
        )

        # Confirmed delete
        deleted = self.h["/live/device/delete"]((0, 0))
        self.assertEqual(deleted, (0, 0, "deleted", "EQ Eight", 3, 2))

    def test_simpler_handlers(self):
        self.assertEqual(
            self.h["/live/device/simpler/get"]((0, 2)),
            (0, 2, "ok", 2, 0, 0, 4, 3, 1),
        )
        self.assertEqual(
            self.h["/live/device/simpler/set"]((0, 2, "slicing_style", 1)),
            (0, 2, "set", "slicing_style", 1),
        )
        self.assertEqual(
            self.h["/live/device/simpler/get/slices"]((0, 2)),
            (0, 2, "ok", 44100, 88200, 0, 22050, 44100),
        )
        self.assertEqual(
            self.h["/live/device/simpler/set/slices"]((0, 2, 100, 5000)),
            (0, 2, "ok", 2),
        )
        self.assertEqual(self.simpler.sample.slices, [100, 5000])
        self.assertEqual(self.h["/live/device/simpler/get"]((0, 0)), (0, 0, "not_simpler"))

    def test_envelope_handlers(self):
        self.assertEqual(self.h["/live/clip/get/has_envelopes"]((0, 0)), (0, 0, False))
        self.assertEqual(
            self.h["/live/clip/envelope/set_steps"]((0, 0, -1, 0, 1, 0.0, 2.0, 0.75, 2.0, 2.0, 0.25)),
            (0, 0, "ok", 2, "Track Volume"),
        )
        self.assertEqual(self.h["/live/clip/get/has_envelopes"]((0, 0)), (0, 0, True))
        got = self.h["/live/clip/envelope/get"]((0, 0, -1, 0, 0.0, 2.0, 1.0))
        self.assertEqual(got, (0, 0, "ok", "Track Volume", 0.0, 0.75, 1.0, 0.75, 2.0, 0.25))
        self.assertEqual(
            self.h["/live/clip/envelope/clear"]((0, 0, -1, 0)),
            (0, 0, "cleared", "Track Volume"),
        )
        self.assertEqual(self.h["/live/clip/envelope/clear_all"]((0, 0)), (0, 0, "noop"))

    def test_arrangement_handlers(self):
        got = self.h["/live/track/get/arrangement_clips"]((0, 16.0, 32.0))
        self.assertEqual(got, (0, 2, "Hook", 16.0, 24.0, "Vocal", 20.0, 40.0))

        # Deleting [16, 32] removes Hook (wholly inside) and leaves Vocal (sticks out to 40).
        deleted = self.h["/live/track/delete_arrangement_clips"]((0, 16.0, 32.0))
        self.assertEqual(deleted, (0, "ok", 1, 1))
        self.assertEqual([c.name for c in self.track0.arrangement_clips], ["Intro", "Vocal"])

    def test_duplicate_clips_to_arrangement(self):
        copy = self.h["/live/song/duplicate_clips_to_arrangement"]
        self.track0.arrangement_clips = []

        self.assertEqual(copy(()), ("error", "invalid_args"))
        self.assertEqual(copy(("copy", 0, 0)), ("error", "invalid_args"))
        self.assertEqual(copy(("copy", "x", 0, 0.0)), ("error", "invalid_args"))

        self.assertEqual(copy(("check", 0, 0, 8.0)), ("ok", "check", 1))
        self.assertEqual(self.track0.arrangement_clips, [])

        # One bad copy refuses the whole request before anything is made.
        for bad, reason in (
            ((9, 0, 0.0), "invalid_track_index"),
            ((0, 5, 0.0), "invalid_clip_index"),
            ((1, 0, 0.0), "no_clip"),
            ((0, 0, -1.0), "invalid_start_beat"),
            ((0, 0, float("nan")), "invalid_start_beat"),
        ):
            self.assertEqual(copy(("copy", 0, 0, 0.0) + bad), ("error", "copy", 0, bad[0], bad[1], reason))
        self.assertEqual(self.track0.arrangement_clips, [])

        self.track0.is_frozen = True
        self.assertEqual(copy(("check", 0, 0, 0.0)), ("error", "check", 0, 0, 0, "track_frozen"))
        self.track0.is_frozen = False

        # clip_index -1 checks room for a MIDI clip that is still to be made.
        self.assertEqual(copy(("check", 0, -1, 0.0)), ("error", "check", 0, 0, -1, "no_free_slot"))
        self.assertEqual(copy(("check", 1, -1, 0.0)), ("error", "check", 0, 1, -1, "not_midi_track"))
        self.assertEqual(copy(("copy", 0, -1, 0.0)), ("error", "copy", 0, 0, -1, "invalid_clip_index"))
        self.track0.clip_slots.append(_FakeClipSlot())
        self.assertEqual(copy(("check", 0, -1, 0.0)), ("ok", "check", 1))
        self.track0.is_frozen = True
        self.assertEqual(copy(("check", 0, -1, 0.0)), ("error", "check", 0, 0, -1, "track_frozen"))
        self.track0.is_frozen = False

        self.assertEqual(copy(("copy", 0, 0, 0.0, 0, 0, 4.0)), ("ok", "copy", 2))
        self.assertEqual([(c.start_time, c.end_time) for c in self.track0.arrangement_clips], [(0.0, 4.0), (4.0, 8.0)])

        def refuse(clip, destination_time):
            raise RuntimeError("refused")

        self.track1.clip_slots[0].clip = _FakeClip()
        self.track1.duplicate_clip_to_arrangement = refuse
        self.assertEqual(copy(("copy", 0, 0, 8.0, 1, 0, 0.0)), ("error", "copy", 1, 1, 0, "refused"))

    def test_mixer_db_and_master_handlers(self):
        self.assertEqual(self.h["/live/track/get/volume_db"]((0,)), (0, "0.0 dB", 0.85))
        raw_reply = self.h["/live/track/get/volume_for_db"]((0, -6.0))
        self.assertEqual(raw_reply[2], "-6.0 dB")
        self.assertEqual(raw_reply[3], "ok")
        self.assertEqual(self.h["/live/song/get/return_tracks"](()), (2, "A-Reverb", "B-Delay"))
        self.assertEqual(
            self.h["/live/song/get/track_volumes_db"](()),
            (2, "0.0 dB", 0.85, "-6.0 dB", 0.7),
        )

        # Master handler
        self.assertEqual(self.h["/live/master/get/volume"](()), (0.85,))
        self.h["/live/master/set/volume"]((0.7,))
        self.assertEqual(self.h["/live/master/get/volume_db"](()), ("-6.0 dB", 0.7))
        self.assertEqual(self.h["/live/master/get/volume_for_db"]((0.0,))[2], "ok")
        self.assertEqual(self.h["/live/master/get/devices/name"](()), ("Limiter",))
        self.assertEqual(self.h["/live/master/device/set/parameter/value"]((0, 0, 0.8)), (0, 0, 0.8))


if __name__ == "__main__":
    unittest.main()
