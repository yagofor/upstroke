"""A stand-in for FL Studio, so that the bridge can be tested without it.

It loads the installed scripts the way FL Studio does and offers them the same
modules, backed by a small project in memory. Only the behaviour the bridge
relies on is imitated. Commands arrive as lines on stdin:
  notes            run the piano roll script
  load             pretend another project was opened
  tempo N          the user changes the tempo
  select C         the user goes to channel C, and the piano roll follows
  pattern N        the user goes to pattern N, and the piano roll follows
  nudge            the user moves the first note of the open piano roll
  blind FN         MODULE.FUNCTION fails from now on
  answer FN JSON   MODULE.FUNCTION returns this from now on
  slow N           changing the pan of a mixer track takes N seconds
  halt N           FL Studio does nothing for N seconds
  keep             opening a piano roll does not select its channel from now on
  hesitate N       the script waits N seconds after it has read a change, before it takes it
  old              the script in FL Studio is one from before the last change of the protocol
  stuck            the pan of mixer tracks can be changed only once
  unsafe N         refuse edits for the next N checks
  dump             print the project as JSON
  quit
Usage: fakefl.py USER_DATA_DIR [--api N]
"""

import json
import os
import sys
import threading
import time
import types

ROOT = sys.argv[1]
API = int(sys.argv[3]) if len(sys.argv) > 3 else 46
TRACKS, SLOTS = 127, 25 if API >= 46 else 10
PARAMS = ["Low gain", "Low freq", "", "Output"]


def track(i):
    return {"name": "Master" if i == 0 else "Insert %d" % i, "color": 0x636C71, "vol": 0.8, "pan": 0.0, "sep": 0.0,
            "mute": 0, "solo": 0, "arm": 0, "slots_on": 1, "pol": 0, "swap": 0, "sends": {0: 0.8} if i else {}, "fx": {},
            "eq": [[0.5, 0.2 * (b + 1), 0.3] for b in range(3)]}


def plugin(name):
    return {"name": name, "values": [0.5] * len(PARAMS), "mix": 1.0, "mute": 0, "color": 0, "preset": 3}


class P:
    def __init__(self):
        self.tracks = [track(i) for i in range(TRACKS)]
        self.tracks[1]["fx"] = {0: plugin("Fruity Parametric EQ 2"), 1: plugin("Fruity Limiter")}
        self.tracks[2]["name"] = "Vokal ğüş"
        self.channels = [{"name": n, "color": 0x48515B, "vol": 0.78125, "pan": 0.0, "mute": 0, "fx": f, "steps": {}, "plugin": plugin(p)}
                         for n, f, p in (("Kick", 1, "FPC"), ("Lead", 2, "Sytrus"))]
        self.patterns = {1: {"name": "Pattern 1", "len": 4, "color": 0x111111}, 2: {"name": "Nakarat", "len": 8, "color": 0x222222}}
        self.lanes = [{"name": "Track %d" % (i + 1), "color": 0, "mute": 0, "solo": 0} for i in range(500)]
        self.tempo, self.pattern, self.playing, self.mode, self.changed = 130.0, 1, False, 0, 0
        self.undo, self.markers, self.notes, self.roll = [], [], {}, None
        self.recording = False
        self.selected = 0
        self.before_jump = None


p = P()
unsafe = 0


def mod(name, functions):
    m = types.ModuleType(name)
    for k, v in functions.items():
        setattr(m, k, v)
    sys.modules[name] = m
    return m


def edit(fn):
    def inner(*a):
        p.changed = 1
        return fn(*a)
    return inner


def get(field):
    return lambda i, *_: p.tracks[i][field]


def put(field, kind=float):
    @edit
    def inner(i, v=-1, *_):
        p.tracks[i][field] = (not p.tracks[i][field]) if v == -1 and kind is int else kind(v)
    return inner


def ch(i):
    if not 0 <= i < len(p.channels):
        raise TypeError("Index out of range")
    return p.channels[i]


def plug(i, slot):
    return ch(i)["plugin"] if slot < 0 else p.tracks[i]["fx"].get(slot)


def need(i, slot):
    x = plug(i, slot)
    if x is None:
        raise TypeError("Plugin not valid")
    return x


def setkey(target, key, kind=lambda v: v):
    @edit
    def inner(*a):
        target(*a)[key] = kind(a[-1])
    return inner


def set_route(i, d, on, *_):
    p.changed = 1
    if on:
        p.tracks[i]["sends"].setdefault(d, 0.8)
    else:
        p.tracks[i]["sends"].pop(d, None)


def db(v):
    import math
    g = (math.exp(v * 1.25 * math.log(11)) - 1) * 0.1
    return 20 * math.log10(g) if g > 0 else -120.0


