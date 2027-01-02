"""Print every OSC address a patched AbletonOSC registers, one per line.

    python3 remote-script/tests/list_osc_addresses.py /path/to/AbletonOSC

It starts AbletonOSC's own Manager with stand-ins for the modules only Live
provides, so addresses built in loops and handlers added to manager.py count
exactly as they do inside Live. Used by osc_addresses_test.go.
"""
import contextlib
import importlib
import logging
import socket
import sys
import types


def _module(name, **attrs):
    module = types.ModuleType(name)
    module.__dict__.update(attrs)
    sys.modules[name] = module
    return module


class _Component:
    def __init__(self, *args, **kwargs):
        self.song = types.SimpleNamespace(view=types.SimpleNamespace())


class _ControlSurface:
    def __init__(self, c_instance):
        pass

    def schedule_message(self, delay, callback, *args):
        pass

    def show_message(self, message):
        pass

    def component_guard(self):
        return contextlib.nullcontext()


class _QuietSocket(socket.socket):
    """Leaves the real ports alone, in case Live runs on this machine."""

    def bind(self, address):
        super().bind(("127.0.0.1", 0))

    def sendto(self, data, *args):
        return len(data)


def registered_addresses(root):
    _module("Live")
    _module("ableton")
    _module("ableton.v2")
    _module("ableton.v2.control_surface", ControlSurface=_ControlSurface)
    _module("ableton.v2.control_surface.component", Component=_Component)
    _module("_Framework")
    _module("_Framework.EncoderElement", EncoderElement=object)
    _module("AbletonOSC", __path__=[root])

    socket.socket = _QuietSocket
    logging.disable(logging.CRITICAL)
    manager = importlib.import_module("AbletonOSC.manager").Manager(None)
    try:
        return sorted(manager.osc_server._callbacks)
    finally:
        manager.osc_server.shutdown()


if __name__ == "__main__":
    print("\n".join(registered_addresses(sys.argv[1])))
