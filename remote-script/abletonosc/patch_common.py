"""Shared pure-Python helpers for ableton-osc-mcp Remote Script patches."""

import math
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


# A number or infinity, and the unit right after it: "-3.5 dB", "1.2kHz", "inf : 1".
_QUANTITY = re.compile(r"([+-]?)(\d+(?:\.\d+)?|\.\d+|inf(?:inity)?(?![a-z]))\s*([a-z%]*)", re.IGNORECASE)

# unit -> (family, factor to the family's base unit)
_UNITS = {
    "hz": ("frequency", 1.0),
    "khz": ("frequency", 1000.0),
    "ms": ("time", 1.0),
    "msec": ("time", 1.0),
    "s": ("time", 1000.0),
    "sec": ("time", 1000.0),
    "secs": ("time", 1000.0),
    "second": ("time", 1000.0),
    "seconds": ("time", 1000.0),
}


def parse_quantity(text):
    """Read a display string as (value, family, factor, half_step).

    value and half_step are in the base unit of the family (Hz or ms); half_step
    is how far rounding to the shown digits can have moved it. family is "" and
    factor 1 for any other unit. Returns None when there is no number.
    """
    match = _QUANTITY.search(str(text))
    if match is None:
        return None
    sign, digits, unit = match.group(1), match.group(2).lower(), match.group(3).lower()
    family, factor = _UNITS.get(unit, ("", 1.0))
    if digits.startswith("inf"):
        return (-math.inf if sign == "-" else math.inf), family, factor, 0.0
    decimals = len(digits.partition(".")[2])
    value = float(sign + digits)
    return value * factor, family, factor, 0.5 * 10.0 ** -decimals * factor


def find_value_for_display(display_of, lo, hi, target, max_steps=48):
    """Binary-search the raw value whose display reads target.

    Returns ("set", raw), ("out_of_range", None), or None when target or the
    parameter's ends cannot be compared as numbers.
    """
    wanted, low, high = parse_quantity(target), parse_quantity(display_of(lo)), parse_quantity(display_of(hi))
    if wanted is None or low is None or high is None or low[0] == high[0]:
        return None
    family = low[1] or high[1]
    if wanted[1] and family and wanted[1] != family:
        return None

    goal = wanted[0]
    if not family:
        goal /= wanted[2]  # the parameter shows no unit to convert to
    elif not wanted[1] and low[2] == high[2]:
        goal *= low[2]  # a bare number means the one unit the parameter shows

    def shown(raw):
        q = parse_quantity(display_of(raw))
        return None if q is None else q[0]

    bottom, top = (low, high) if low[0] < high[0] else (high, low)
    if goal < bottom[0] - bottom[3] - 1e-9 or goal > top[0] + top[3] + 1e-9:
        return "out_of_range", None
    increasing = high[0] > low[0]
    if (goal <= low[0]) if increasing else (goal >= low[0]):
        return "set", lo
    if (goal >= high[0]) if increasing else (goal <= high[0]):
        return "set", hi

    best, best_diff = lo, abs(low[0] - goal)
    if abs(high[0] - goal) < best_diff:
        best, best_diff = hi, abs(high[0] - goal)
    for _ in range(max_steps):
        mid = (lo + hi) / 2.0
        value = shown(mid)
        if value is None:
            break
        diff = abs(value - goal)
        if diff < best_diff:
            best, best_diff = mid, diff
        if diff < 1e-6:
            break
        if (value < goal) == increasing:
            lo = mid
        else:
            hi = mid
    return "set", best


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