def arm(i):
    p.tracks[i]["arm"] = int(not p.tracks[i]["arm"])


def step(i, s):
    return ch(i)["steps"].setdefault(p.pattern, {}).setdefault(s, None)


def set_bit(i, s, v, *_):
    p.changed = 1
    steps = ch(i)["steps"].setdefault(p.pattern, {})
    if v:
        steps[s] = steps.get(s) or {0: 60, 1: 100, 2: 64, 3: 120, 4: 64, 7: 0}
    else:
        steps.pop(s, None)


def get_step(i, s, q, *_):
    return (ch(i)["steps"].get(p.pattern, {}).get(s) or {}).get(q, 0)


def set_step(i, pat, s, q, v, *_):
    ch(i)["steps"][pat][s][q] = v


def jump(i):
    p.before_jump, p.pattern = p.pattern, i


def pattern_number():
    # FL Studio may give the old value for a moment after a change.
    late, p.before_jump = p.before_jump, None
    return p.pattern if late is None else late


def clone(i):
    n = max(p.patterns) + 1
    p.patterns[n] = dict(p.patterns[i], name=p.patterns[i]["name"] + " #2")


def safe():
    global unsafe
    if unsafe > 0:
        unsafe -= 1
        return 0
    return 1


def param(i, idx, slot):
    v = need(idx, slot)["values"]
    if not 0 <= i < len(v):
        raise TypeError("Param out of range")
    return v


@edit
def set_param(v, i, idx, slot=-1, *_):
    param(i, idx, slot)[i] = v


mixer = {
    "trackCount": lambda: TRACKS, "getTrackName": get("name"), "setTrackName": put("name", str), "getTrackColor": get("color"),
    "setTrackColor": put("color", lambda v: int(v)), "getTrackVolume": lambda i, m=0: db(p.tracks[i]["vol"]) if m else p.tracks[i]["vol"],
    "setTrackVolume": put("vol"), "getTrackPan": get("pan"), "setTrackPan": put("pan"), "getTrackStereoSep": get("sep"),
    "setTrackStereoSep": put("sep"), "isTrackMuted": get("mute"), "muteTrack": put("mute", int), "isTrackSolo": get("solo"),
    "soloTrack": put("solo", int), "isTrackArmed": get("arm"), "armTrack": arm, "isTrackSlotsEnabled": get("slots_on"),
    "enableTrackSlots": put("slots_on", int), "isTrackRevPolarity": get("pol"), "revTrackPolarity": put("pol", int),
    "isTrackSwapChannels": get("swap"), "swapTrackChannels": put("swap", int),
    "getRouteSendActive": lambda i, d: int(d in p.tracks[i]["sends"]), "setRouteTo": set_route,
    "getRouteToLevel": lambda i, d: p.tracks[i]["sends"].get(d, 0.0),
    "setRouteToLevel": lambda i, d, v: p.tracks[i]["sends"].__setitem__(d, v), "afterRoutingChanged": lambda: None,
    "getEqBandCount": lambda: 3, "getCurrentTempo": lambda *_: p.tempo * 1000,
    "getPluginMixLevel": lambda i, s: need(i, s)["mix"], "setPluginMixLevel": setkey(lambda i, s, v: need(i, s), "mix"),
    "getSlotColor": lambda i, s: need(i, s)["color"], "setSlotColor": setkey(lambda i, s, v: need(i, s), "color"),
    "getTrackPeaks": lambda i, m: 0.25,
}
for n, name in enumerate(("Gain", "Frequency", "Bandwidth")):
    mixer["getEq" + name] = lambda i, b, *_, n=n: p.tracks[i]["eq"][b][n]
    mixer["setEq" + name] = lambda i, b, v, n=n: p.tracks[i]["eq"][b].__setitem__(n, v)
if API >= 46:
    mixer["getSlotCount"] = lambda i: SLOTS
    stale = []  # as seen in FL Studio 26.2.1: a read right after the change can still give the old value

    @edit
    def set_mute(i, s, v):
        stale[:] = [need(i, s)["mute"]]
        need(i, s)["mute"] = v

    mixer["getPluginMuteState"] = lambda i, s: stale.pop() if stale else need(i, s)["mute"]
    mixer["setPluginMuteState"] = set_mute
mod("mixer", mixer)

