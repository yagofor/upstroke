# name=@@DISPLAY_NAME@@
# supportedDevices=@@PORT_NAME@@
#
# Runs inside FL Studio. It executes requests that the bridge program on this
# computer leaves in one file, and writes the answers to another file.
#
# Security model: a request can only call FL Studio functions named in READ or
# WRITE below, with plain numbers and short strings. Nothing here evaluates
# code, opens other files, or talks to a network.

import json
import random
import sys
import time

import arrangement
import channels
import device
import general
import midi
import mixer
import patterns
import playlist
import plugins
import transport
import ui

# Goes up whenever the program outside relies on a check that an older script lacks.
# A request with another number is refused before anything runs.
PROTOCOL = 3
HOME = @@HOME@@            # filled in by setup, always ends with a separator
REQUEST = HOME + "request.json"
RESPONSE = HOME + "response.json"
TAKEN = HOME + "taken-"    # followed by the id of a request that somebody has taken
MAX_REQUEST = 512 * 1024
MAX_CALLS = 500
MAX_TEXT = 256
SLICE = 0.20               # seconds FL Studio may be held up by one request

MODULES = {
    "arrangement": arrangement, "channels": channels, "general": general, "mixer": mixer,
    "patterns": patterns, "playlist": playlist, "plugins": plugins, "transport": transport, "ui": ui,
}

READ = {
    "arrangement": "currentTime currentTimeHint getMarkerName selectionEnd selectionStart",
    "channels": "channelCount channelNumber getActivityLevel getChannelColor getChannelIndex getChannelMidiInPort "
                "getChannelName getChannelPan getChannelPitch getChannelType getChannelVolume getCurrentStepParam "
                "getGridBit getGridBitWithLoop getRecEventId getShuffle getStepParam getTargetFxTrack "
                "isChannelMuted isChannelSelected isChannelSolo isGridBitAssigned selectedChannel",
    "general": "getChangedFlag getPrecount getProjectAuthor getProjectGenre getProjectTitle getRecPPB getRecPPQ "
               "getUndoHistoryCount getUndoHistoryLast getUndoHistoryPos getUndoLevelHint getUseMetronome "
               "getVersion safeToEdit",
    "mixer": "getActiveEffectIndex getCurrentTempo getEqBandCount getEqBandwidth getEqFrequency getEqGain "
             "getEventIDName getEventIDValueString getEventValue getInputCount getInputName getLastPeakVol "
             "getPluginMixLevel getPluginMuteState getRouteSendActive getRouteToLevel getSlotColor getSlotCount "
             "getSongStepPos getSongTickPos getTrackColor getTrackCount getTrackDockSide getTrackInfo getTrackInput "
             "getTrackName getTrackPan getTrackPeaks getTrackPluginId getTrackStereoSep getTrackVolume "
             "isTrackArmed isTrackAutomationEnabled isTrackEnabled isTrackMuteLock isTrackMuted "
             "isTrackPluginValid isTrackRevPolarity isTrackSelected isTrackSlotsEnabled isTrackSolo "
             "isTrackSwapChannels trackCount trackNumber",
    "patterns": "getActivePatternGroup getChannelLoopStyle getPatternColor getPatternGroupCount "
                "getPatternGroupName getPatternLength getPatternName getPatternsInGroup isPatternDefault "
                "isPatternSelected patternCount patternMax patternNumber",
    "playlist": "getPerformanceModeState getSongStartTickPos getTrackActivityLevel getTrackColor getTrackName "
                "getVisTimeBar getVisTimeStep getVisTimeTick isTrackMuteLock isTrackMuted isTrackSelected "
                "isTrackSolo trackCount",
    "plugins": "getColor getName getPadInfo getParamCount getParamName getParamValue getParamValueString "
               "getPluginName getPresetCount isValid",
    "transport": "getLoopMode getSongLength getSongPos getSongPosHint isPlaying isRecording",
    "ui": "getFocused getFocusedFormCaption getFocusedFormID getFocusedPluginName getHintMsg getProgTitle "
          "getSnapMode getStepEditMode getTimeDispMin getVersion getVisible isInPopupMenu isLoopRecEnabled "
          "isMetronomeEnabled isPrecountEnabled isStartOnInputEnabled",
}

