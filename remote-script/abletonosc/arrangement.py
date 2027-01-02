"""Arrangement clip query, copy and range-delete OSC handlers."""

import math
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
            that overlap the range, in time order.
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

        def _copy_source(track_index, clip_index, start_beat, checking):
            """Return (track, clip) for one planned copy, or raise ValueError."""
            track = track_or_none(self.song, track_index)
            if track is None:
                raise ValueError("invalid_track_index")
            scratch = checking and clip_index == -1
            if not scratch and (clip_index < 0 or clip_index >= len(track.clip_slots)):
                raise ValueError("invalid_clip_index")
            if math.isnan(start_beat) or math.isinf(start_beat) or start_beat < 0:
                raise ValueError("invalid_start_beat")
            clip = None
            if scratch:
                if getattr(track, "is_foldable", False) or not track.has_midi_input:
                    raise ValueError("not_midi_track")
                if all(slot.clip is not None for slot in track.clip_slots):
                    raise ValueError("no_free_slot")
            else:
                clip = track.clip_slots[clip_index].clip
                if clip is None:
                    raise ValueError("no_clip")
            if not hasattr(track, "duplicate_clip_to_arrangement"):
                raise ValueError("unsupported")
            if getattr(track, "is_frozen", False):
                raise ValueError("track_frozen")
            return track, clip

        def song_duplicate_clips_to_arrangement_handler(params: Tuple[Any]):
            """Params: mode ("check" or "copy"), then (track_index, clip_index, start_beat)...

            Copies each Session clip into its own track's Arrangement at start_beat.
            Stock AbletonOSC has no such handler. Many copies travel in one
            request because every reply costs one 100 ms tick of Live.

            Every copy is checked before the first one is made. "check" stops
            there and changes nothing, so a caller can learn that this handler
            exists and that the plan is sound before it deletes anything. In
            "check", clip_index -1 stands for a MIDI clip the caller will make
            in a free slot of that track.

            Reply: ("ok", mode, count), or
            ("error", mode, copied, track_index, clip_index, detail), or
            ("error", "invalid_args") for a malformed request.
            """
            if len(params) < 1 or str(params[0]) not in ("check", "copy") or (len(params) - 1) % 3 != 0:
                return ("error", "invalid_args")
            mode = str(params[0])
            try:
                wanted = [
                    (int(params[i]), int(params[i + 1]), float(params[i + 2]))
                    for i in range(1, len(params), 3)
                ]
            except (TypeError, ValueError, OverflowError):
                return ("error", "invalid_args")

            sources = []
            for track_index, clip_index, start_beat in wanted:
                try:
                    track, clip = _copy_source(track_index, clip_index, start_beat, mode == "check")
                except Exception as exc:
                    return ("error", mode, 0, track_index, clip_index, str(exc))
                sources.append((track, clip))

            if mode == "copy":
                for copied, ((track_index, clip_index, start_beat), (track, clip)) in enumerate(zip(wanted, sources)):
                    try:
                        track.duplicate_clip_to_arrangement(clip, start_beat)
                    except Exception as exc:
                        return ("error", mode, copied, track_index, clip_index, str(exc))
            return ("ok", mode, len(wanted))

        self.osc_server.add_handler("/live/track/get/arrangement_clips", track_get_arrangement_clips_handler)
        self.osc_server.add_handler("/live/track/delete_arrangement_clips", track_delete_arrangement_clips_handler)
        self.osc_server.add_handler(
            "/live/song/duplicate_clips_to_arrangement", song_duplicate_clips_to_arrangement_handler
        )
