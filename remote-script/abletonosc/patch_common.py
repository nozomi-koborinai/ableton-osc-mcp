"""Shared pure-Python helpers for ableton-osc-mcp Remote Script patches."""

import re


_DB_NUMBER = re.compile(r"-?\d+(?:\.\d+)?")

# Arrangement clips are (name, start_beat, end_beat). Live hands back floats, so
# edges are compared with a little slack: a clip that ends on beat 24 and one
# that starts there do not overlap, whatever the last digit says.
ARRANGEMENT_EDGE_SLACK = 1e-4


def parse_db_display(text):
    """Turn a mixer display string into dB: '-6.0 dB' -> -6.0, '-inf dB' -> None."""
    lowered = str(text).strip().lower()
    if lowered.startswith("-inf"):
        return None
    match = _DB_NUMBER.search(lowered)
    if match is None or "db" not in lowered:
        raise ValueError("not a dB display string: %r" % (text,))
    return float(match.group())


def find_value_for_db(display_of, lo, hi, target_db, fine=0.002, coarse=0.051, max_steps=32):
    """Binary-search the raw parameter value whose display reads target_db.

    Live publishes no formula for its fader law, but str_for_value is monotonic,
    so the display string is the ground truth. Nothing is changed in Live.

    Live 11 answers with up to three decimals ("-6.031 dB"), so the search keeps
    going until it is within `fine`. A display with fewer decimals can never get
    that close to a target between its steps; the closest value seen still
    counts as a hit if it is within `coarse`.

    Returns (raw, reached); reached is False when the parameter cannot show
    target_db (e.g. +10 dB on a fader that tops out at +6 dB).
    """
    if target_db <= -70.0:
        return lo, True
    best, best_diff = hi, None
    for _ in range(max_steps):
        mid = (lo + hi) / 2.0
        shown = parse_db_display(display_of(mid))
        if shown is not None:
            diff = abs(shown - target_db)
            if best_diff is None or diff < best_diff:
                best, best_diff = mid, diff
            if diff <= fine:
                break
        if shown is None or shown < target_db:
            lo = mid
        else:
            hi = mid
    if best_diff is None:
        # Every probe read as silence: the edge of the range is the closest there is.
        edge = parse_db_display(display_of(hi))
        return hi, edge is not None and abs(edge - target_db) <= coarse
    return best, best_diff <= coarse


def level_reply(parameter):
    """Return (display_string, raw_float) for a mixer level parameter."""
    return (str(parameter.str_for_value(parameter.value)), float(parameter.value))


def raw_for_db_reply(parameter, target_db):
    """Return (raw, display_at_raw, status) for a dB target on parameter."""
    raw, reached = find_value_for_db(
        lambda value: parameter.str_for_value(value),
        float(parameter.min),
        float(parameter.max),
        float(target_db),
    )
    return (float(raw), str(parameter.str_for_value(raw)), "ok" if reached else "out_of_range")


def clips_touching(clips, from_beat, to_beat):
    """Clips that overlap [from_beat, to_beat). A bound of None is open."""
    picked = []
    for clip in clips:
        _name, start, end = clip
        if to_beat is not None and start >= to_beat - ARRANGEMENT_EDGE_SLACK:
            continue
        if from_beat is not None and end <= from_beat + ARRANGEMENT_EDGE_SLACK:
            continue
        picked.append(clip)
    return picked


def clips_inside(clips, from_beat, to_beat):
    """Clips that lie wholly inside [from_beat, to_beat]: the only ones a range
    may delete, because deleting takes the whole clip."""
    return [
        clip for clip in clips
        if clip[1] >= from_beat - ARRANGEMENT_EDGE_SLACK and clip[2] <= to_beat + ARRANGEMENT_EDGE_SLACK
    ]


def track_or_none(song, track_index):
    """Return song.tracks[track_index] or None when out of range."""
    if track_index < 0 or track_index >= len(song.tracks):
        return None
    return song.tracks[track_index]


def resolve_device(song, track_index, device_index):
    """Return (device, None) or (None, error_status) for a track device index."""
    track = track_or_none(song, track_index)
    if track is None:
        return None, "invalid_track_index"
    if device_index < 0 or device_index >= len(track.devices):
        return None, "invalid_device_index"
    return track.devices[device_index], None