# Changes to the project. Refused while FL Studio says editing is unsafe.
WRITE = {
    "arrangement": "addAutoTimeMarker",
    "channels": "fillEachNSteps midiNoteOn muteChannel processRECEvent quickQuantize setChannelColor "
                "setChannelName setChannelPan setChannelPitch setChannelVolume setGridBit setShuffle "
                "setStepParameterByIndex setTargetFxTrack soloChannel",
    "general": "processRECEvent setDenominator setNumerator setRecPPQ",
    "mixer": "afterRoutingChanged armTrack enableTrack enableTrackSlots linkChannelToTrack muteTrack revTrackPolarity "
             "setCurrentTempo setEqBandwidth setEqFrequency setEqGain setPluginMixLevel setPluginMuteState "
             "setRouteTo setRouteToLevel setSlotColor setTrackColor setTrackInput setTrackName setTrackPan "
             "setTrackStereoSep setTrackVolume soloTrack swapTrackChannels",
    "patterns": "clearPattern clonePattern duplicatePatternData movePattern setChannelLoop setPatternColor "
                "setPatternLength setPatternName",
    "playlist": "muteTrack muteTrackLock setTrackColor setTrackName soloTrack",
    "plugins": "nextPreset prevPreset setParamValue",
}

# Moves the view or the transport; never changes project data by itself.
CONTROL = {
    "channels": "focusEditor selectChannel selectOneChannel showCSForm showEditor",
    "general": "undoDown undoUp",
    "mixer": "focusEditor setActiveTrack setTrackNumber",
    "patterns": "jumpToPattern",
    "transport": "record setLoopMode setPlaybackSpeed setSongPos start stop",
    "ui": "hideWindow openEventEditor setFocused setHintMsg showWindow",
}


def _table():
    table = {}
    for kind, group in (("r", READ), ("w", WRITE), ("c", CONTROL)):
        for module, names in group.items():
            for name in names.split():
                table[module + "." + name] = (kind, MODULES[module], name)
    return table


TABLE = _table()

state = {
    "last": "",          # id of the last request handled, so nothing runs twice
    "generation": 0,     # goes up when a project is loaded
    "session": "",       # new each time FL Studio loads this script
    "idle": 0, "idle_first": 0.0, "idle_last": 0.0,
    "wake": 0, "midi": 0, "write_error": "", "busy": False,
}


def _plain(value):
    if value is None or isinstance(value, (bool, int, str)):
        return value
    if isinstance(value, float):
        return value if value == value and abs(value) != float("inf") else None
    if isinstance(value, (list, tuple)):
        return [_plain(v) for v in value]
    if isinstance(value, (bytes, bytearray)):
        return bytes(value).hex()
    return str(value)[:MAX_TEXT]


def _check_args(args):
    if not isinstance(args, list) or len(args) > 8:
        raise ValueError("bad argument list")
    for a in args:
        if isinstance(a, str):
            if len(a) > MAX_TEXT or "\x00" in a:
                raise ValueError("bad text argument")
        elif not isinstance(a, (bool, int, float)):
            raise ValueError("bad argument type")
    return args


def _call(name, args):
    kind, module, attr = TABLE[name]
    fn = getattr(module, attr, None)
    if fn is None:
        return {"x": "missing"}
    try:
        return {"v": _plain(fn(*_check_args(args)))}
    except Exception as e:                       # FL raises many exception types
        return {"x": type(e).__name__, "m": str(e)[:200]}


def _safe():
    check = getattr(general, "safeToEdit", None)
    try:
        return True if check is None else bool(check())
    except Exception:
        return True


def _same_project(request):
    """A request can name the running FL Studio and the project it is meant for."""
    return all(request.get(k) is None or request[k] == state[k] for k in ("session", "generation"))


def _run(request):
    calls = request.get("calls")
    if not isinstance(calls, list) or len(calls) > MAX_CALLS:
        return {"error": "bad_request"}
    kinds = set()
    for c in calls:
        if not isinstance(c, list) or len(c) != 2 or c[0] not in TABLE:
            return {"error": "not_allowed", "detail": str(c[0])[:80] if isinstance(c, list) and c else ""}
        kinds.add(TABLE[c[0]][0])
    writes = "w" in kinds
    if writes and request.get("write") is not True:
        return {"error": "write_not_declared"}
    if "c" in kinds and not writes and request.get("control") is not True:
        return {"error": "control_not_declared"}
    if writes and not _safe():
        return {"error": "unsafe_now"}

    # Guards: the target must still be what the caller looked at.
    for g in request.get("guards") or []:
        if not isinstance(g, list) or len(g) != 3 or g[0] not in TABLE or TABLE[g[0]][0] != "r":
            return {"error": "bad_request"}
        if _call(g[0], g[1]).get("v") != g[2]:
            return {"error": "target_changed", "detail": g[0]}

    label = request.get("undo")
    if writes and isinstance(label, str) and label:
        try:
            general.saveUndo(label[:60], int(request.get("undo_flags") or 0))
        except Exception:
            pass

    started = time.time()
    results = []
    for c in calls:
        results.append(_call(c[0], c[1]))
        # A write request always runs to its end; a long read may be continued.
        if not writes and time.time() - started > SLICE:
            break
    return {"results": results, "done": len(results)}