mod("channels", {
    "channelCount": lambda g=False: len(p.channels), "selectedChannel": lambda none=False, offset=0, g=False: p.selected, "getChannelName": lambda i, *_: ch(i)["name"],
    "setChannelName": edit(lambda i, v, *_: ch(i).__setitem__("name", v)), "getChannelColor": lambda i, *_: ch(i)["color"],
    "setChannelColor": edit(lambda i, v, *_: ch(i).__setitem__("color", v)), "getChannelVolume": lambda i, m=False, g=False: ch(i)["vol"],
    "setChannelVolume": edit(lambda i, v, *_: ch(i).__setitem__("vol", v)), "getChannelPan": lambda i, *_: ch(i)["pan"],
    "setChannelPan": edit(lambda i, v, *_: ch(i).__setitem__("pan", v)), "isChannelMuted": lambda i, *_: bool(ch(i)["mute"]),
    "muteChannel": edit(lambda i, v=-1, *_: ch(i).__setitem__("mute", v)), "getTargetFxTrack": lambda i, *_: ch(i)["fx"],
    "setTargetFxTrack": edit(lambda i, v, *_: ch(i).__setitem__("fx", v)), "getRecEventId": lambda i, *_: i << 16,
    "getGridBit": lambda i, s, *_: int(s in ch(i)["steps"].get(p.pattern, {})), "setGridBit": set_bit,
    "selectOneChannel": lambda i, *_: setattr(p, "selected", i),
    "getCurrentStepParam": get_step, "setStepParameterByIndex": set_step,
})
mod("patterns", {
    "patternCount": lambda: len(p.patterns), "patternNumber": pattern_number, "patternMax": lambda: 999,
    "isPatternDefault": lambda i: i not in p.patterns, "getPatternName": lambda i: p.patterns.get(i, {"name": "Pattern %d" % i})["name"],
    "setPatternName": lambda i, v: p.patterns[i].__setitem__("name", v), "getPatternColor": lambda i: p.patterns[i]["color"],
    "setPatternColor": lambda i, v: p.patterns[i].__setitem__("color", v), "getPatternLength": lambda i: p.patterns[i]["len"],
    "setPatternLength": lambda i, v: p.patterns[i].__setitem__("len", v), "clonePattern": clone,
    "jumpToPattern": jump,
})


def lane(i):
    if not 1 <= i <= 500:
        raise TypeError("Index out of range")
    return p.lanes[i - 1]


mod("playlist", {
    "trackCount": lambda: 500, "getTrackName": lambda i: lane(i)["name"], "setTrackName": lambda i, v: lane(i).__setitem__("name", v),
    "getTrackColor": lambda i: lane(i)["color"], "setTrackColor": lambda i, v: lane(i).__setitem__("color", v),
    "isTrackMuted": lambda i: lane(i)["mute"], "muteTrack": lambda i, v=-1: lane(i).__setitem__("mute", v),
    "isTrackSolo": lambda i: lane(i)["solo"], "soloTrack": lambda i, v=-1, g=False: lane(i).__setitem__("solo", v),
})
mod("plugins", {
    "isValid": lambda i, s=-1, g=False: plug(i, s) is not None, "getPluginName": lambda i, s=-1, u=False, g=False: need(i, s)["name"],
    "getParamCount": lambda i, s=-1, g=False: len(need(i, s)["values"]),
    "getParamName": lambda q, i, s=-1, g=False: (param(q, i, s), PARAMS[q])[1],
    "getParamValue": lambda q, i, s=-1, g=False: param(q, i, s)[q], "setParamValue": set_param,
    "getParamValueString": lambda q, i, s=-1, m=0, g=False: "%.1f dB" % (36 * param(q, i, s)[q] - 18),
    "getPresetCount": lambda i, s=-1, g=False: 12, "getName": lambda i, s=-1, f=0, q=0, g=False: "Preset %d" % need(i, s)["preset"],
    "nextPreset": lambda i, s=-1, g=False: need(i, s).__setitem__("preset", need(i, s)["preset"] + 1),
    "prevPreset": lambda i, s=-1, g=False: need(i, s).__setitem__("preset", need(i, s)["preset"] - 1),
})
mod("general", {
    "processRECEvent": edit(lambda i, v, f: setattr(p, "tempo", v / 1000) if i == 0x40000005 and f & 0x11 == 0x11 else None),
    "getVersion": lambda: API, "getChangedFlag": lambda: p.changed, "getRecPPQ": lambda: 96, "safeToEdit": safe,
    "saveUndo": lambda n, f, u=True: p.undo.append(n), "getUndoHistoryCount": lambda: len(p.undo),
})
mod("transport", {
    "isPlaying": lambda: p.playing, "isRecording": lambda: p.recording, "start": lambda: setattr(p, "playing", True),
    "stop": lambda: setattr(p, "playing", False), "getLoopMode": lambda: p.mode, "setLoopMode": lambda: setattr(p, "mode", 1 - p.mode),
    "getSongPosHint": lambda: "1:01:00", "setSongPos": lambda v, m=-1: None, "record": lambda: setattr(p, "recording", not p.recording),
    "globalTransport": lambda c, v, *_: open(os.path.join(ROOT, "Projects", "new_%d.flp" % c), "wb").close(),
})
mod("arrangement", {"addAutoTimeMarker": lambda t, n: (p.markers.append((t, n)), p.undo.append("marker"))})
mod("ui", {
    "getVersion": lambda m=4: "Producer Edition v26.2.0", "getProgTitle": lambda: "Fake - FL Studio", "showWindow": lambda i: None, "getVisible": lambda i: 1,
    "setFocused": lambda i: None, "openEventEditor": lambda e, m, w=0: (setattr(p, "roll", (p.pattern, e >> 16)), setattr(p, "selected", e >> 16)),
})
mod("device", {"isAssigned": lambda: False})
mod("midi", {"PL_LoadOk": 100, "FPT_SaveNew": 93})


