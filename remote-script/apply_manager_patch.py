#!/usr/bin/env python3
"""Patch AbletonOSC manager.py and abletonosc/__init__.py to register all modular patch handlers."""

from __future__ import annotations

import sys
from pathlib import Path
from typing import List, Tuple

HANDLER_ANCHOR = "abletonosc.DeviceHandler(self),"
RELOAD_ANCHOR = "importlib.reload(abletonosc.device)"

# Modules to reload in order. patch_common must reload before handler modules
# that import helpers from it.
PATCH_RELOAD_MODULES: Tuple[str, ...] = (
    "patch_common",
    "browser",
    "device_ext",
    "simpler",
    "envelope",
    "arrangement",
    "mixer_db",
    "master",
)

# (module_name, handler_class_name) registered in manager.py and exported in __init__.py.
PATCH_HANDLERS: Tuple[Tuple[str, str], ...] = (
    ("browser", "BrowserHandler"),
    ("device_ext", "DeviceExtHandler"),
    ("simpler", "SimplerHandler"),
    ("envelope", "EnvelopeHandler"),
    ("arrangement", "ArrangementHandler"),
    ("mixer_db", "MixerDBHandler"),
    ("master", "MasterHandler"),
)


class PatchAnchorError(RuntimeError):
    """Raised when an expected anchor line is missing in AbletonOSC's manager.py."""


def _detect_newline(text: str) -> str:
    return "\r\n" if "\r\n" in text else "\n"


def _find_anchor_line_index(lines: List[str], needle: str) -> int:
    for idx, line in enumerate(lines):
        if needle in line:
            return idx
    return -1


def _leading_indent(line: str) -> str:
    return line[: len(line) - len(line.lstrip(" \t"))]


def _insert_after_ordered(
    lines: List[str],
    anchor: str,
    entries: List[str],
    anchor_description: str,
) -> Tuple[List[str], bool]:
    anchor_idx = _find_anchor_line_index(lines, anchor)
    if anchor_idx < 0:
        raise PatchAnchorError(
            f"Expected anchor {anchor_description!r} ({anchor!r}) not found in manager.py. "
            "Upstream AbletonOSC may have changed its layout; refusing to leave a partial patch."
        )

    indent = _leading_indent(lines[anchor_idx])
    out = list(lines)
    changed = False
    prev_needle = anchor

    for entry in entries:
        if any(entry in line for line in out):
            prev_needle = entry
            continue
        prev_idx = _find_anchor_line_index(out, prev_needle)
        if prev_idx < 0:
            prev_idx = _find_anchor_line_index(out, anchor)
        out.insert(prev_idx + 1, indent + entry)
        changed = True
        prev_needle = entry

    return out, changed


def patch_manager_text(text: str) -> Tuple[str, bool]:
    """Return (patched_text, changed) for AbletonOSC manager.py content.

    Raises PatchAnchorError if either required anchor is missing.
    """
    newline = _detect_newline(text)
    trailing_newline = text.endswith("\n")
    lines = text.splitlines()

    handler_entries = [f"abletonosc.{cls}(self)," for _mod, cls in PATCH_HANDLERS]
    reload_entries = [f"importlib.reload(abletonosc.{mod})" for mod in PATCH_RELOAD_MODULES]

    lines, handlers_changed = _insert_after_ordered(
        lines,
        HANDLER_ANCHOR,
        handler_entries,
        "init_api DeviceHandler registration",
    )
    lines, reloads_changed = _insert_after_ordered(
        lines,
        RELOAD_ANCHOR,
        reload_entries,
        "reload_imports device reload",
    )

    changed = handlers_changed or reloads_changed
    if not changed:
        return text, False

    result = newline.join(lines)
    if trailing_newline:
        result += newline
    return result, True


def patch_init_text(text: str) -> Tuple[str, bool]:
    """Return (patched_text, changed) for AbletonOSC abletonosc/__init__.py content."""
    newline = _detect_newline(text)
    lines = text.splitlines()
    required = ["from . import patch_common"] + [
        f"from .{mod} import {cls}" for mod, cls in PATCH_HANDLERS
    ]

    missing = [stmt for stmt in required if not any(line.strip() == stmt for line in lines)]
    if not missing:
        return text, False

    out_lines = list(lines) + missing
    return newline.join(out_lines) + newline, True


def patch(manager_path: Path) -> bool:
    text = manager_path.read_text(encoding="utf-8")
    patched, changed = patch_manager_text(text)
    if not changed:
        print(f"manager.py already patched: {manager_path}")
        return False
    manager_path.write_text(patched, encoding="utf-8")
    print(f"Patched {manager_path}")
    return True


def ensure_init_import(init_path: Path) -> bool:
    text = init_path.read_text(encoding="utf-8")
    patched, changed = patch_init_text(text)
    if not changed:
        print(f"__init__.py already imports all patch handlers: {init_path}")
        return False
    init_path.write_text(patched, encoding="utf-8")
    print(f"Updated {init_path}")
    return True


def main(argv: List[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    if len(args) != 1:
        print("Usage: apply_manager_patch.py /path/to/AbletonOSC", file=sys.stderr)
        return 2
    root = Path(args[0]).expanduser().resolve()
    manager = root / "manager.py"
    init_py = root / "abletonosc" / "__init__.py"
    if not manager.is_file() or not init_py.is_file():
        print(
            f"Not an AbletonOSC install (missing manager.py or abletonosc/__init__.py): {root}",
            file=sys.stderr,
        )
        return 1
    try:
        # Validate and compute manager.py patch first so we never partially edit __init__.py
        # if manager.py anchors are missing.
        manager_text = manager.read_text(encoding="utf-8")
        patched_manager, manager_changed = patch_manager_text(manager_text)
    except PatchAnchorError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1

    ensure_init_import(init_py)
    if manager_changed:
        manager.write_text(patched_manager, encoding="utf-8")
        print(f"Patched {manager}")
    else:
        print(f"manager.py already patched: {manager}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