def _probe():
    """What this FL Studio offers. Function names and versions only."""
    modules = {}
    for name in ("os", "socket", "threading", "ctypes", "subprocess", "zlib", "hashlib"):
        try:
            __import__(name)
            modules[name] = True
        except BaseException as e:
            modules[name] = type(e).__name__
    known = {}
    for name, module in MODULES.items():
        known[name] = sorted(n for n in dir(module) if not n.startswith("_"))
    ticks = state["idle"]
    span = state["idle_last"] - state["idle_first"]
    return {
        "python": sys.version.split()[0], "platform": sys.platform, "modules": modules, "functions": known,
        "missing": sorted(n for n, (_, m, a) in TABLE.items() if not hasattr(m, a)),
        "idle": {"count": ticks, "interval_ms": round(1000 * span / (ticks - 1), 1) if ticks > 1 else None},
        "wake": state["wake"], "midi": state["midi"],
        "port_out": bool(device.isAssigned()), "write_error": state["write_error"],
    }


def _save_new():
    """FL Studio's own "Save new version": the file the user is working on stays as it is."""
    if transport.isPlaying() or transport.isRecording():
        return {"error": "stop_first"}
    if not _safe():
        return {"error": "unsafe_now"}
    transport.globalTransport(midi.FPT_SaveNew, 1)
    return {"results": [{"v": general.getChangedFlag()}], "done": 1}


OPS = {"probe": lambda request: _probe(), "run": _run, "save_new": lambda request: _save_new()}


def _answer(request_id, body):
    body.update(id=request_id, protocol=PROTOCOL, generation=state["generation"], session=state["session"])
    text = json.dumps(body, ensure_ascii=True)
    try:
        with open(RESPONSE, "w") as f:
            f.write(text)
        state["write_error"] = ""
    except Exception as e:
        state["write_error"] = type(e).__name__
        print("bridge: cannot write the answer file:", type(e).__name__)


def _claim(rid):
    """Takes a change before it runs. Mode "x" makes a file only if it is not there,
    so exactly one can take it: this script, the same script on a second MIDI input,
    or the program outside, which takes it back that way. Returns "" if it is ours."""
    try:
        with open(TAKEN + rid, "x"):
            return ""
    except FileExistsError:
        return "taken"
    except Exception:
        return "folder_not_writable"


def _expired(request):
    expires = request.get("expires")
    return not isinstance(expires, (int, float)) or time.time() > expires


def poll():
    if state["busy"]:
        return
    state["busy"] = True
    try:
        try:
            with open(REQUEST, "r") as f:
                text = f.read(MAX_REQUEST + 1)
        except OSError:
            return
        if not text or len(text) > MAX_REQUEST:
            return
        try:
            request = json.loads(text)
        except ValueError:
            return                                # half written; the next poll sees it whole
        if not isinstance(request, dict):
            return
        rid = request.get("id")
        if not isinstance(rid, str) or not rid or len(rid) > 64 or rid == state["last"]:
            return
        if any(c not in "0123456789abcdef" for c in rid):
            return                                # it becomes a part of a file name
        state["last"] = rid
        if _expired(request):
            return                                # left over from an earlier session
        refused = ""
        if request.get("protocol") != PROTOCOL:
            refused = "protocol"
        elif not _same_project(request):
            refused = "project_changed"
        elif request.get("write") or request.get("control"):
            refused = _claim(rid)
            if refused == "taken":
                return                            # somebody else answers, or nobody waits any more
            if not refused and _expired(request):
                refused = "expired"
        if refused:
            body = {"error": refused}
        else:
            try:
                op = OPS.get(request.get("op"))
                body = op(request) if op else {"error": "bad_request"}
            except Exception as e:
                body = {"error": "internal", "detail": type(e).__name__}
        _answer(rid, body)
    finally:
        state["busy"] = False


def OnInit():
    state["session"] = "%x%08x" % (int(time.time()), random.getrandbits(32))
    print("bridge: ready")


def OnIdle():
    now = time.time()
    if not state["idle"]:
        state["idle_first"] = now
    state["idle"] += 1
    state["idle_last"] = now
    if state["idle"] % 2 == 0:
        poll()


def _wake(event):
    event.handled = True
    state["wake"] += 1
    poll()


def OnMidiMsg(event):
    # The bridge owns this port. Nothing arriving on it may play notes or move controls.
    state["midi"] += 1
    _wake(event)


def OnSysEx(event):
    _wake(event)


def OnProjectLoad(status):
    # Called when loading starts, ends and fails. After each of them the project
    # may be another one than before.
    state["generation"] += 1
