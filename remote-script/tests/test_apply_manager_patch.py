"""Unit tests for apply_manager_patch.py (fresh apply, upgrade, idempotency, anchor failure)."""

import importlib.util
import io
import pathlib
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout


def _load_patcher():
    path = pathlib.Path(__file__).resolve().parents[1] / "apply_manager_patch.py"
    spec = importlib.util.spec_from_file_location("apply_manager_patch", str(path))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


patcher = _load_patcher()

STOCK_MANAGER = """\
class Manager:
    def init_api(self):
        def init_song_handlers():
            self.handlers = [
                abletonosc.SongHandler(self),
                abletonosc.TrackHandler(self),
                abletonosc.DeviceHandler(self),
                abletonosc.ViewHandler(self),
            ]

    def reload_imports(self):
        try:
            importlib.reload(abletonosc.clip)
            importlib.reload(abletonosc.device)
            importlib.reload(abletonosc.song)
        except Exception:
            pass
"""

LEGACY_PATCHED_MANAGER = """\
class Manager:
    def init_api(self):
        def init_song_handlers():
            self.handlers = [
                abletonosc.SongHandler(self),
                abletonosc.DeviceHandler(self),
                abletonosc.BrowserHandler(self),
                abletonosc.MasterHandler(self),
                abletonosc.ViewHandler(self),
            ]

    def reload_imports(self):
        try:
            importlib.reload(abletonosc.device)
            importlib.reload(abletonosc.browser)
            importlib.reload(abletonosc.master)
            importlib.reload(abletonosc.song)
        except Exception:
            pass
"""

STOCK_INIT = """\
from .handler import AbletonOSCHandler
from .device import DeviceHandler
"""


class ApplyManagerPatchTest(unittest.TestCase):
    def _make_install(self, root: pathlib.Path, manager_text: str, init_text: str = STOCK_INIT):
        (root / "abletonosc").mkdir(parents=True, exist_ok=True)
        (root / "manager.py").write_text(manager_text, encoding="utf-8")
        (root / "abletonosc" / "__init__.py").write_text(init_text, encoding="utf-8")

    def test_fresh_apply_registers_all_handlers_and_reloads(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            self._make_install(root, STOCK_MANAGER)

            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                rc = patcher.main([str(root)])
            self.assertEqual(rc, 0, err.getvalue())

            manager = (root / "manager.py").read_text(encoding="utf-8")
            init_py = (root / "abletonosc" / "__init__.py").read_text(encoding="utf-8")

            for _mod, cls in patcher.PATCH_HANDLERS:
                self.assertIn(f"                abletonosc.{cls}(self),", manager)
            for mod in patcher.PATCH_RELOAD_MODULES:
                self.assertIn(f"            importlib.reload(abletonosc.{mod})", manager)

            # patch_common must reload before handler modules that import from it.
            self.assertLess(
                manager.index("importlib.reload(abletonosc.patch_common)"),
                manager.index("importlib.reload(abletonosc.master)"),
            )
            self.assertLess(
                manager.index("importlib.reload(abletonosc.patch_common)"),
                manager.index("importlib.reload(abletonosc.mixer_db)"),
            )

            self.assertIn("from . import patch_common", init_py)
            for mod, cls in patcher.PATCH_HANDLERS:
                self.assertIn(f"from .{mod} import {cls}", init_py)

    def test_idempotent_rerun_makes_no_changes_or_duplicates(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            self._make_install(root, STOCK_MANAGER)

            with redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                self.assertEqual(patcher.main([str(root)]), 0)
            first_manager = (root / "manager.py").read_text(encoding="utf-8")
            first_init = (root / "abletonosc" / "__init__.py").read_text(encoding="utf-8")

            with redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                self.assertEqual(patcher.main([str(root)]), 0)
            second_manager = (root / "manager.py").read_text(encoding="utf-8")
            second_init = (root / "abletonosc" / "__init__.py").read_text(encoding="utf-8")

            self.assertEqual(first_manager, second_manager)
            self.assertEqual(first_init, second_init)
            self.assertEqual(second_manager.count("abletonosc.MasterHandler(self),"), 1)
            self.assertEqual(second_manager.count("importlib.reload(abletonosc.patch_common)"), 1)

    def test_upgrades_legacy_browser_and_master_patch_cleanly(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            legacy_init = (
                STOCK_INIT
                + "from .browser import BrowserHandler\n"
                + "from .master import MasterHandler\n"
            )
            self._make_install(root, LEGACY_PATCHED_MANAGER, legacy_init)

            with redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                self.assertEqual(patcher.main([str(root)]), 0)

            manager = (root / "manager.py").read_text(encoding="utf-8")
            for _mod, cls in patcher.PATCH_HANDLERS:
                self.assertEqual(manager.count(f"abletonosc.{cls}(self),"), 1)
            for mod in patcher.PATCH_RELOAD_MODULES:
                self.assertEqual(manager.count(f"importlib.reload(abletonosc.{mod})"), 1)
            self.assertLess(
                manager.index("importlib.reload(abletonosc.patch_common)"),
                manager.index("importlib.reload(abletonosc.browser)"),
            )

    def test_missing_handler_anchor_exits_nonzero_and_leaves_files_untouched(self):
        broken = STOCK_MANAGER.replace("abletonosc.DeviceHandler(self),", "abletonosc.OtherHandler(self),")
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            self._make_install(root, broken)

            err = io.StringIO()
            with redirect_stdout(io.StringIO()), redirect_stderr(err):
                rc = patcher.main([str(root)])

            self.assertNotEqual(rc, 0)
            self.assertIn("DeviceHandler", err.getvalue())
            # Must not have partially edited __init__.py either.
            self.assertEqual((root / "abletonosc" / "__init__.py").read_text(encoding="utf-8"), STOCK_INIT)
            self.assertEqual((root / "manager.py").read_text(encoding="utf-8"), broken)

    def test_missing_reload_anchor_exits_nonzero_and_leaves_files_untouched(self):
        broken = STOCK_MANAGER.replace("importlib.reload(abletonosc.device)", "importlib.reload(abletonosc.other)")
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            self._make_install(root, broken)

            err = io.StringIO()
            with redirect_stdout(io.StringIO()), redirect_stderr(err):
                rc = patcher.main([str(root)])

            self.assertNotEqual(rc, 0)
            self.assertIn("importlib.reload(abletonosc.device)", err.getvalue())
            self.assertEqual((root / "abletonosc" / "__init__.py").read_text(encoding="utf-8"), STOCK_INIT)

    def test_preserves_crlf_line_endings(self):
        crlf_manager = STOCK_MANAGER.replace("\n", "\r\n")
        patched, changed = patcher.patch_manager_text(crlf_manager)
        self.assertTrue(changed)
        self.assertNotIn("\n", patched.replace("\r\n", ""))

    def test_non_abletonosc_directory_exits_nonzero(self):
        with tempfile.TemporaryDirectory() as tmp:
            err = io.StringIO()
            with redirect_stdout(io.StringIO()), redirect_stderr(err):
                rc = patcher.main([tmp])
            self.assertEqual(rc, 1)
            self.assertIn("Not an AbletonOSC install", err.getvalue())


if __name__ == "__main__":
    unittest.main()
