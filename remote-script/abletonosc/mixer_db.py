"""Mixer level dB query and return-track OSC handlers."""

from typing import Any, Tuple

from .handler import AbletonOSCHandler
from .patch_common import level_reply, raw_for_db_reply, track_or_none


class MixerDBHandler(AbletonOSCHandler):
    def __init__(self, manager):
        super().__init__(manager)
        self.class_identifier = "mixer_db"

    def init_api(self):
        # Mixer levels in dB. Read a level the way Live displays it, or resolve
        # the raw value for a dB target. Nothing here changes a level: setting
        # stays with the stock raw setters (/live/track/set/volume, .../send).
        def _send_or_status(track_index, send_index):
            track = track_or_none(self.song, track_index)
            if track is None:
                return None, "invalid_track_index"
            sends = track.mixer_device.sends
            if send_index < 0 or send_index >= len(sends):
                return None, "invalid_send_index"
            return sends[send_index], None

        def track_get_volume_db_handler(params: Tuple[Any]):
            """Params: track_index. Reply: (track_index, display, raw)."""
            if len(params) < 1:
                return ("error", "missing_args")
            track_index = int(params[0])
            track = track_or_none(self.song, track_index)
            if track is None:
                return (track_index, "invalid_track_index")
            return (track_index,) + level_reply(track.mixer_device.volume)

        def track_get_volume_for_db_handler(params: Tuple[Any]):
            """Params: track_index, db. Reply: (track_index, raw, display_at_raw, status)."""
            if len(params) < 2:
                return ("error", "missing_args")
            track_index = int(params[0])
            track = track_or_none(self.song, track_index)
            if track is None:
                return (track_index, "invalid_track_index")
            return (track_index,) + raw_for_db_reply(track.mixer_device.volume, params[1])

        def track_get_send_db_handler(params: Tuple[Any]):
            """Params: track_index, send_index. Reply: (track_index, send_index, display, raw)."""
            if len(params) < 2:
                return ("error", "missing_args")
            track_index, send_index = int(params[0]), int(params[1])
            send, status = _send_or_status(track_index, send_index)
            if send is None:
                return (track_index, send_index, status)
            return (track_index, send_index) + level_reply(send)

        def track_get_send_for_db_handler(params: Tuple[Any]):
            """Params: track_index, send_index, db. Reply: (track_index, send_index, raw, display_at_raw, status)."""
            if len(params) < 3:
                return ("error", "missing_args")
            track_index, send_index = int(params[0]), int(params[1])
            send, status = _send_or_status(track_index, send_index)
            if send is None:
                return (track_index, send_index, status)
            return (track_index, send_index) + raw_for_db_reply(send, params[2])

        def song_get_track_volumes_db_handler(_params: Tuple[Any]):
            """Reply: (count, display0, raw0, display1, raw1, ...) in track order."""
            reply = [len(self.song.tracks)]
            for track in self.song.tracks:
                reply.extend(level_reply(track.mixer_device.volume))
            return tuple(reply)

        def song_get_return_tracks_handler(_params: Tuple[Any]):
            """Reply: (count, *names) for song.return_tracks."""
            returns = self.song.return_tracks
            return (len(returns),) + tuple(str(t.name) for t in returns)

        self.osc_server.add_handler("/live/track/get/volume_db", track_get_volume_db_handler)
        self.osc_server.add_handler("/live/track/get/volume_for_db", track_get_volume_for_db_handler)
        self.osc_server.add_handler("/live/track/get/send_db", track_get_send_db_handler)
        self.osc_server.add_handler("/live/track/get/send_for_db", track_get_send_for_db_handler)
        self.osc_server.add_handler("/live/song/get/track_volumes_db", song_get_track_volumes_db_handler)
        self.osc_server.add_handler("/live/song/get/return_tracks", song_get_return_tracks_handler)