class Note:
    def __init__(self):
        self.number, self.time, self.length, self.group, self.color, self.pitchofs, self.repeats = 60, 0, 0, 0, 0, 0, 0
        self.pan = self.release = self.fcut = self.fres = 0.5
        self.velocity = 0.8
        self.slide = self.porta = self.muted = self.selected = False


class Score:
    PPQ = 96
    noteCount = property(lambda self: len(self.list()))

    def list(self):
        return p.notes.setdefault(p.roll, [])

    def getNote(self, i):
        return self.list()[i]

    def deleteNote(self, i):
        del self.list()[i]

    def addNote(self, n):
        self.list().append(n)
        self.list().sort(key=lambda x: x.time)


mod("flpianoroll", {"Note": Note, "score": Score()})


def load(path):
    with open(path, encoding="utf-8") as f:
        source = f.read()
    space = {"__name__": "script"}  # FL Studio sets no __file__ either
    exec(compile(source, os.path.basename(path), "exec"), space)
    return space


def script(kind):
    base = os.path.join(ROOT, "Settings", kind)
    for folder, _, names in os.walk(base):
        for n in names:
            if n.endswith((".py", ".pyscript")):
                return os.path.join(folder, n)
    raise SystemExit("no script in " + base)


commands = []


def listen():
    for line in sys.stdin:
        commands.append(line.split())
    commands.append(["quit"])


bridge = load(script("Hardware"))
bridge["OnInit"]()
threading.Thread(target=listen, daemon=True).start()
print("ready", flush=True)
while True:
    bridge["OnIdle"]()
    while commands:
        c = commands.pop(0)
        if c[0] == "quit":
            sys.exit(0)
        if c[0] == "tempo":
            p.tempo = float(c[1])
        elif c[0] == "select":
            p.selected = int(c[1])
            p.roll = (p.pattern, p.selected)
        elif c[0] == "pattern":
            p.pattern = int(c[1])
            p.roll = (p.pattern, p.roll[1])
        elif c[0] == "nudge":
            p.notes[p.roll][0].time += 24
        elif c[0] == "blind":
            def fail(*_):
                raise RuntimeError("Operation unsafe at current time")
            module, name = c[1].split(".")
            setattr(sys.modules[module], name, fail)
        elif c[0] == "answer":
            module, name = c[1].split(".")
            setattr(sys.modules[module], name, lambda *_, v=json.loads(c[2]): v)
        elif c[0] == "slow":
            pan = sys.modules["mixer"].setTrackPan
            sys.modules["mixer"].setTrackPan = lambda *a, n=float(c[1]): (time.sleep(n), pan(*a))[1]
        elif c[0] == "keep":
            sys.modules["ui"].openEventEditor = lambda e, m, w=0: setattr(p, "roll", (p.pattern, e >> 16))
        elif c[0] == "hesitate":
            take = bridge["_claim"]
            bridge["_claim"] = lambda rid, n=float(c[1]): (time.sleep(n), take(rid))[1]
        elif c[0] == "old":
            bridge["PROTOCOL"] = 1
        elif c[0] == "halt":
            time.sleep(float(c[1]))
        elif c[0] == "stuck":
            change = sys.modules["mixer"].setTrackPan

            def once(*a):
                sys.modules["mixer"].setTrackPan = lambda *_: None
                return change(*a)
            sys.modules["mixer"].setTrackPan = once
        elif c[0] == "notes":
            load(script("Piano roll scripts"))
        elif c[0] == "load":
            bridge["OnProjectLoad"](0)
            p.__init__()
            bridge["OnProjectLoad"](100)
        elif c[0] == "unsafe":
            unsafe = int(c[1])
        elif c[0] == "rename":
            p.tracks[int(c[1])]["name"] = c[2]
        elif c[0] == "dump":
            print(json.dumps({"tracks": p.tracks[:4], "channels": p.channels, "undo": p.undo, "tempo": p.tempo, "markers": p.markers}), flush=True)
            continue
        print("ok", flush=True)
    time.sleep(0.005)
