"""Arrangement clip query and range-delete OSC handlers."""

from typing import Any, Tuple

from .handler import AbletonOSCHandler
from .patch_common import clips_inside, clips_touching, track_or_none


class ArrangementHandler(AbletonOSCHandler):
    def __init__(self, manager):
        super().__init__(manager)
        self.class_identifier = "arrangement"

    def init_api(self):
        def _arrangement_clips(track):
            return [(str(clip.name), float(clip.start_time), float(clip.end_time)) for clip in track.arrangement_clips]

        def _optional_beat(params, index):
            if len(params) <= index:
                return None
            value = float(params[index])
            return None if value < 0 else value

        def track_get_arrangement_clips_handler(params: Tuple[Any]):
            """Params: track_index, from_beat, to_beat (both optional; negative = open).

            Reply: (track_index, count, name0, start0, end0, name1, ...), the clips
            that overlap the range, in time order. Stock AbletonOSC cannot read
            the Arrangement at all.
            """
            if len(params) < 1:
                return ("error", "missing_args")
            track_index = int(params[0])
            track = track_or_none(self.song, track_index)
            if track is None:
                return (track_index, "invalid_track_index")
            try:
                clips = clips_touching(_arrangement_clips(track), _optional_beat(params, 1), _optional_beat(params, 2))
            except Exception as exc:
                return (track_index, "error", str(exc))
            reply = [track_index, len(clips)]
            for name, start, end in sorted(clips, key=lambda clip: clip[1]):
                reply.extend([name, start, end])
            return tuple(reply)

        def track_delete_arrangement_clips_handler(params: Tuple[Any]):
            """Params: track_index, from_beat, to_beat.

            Deletes the Arrangement clips that lie wholly inside the range, and
            only those: a clip that sticks out of it stays whole.
            Reply: (track_index, "ok", deleted, still_touching).
            """
            if len(params) < 3:
                return ("error", "missing_args")
            track_index = int(params[0])
            from_beat, to_beat = float(params[1]), float(params[2])
            track = track_or_none(self.song, track_index)
            if track is None:
                return (track_index, "invalid_track_index")
            try:
                doomed = clips_inside(_arrangement_clips(track), from_beat, to_beat)
                deleted = 0
                for clip in list(track.arrangement_clips):
                    if (str(clip.name), float(clip.start_time), float(clip.end_time)) in doomed:
                        track.delete_clip(clip)
                        deleted += 1
                left = len(clips_touching(_arrangement_clips(track), from_beat, to_beat))
            except Exception as exc:
                return (track_index, "error", str(exc))
            return (track_index, "ok", deleted, left)

        self.osc_server.add_handler("/live/track/get/arrangement_clips", track_get_arrangement_clips_handler)
        self.osc_server.add_handler("/live/track/delete_arrangement_clips", track_delete_arrangement_clips_handler)
