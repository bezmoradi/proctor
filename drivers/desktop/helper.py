import base64
import importlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import wave

MAX_TEXT = 1 << 20
MAX_NODES = 2000
MAX_DEPTH = 64
MAX_NODE_TEXT = 1 << 16
MAX_TREE_TEXT = 4 << 20
MAX_WINDOWS = 10000

stdin = sys.stdin.buffer
stdout = sys.stdout.buffer
sys.stdout = sys.stderr

state = {"display": None, "atspi": None}


class Failure(Exception):
    def __init__(self, cause, message):
        super().__init__(message)
        self.cause = cause
        self.message = message


def send(obj):
    stdout.write(json.dumps(obj, ensure_ascii=False).encode("utf-8") + b"\n")
    stdout.flush()


def remaining(req):
    left = req["deadline"] - time.monotonic()
    if left <= 0:
        raise Failure("timeout", "the step's deadline passed before the helper could start")
    return left


def display():
    d = state["display"]
    if d is not None:
        return d
    try:
        from Xlib import display as xdisplay
    except ImportError:
        raise Failure("unreachable", "python3-xlib isn't installed in the container; the driver's image recipe installs it")
    try:
        d = xdisplay.Display()
    except Exception as e:
        raise Failure("unreachable", "can't open the X display %s: %s" % (os.environ.get("DISPLAY", "(DISPLAY isn't set)"), e))
    state["display"] = d
    return d


def drop_display():
    d = state["display"]
    state["display"] = None
    if d is not None:
        try:
            d.close()
        except Exception:
            pass


def round_trip():
    d = display()
    try:
        d.get_input_focus()
    except Exception as e:
        drop_display()
        raise Failure("unreachable", "the X display %s doesn't answer: %s" % (os.environ.get("DISPLAY", ""), e))
    return d


def gone():
    from Xlib import error
    return (error.BadWindow, error.BadDrawable)


def need(program):
    if shutil.which(program) is None:
        raise Failure("unreachable", "%s isn't installed in the container; the driver's image recipe installs it" % program)


def run(req, argv, data=None, check=True):
    left = remaining(req)
    try:
        p = subprocess.run(argv, input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=left)
    except subprocess.TimeoutExpired:
        raise Failure("timeout", "%s didn't finish before the step's deadline" % argv[0])
    if check and p.returncode != 0:
        raise Failure("query_error", "%s exited %d: %s" % (argv[0], p.returncode, p.stderr.decode("utf-8", "replace").strip()[:500]))
    return p


def prop_text(d, w, name, kind):
    try:
        p = w.get_full_property(d.intern_atom(name), d.intern_atom(kind) if kind else 0)
    except gone():
        return None
    if p is None:
        return None
    v = p.value
    if isinstance(v, bytes):
        return v.decode("utf-8", "replace")
    if isinstance(v, str):
        return v
    return None


def title_of(d, w):
    t = prop_text(d, w, "_NET_WM_NAME", "UTF8_STRING")
    if t is None:
        try:
            n = w.get_wm_name()
        except (*gone(), TypeError, UnicodeDecodeError):
            n = None
        if isinstance(n, bytes):
            n = n.decode("latin-1")
        t = n
    return t


def focus_chain(d):
    from Xlib import X
    f = d.get_input_focus().focus
    out = set()
    if isinstance(f, int) or f in (X.NONE, X.PointerRoot):
        return out
    root = d.screen().root.id
    w = f
    while w is not None and w.id != root and len(out) < 64:
        out.add(w.id)
        try:
            w = w.query_tree().parent
        except gone():
            break
    return out


def list_windows(d):
    from Xlib import X
    root = d.screen().root
    focused = focus_chain(d)
    found = []
    stack = [(root, True)]
    seen = 0
    while stack:
        w, parent_viewable = stack.pop()
        try:
            children = w.query_tree().children
        except gone():
            continue
        for c in children:
            seen += 1
            if seen > MAX_WINDOWS:
                raise Failure("query_error", "the display has more than %d windows, more than the driver reads" % MAX_WINDOWS)
            try:
                attrs = c.get_attributes()
            except gone():
                continue
            viewable = parent_viewable and attrs.map_state == X.IsViewable
            stack.append((c, viewable))
            if not viewable:
                continue
            title = title_of(d, c)
            try:
                cls = c.get_wm_class()
            except (*gone(), TypeError, UnicodeDecodeError):
                cls = None
            if title is None and not cls:
                continue
            try:
                g = c.get_geometry()
                pos = root.translate_coords(c, 0, 0)
            except gone():
                continue
            pid = None
            try:
                pp = c.get_full_property(d.intern_atom("_NET_WM_PID"), X.AnyPropertyType)
                if pp is not None and len(pp.value) > 0:
                    pid = int(pp.value[0])
            except gone():
                pid = None
            found.append({
                "id": c.id,
                "title": title or "",
                "instance": cls[0] if cls else "",
                "class": cls[1] if cls else "",
                "x": pos.x,
                "y": pos.y,
                "width": g.width,
                "height": g.height,
                "focused": c.id in focused,
                "pid": pid,
            })
    return found


def matches(win, m):
    if "title" in m and win["title"] != m["title"]:
        return False
    if "title_prefix" in m and not win["title"].startswith(m["title_prefix"]):
        return False
    if "class" in m and m["class"] not in (win["class"], win["instance"]):
        return False
    return True


def find_windows(req, m):
    d = display()
    try:
        all_windows = list_windows(d)
    except Failure:
        raise
    except Exception as e:
        drop_display()
        raise Failure("unreachable", "can't list the X display's windows: %s" % e)
    return [w for w in all_windows if matches(w, m)]


def one_window(req, m, alias):
    found = find_windows(req, m)
    if not found:
        raise Failure("query_error", "no window on the display matches window %s (%s)" % (alias, describe(m)))
    if len(found) > 1:
        names = ", ".join("%r" % w["title"] for w in found[:5])
        raise Failure("query_error", "%d windows match window %s (%s): %s; make its policy entry match one" % (len(found), alias, describe(m), names))
    return found[0]


def describe(m):
    parts = []
    for k in ("title", "title_prefix", "class"):
        if k in m:
            parts.append("%s %r" % (k, m[k]))
    return ", ".join(parts)


def op_ping(req):
    tools = {}
    for t in ("xdotool", "xclip", "paplay"):
        tools[t] = shutil.which(t) is not None
    atspi_missing = ""
    try:
        import gi
        gi.require_version("Atspi", "2.0")
        importlib.import_module("gi.repository.Atspi")
    except (ImportError, ValueError) as e:
        atspi_missing = str(e) or type(e).__name__
    return {"display": os.environ.get("DISPLAY", ""), "tools": tools, "atspi_missing": atspi_missing, "python": "%d.%d" % sys.version_info[:2]}


def write_wav(req, data, tmp):
    path = os.path.join(tmp, "sound.wav")
    with open(path, "wb") as f:
        f.write(data)
    try:
        with wave.open(path, "rb") as w:
            frames = w.getnframes()
            rate = w.getframerate()
    except Exception as e:
        raise Failure("invalid_request", "%s isn't a WAV file Python's wave module reads: %s" % (req.get("file", "the sound"), e))
    ms = int(frames * 1000 / rate) if rate else 0
    return path, ms


KEY_ALIASES = {"alt": "Alt_L", "ctrl": "Control_L", "control": "Control_L", "meta": "Meta_L", "super": "Super_L", "shift": "Shift_L"}


def x11():
    lib = state.get("x11")
    if lib is not None:
        return lib
    import ctypes
    try:
        lib = ctypes.CDLL("libX11.so.6")
    except OSError as e:
        raise Failure("unreachable", "libX11.so.6, which xdotool uses, can't be loaded in the session: %s" % e)
    lib.XStringToKeysym.argtypes = [ctypes.c_char_p]
    lib.XStringToKeysym.restype = ctypes.c_ulong
    state["x11"] = lib
    return lib


def key_token(d, modifiers, name):
    sym = x11().XStringToKeysym(KEY_ALIASES.get(name.lower(), name).encode("ascii"))
    if sym == 0:
        raise Failure("invalid_request", "%r isn't an X keysym name, such as Return, F5, a or Control_R, nor ctrl, control, shift, alt, meta or super; xdotool would skip it and press the rest (DESKTOP-01)" % name)
    places = list(d.keysym_to_keycodes(sym))
    if not any(code in modifiers for code, _ in places):
        return name
    own = [code for code, level in places if level == 0 and code in modifiers]
    if not own:
        raise Failure("invalid_request", "%s is a modifier the session's keymap has only on a shifted level of another key, so no key holds it alone; xdotool would press that key with Shift (DESKTOP-01)" % name)
    code = own[0]
    if code < 10:
        raise Failure("driver_failed", "the X server maps %s to keycode %d, which xdotool can't be given as a number, and by name xdotool would also press the modifier's first key" % (name, code))
    return str(code)


def follow_keymap(d):
    from Xlib import X
    while d.pending_events():
        event = d.next_event()
        if event.type == X.MappingNotify:
            d.refresh_keyboard_mapping(event)


def resolve_chain(chain):
    d = display()
    follow_keymap(d)
    modifiers = {code for row in d.get_modifier_mapping() for code in row if code}
    out = []
    for item in chain:
        kind, value = item[0], item[1]
        if kind in ("press", "down", "up"):
            value = "+".join(key_token(d, modifiers, part) for part in value.split("+"))
        out.append([kind, value])
    return out


def chain_argv(chain):
    argv = []
    for item in chain:
        kind, value = item[0], item[1]
        if kind == "press":
            argv += ["key", value]
        elif kind == "down":
            argv += ["keydown", value]
        elif kind == "up":
            argv += ["keyup", value]
        elif kind == "wait":
            argv += ["sleep", "%.3f" % (value / 1000.0)]
    return argv


def release(downs):
    held = []
    for k in reversed(downs):
        try:
            freed = subprocess.run(["xdotool", "keyup", k], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=2).returncode == 0
        except (OSError, subprocess.TimeoutExpired):
            freed = False
        if not freed:
            held.append(k)
    if held:
        return "the driver couldn't release %s, so later steps may find it held" % ", ".join(held)
    return "the driver released the keys it held"


def op_keys(req):
    need("xdotool")
    argv = ["xdotool"]
    win = None
    if req.get("window"):
        win = one_window(req, req["window"], req["alias"])
        argv += ["windowfocus", "--sync", str(win["id"])]
    chain = resolve_chain(req["chain"])
    argv += chain_argv(chain)
    downs = [i[1] for i in chain if i[0] == "down"]
    audio = req.get("audio")
    tmp = None
    player = {"proc": None, "started": None, "error": None}
    timer = None
    try:
        if audio:
            need("paplay")
            tmp = tempfile.mkdtemp(prefix="proctor-desktop-")
            path, sound_ms = write_wav(req, base64.b64decode(audio["data"]), tmp)
        left = remaining(req)
        start = time.monotonic()
        p = subprocess.Popen(argv, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        if audio:
            def play():
                player["started"] = time.monotonic()
                try:
                    player["proc"] = subprocess.Popen(["paplay", "--latency-msec=20", "-d", req["sink"], path], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
                except OSError as e:
                    player["error"] = e
            timer = threading.Timer(max(0, audio["start_ms"]) / 1000.0, play)
            timer.start()
        try:
            _, err = p.communicate(timeout=left)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()
            raise Failure("timeout", "the key chain didn't finish before the step's deadline; %s" % release(downs))
        end = time.monotonic()
        if p.returncode != 0:
            raise Failure("query_error", "xdotool exited %d: %s; %s" % (p.returncode, err.decode("utf-8", "replace").strip()[:500], release(downs)))
        out = {"duration_ms": int((end - start) * 1000)}
        if win is not None:
            out["window_id"] = win["id"]
        if audio:
            if timer is not None:
                timer.cancel()
                timer.join()
            if player["error"] is not None:
                raise Failure("query_error", "paplay couldn't start: %s" % player["error"])
            pr = player["proc"]
            if pr is None:
                out.update({"audio_ms": 0, "audio_finished": False, "audio_started_ms": None})
            else:
                finished = pr.poll() is not None
                stopped = time.monotonic()
                if not finished:
                    pr.terminate()
                    try:
                        pr.wait(timeout=2)
                    except subprocess.TimeoutExpired:
                        pr.kill()
                        pr.wait()
                elif pr.returncode != 0:
                    raise Failure("query_error", "paplay exited %d: %s" % (pr.returncode, pr.stderr.read().decode("utf-8", "replace").strip()[:500]))
                played = int((stopped - player["started"]) * 1000)
                if finished:
                    played = min(played, sound_ms)
                out.update({"audio_ms": played, "audio_finished": finished, "audio_started_ms": int((player["started"] - start) * 1000)})
        return out
    finally:
        if timer is not None:
            timer.cancel()
        pr = player["proc"]
        if pr is not None and pr.poll() is None:
            pr.kill()
            pr.wait()
        if tmp is not None:
            shutil.rmtree(tmp, ignore_errors=True)


def op_type(req):
    need("xdotool")
    argv = ["xdotool"]
    win = None
    if req.get("window"):
        win = one_window(req, req["window"], req["alias"])
        argv += ["windowfocus", "--sync", str(win["id"])]
    argv += ["type", "--delay", str(req["delay_ms"]), "--file", "-"]
    start = time.monotonic()
    run(req, argv, data=req["text"].encode("utf-8"))
    out = {"duration_ms": int((time.monotonic() - start) * 1000)}
    if win is not None:
        out["window_id"] = win["id"]
    return out


def op_audio(req):
    need("paplay")
    tmp = tempfile.mkdtemp(prefix="proctor-desktop-")
    try:
        path, sound_ms = write_wav(req, base64.b64decode(req["data"]), tmp)
        start = time.monotonic()
        run(req, ["paplay", "--latency-msec=20", "-d", req["sink"], path])
        return {"duration_ms": int((time.monotonic() - start) * 1000), "sound_ms": sound_ms}
    finally:
        shutil.rmtree(tmp, ignore_errors=True)


TEXT_TARGETS = (("UTF8_STRING", "utf-8"), ("STRING", "latin-1"))


def op_clipboard_get(req):
    need("xclip")
    paste = ["xclip", "-o", "-selection", req["selection"], "-t"]
    offer = run(req, paste + ["TARGETS"], check=False)
    offered = offer.stdout.decode("utf-8", "replace").split() if offer.returncode == 0 else [t for t, _ in TEXT_TARGETS]
    for target, encoding in TEXT_TARGETS:
        if target not in offered:
            continue
        p = run(req, paste + [target], check=False)
        if p.returncode == 0:
            break
    else:
        round_trip()
        return {"text": "", "owned": False, "truncated": False}
    try:
        data = p.stdout.decode(encoding).encode("utf-8")
    except UnicodeDecodeError as e:
        raise Failure("query_error", "the %s selection's %s text isn't valid: %s" % (req["selection"], target, e))
    return {"text": data[:MAX_TEXT].decode("utf-8", "ignore"), "owned": True, "truncated": len(data) > MAX_TEXT}


def op_clipboard_set(req):
    need("xclip")
    left = remaining(req)
    with tempfile.TemporaryFile() as errf:
        try:
            p = subprocess.run(["xclip", "-i", "-selection", req["selection"]], input=req["text"].encode("utf-8"), stdout=subprocess.DEVNULL, stderr=errf, timeout=left, start_new_session=True)
        except subprocess.TimeoutExpired:
            raise Failure("timeout", "xclip didn't finish before the step's deadline")
        if p.returncode != 0:
            errf.seek(0)
            raise Failure("query_error", "xclip exited %d: %s" % (p.returncode, errf.read(500).decode("utf-8", "replace").strip()))
    return {}


def op_window(req):
    found = find_windows(req, req["window"])
    return {"windows": found[:16], "count": len(found)}


def atspi():
    a = state["atspi"]
    if a is not None:
        return a
    try:
        import gi
        gi.require_version("Atspi", "2.0")
        from gi.repository import Atspi, GLib
    except Exception as e:
        raise Failure("unreachable", "AT-SPI isn't available to the helper (python3-gi and gir1.2-atspi-2.0, which the driver's image recipe installs): %s" % e)
    if Atspi.init() not in (0, 1):
        raise Failure("unreachable", "AT-SPI can't start; is the session bus at DBUS_SESSION_BUS_ADDRESS running?")
    state["atspi"] = (Atspi, GLib)
    return state["atspi"]


def pump(GLib):
    ctx = GLib.MainContext.default()
    n = 0
    while ctx.pending() and n < 1000:
        ctx.iteration(False)
        n += 1


def node_text(Atspi, node):
    if "Text" not in node.get_interfaces():
        return None, False
    count = Atspi.Text.get_character_count(node)
    return Atspi.Text.get_text(node, 0, min(count, MAX_NODE_TEXT)), count > MAX_NODE_TEXT


def find_frame(Atspi, title, pid):
    desktop = Atspi.get_desktop(0)
    try:
        desktop.clear_cache()
    except Exception:
        pass
    candidates = []
    unread = 0
    for i in range(desktop.get_child_count()):
        app = desktop.get_child_at_index(i)
        if app is None:
            continue
        try:
            app.clear_cache()
            app_pid = app.get_process_id()
        except Exception:
            unread += 1
            continue
        if pid is not None and app_pid != pid:
            continue
        for j in range(app.get_child_count()):
            f = app.get_child_at_index(j)
            if f is not None and (f.get_name() or "") == title:
                candidates.append(f)
    if unread and not candidates:
        raise Failure("query_error", "%s on the accessibility bus couldn't be read, and no other has a window titled %r" % (counted(unread, "application", "applications"), title))
    showing = [f for f in candidates if f.get_state_set().contains(Atspi.StateType.SHOWING)]
    found = showing or candidates
    if len(found) > 1:
        raise Failure("query_error", "%d windows of the application are titled %r, and the accessibility bus tells windows apart only by title; give each its own title" % (len(found), title))
    return found[0] if found else None


def op_text(req):
    win = one_window(req, req["window"], req["alias"])
    Atspi, GLib = atspi()
    Atspi.set_timeout(2000, 5000)
    pump(GLib)
    remaining(req)
    frame = find_frame(Atspi, win["title"], win["pid"])
    if frame is None:
        return {"found": False, "title": win["title"], "pid": win["pid"], "nodes": [], "truncated": False, "unread": 0}
    nodes = []
    truncated = False
    unread = 0
    total = 0
    stack = [(frame, 0)]
    beyond = []
    while stack:
        if len(nodes) >= MAX_NODES:
            truncated = True
            break
        if time.monotonic() > req["deadline"]:
            raise Failure("timeout", "reading the window's accessible tree didn't finish before the step's deadline")
        node, depth = stack.pop()
        try:
            entry = node_entry(Atspi, node, node.get_state_set())
            size = len(entry["name"].encode("utf-8")) + len(entry["text"].encode("utf-8"))
            if total + size > MAX_TREE_TEXT:
                stack.append((node, depth))
                truncated = True
                break
            total += size
            nodes.append(entry)
            kids, missing = children(node)
            unread += missing
            if depth < MAX_DEPTH:
                for k in reversed(kids):
                    stack.append((k, depth + 1))
            elif kids or missing:
                truncated = True
                beyond.extend(kids)
        except Exception:
            unread += 1
    focus = None
    if (truncated or unread) and not any(n["focused"] for n in nodes) and active(Atspi, frame):
        focus = find_focus(Atspi, [n for n, _ in stack] + beyond, req)
        if focus is None and unread:
            raise Failure("query_error", f"{counted(unread, 'node', 'nodes')} of the window's accessible tree couldn't be read and no node it could read has the keyboard, so which node has it can't be told")
    return {"found": True, "title": win["title"], "pid": win["pid"], "nodes": nodes, "truncated": truncated, "unread": unread, "focus": focus}


def active(Atspi, frame):
    try:
        return frame.get_state_set().contains(Atspi.StateType.ACTIVE)
    except Exception as e:
        raise Failure("query_error", f"couldn't read whether the window is active, so which node has the keyboard can't be told: {e}")


def node_entry(Atspi, node, states):
    text, cut = node_text(Atspi, node)
    return {
        "role": node.get_role_name() or "",
        "name": node.get_name() or "",
        "text": text if text is not None else "",
        "has_text": text is not None,
        "text_truncated": cut,
        "focused": states.contains(Atspi.StateType.FOCUSED),
        "editable": states.contains(Atspi.StateType.EDITABLE),
        "checked": states.contains(Atspi.StateType.CHECKED),
        "showing": states.contains(Atspi.StateType.SHOWING),
    }


def children(node):
    kids = [node.get_child_at_index(k) for k in range(node.get_child_count())]
    found = [k for k in kids if k is not None]
    return found, len(kids) - len(found)


def counted(n, one, many):
    return f"{n} {one}" if n == 1 else f"{n} {many}"


def find_focus(Atspi, pending, req):
    while pending:
        if time.monotonic() > req["deadline"]:
            raise Failure("timeout", "the walk stopped before the end of the window's accessible tree, and looking past it for the node that has the keyboard didn't finish before the step's deadline")
        node = pending.pop()
        try:
            states = node.get_state_set()
            if states.contains(Atspi.StateType.FOCUSED):
                return node_entry(Atspi, node, states)
            kids, missing = children(node)
            if missing:
                raise Failure("query_error", f"{counted(missing, 'child', 'children')} of a node past where the walk stopped couldn't be read, so which node has the keyboard can't be told")
            pending.extend(reversed(kids))
        except Exception as e:
            raise Failure("query_error", f"couldn't read a node of the window's accessible tree past where the walk stopped, so which node has the keyboard can't be told: {e}")
    return None


OPS = {
    "ping": op_ping,
    "keys": op_keys,
    "type": op_type,
    "audio": op_audio,
    "clipboard_get": op_clipboard_get,
    "clipboard_set": op_clipboard_set,
    "window": op_window,
    "text": op_text,
}


def main():
    send({"id": 0, "ok": True, "result": {"ready": True, "pid": os.getpid()}})
    while True:
        line = stdin.readline()
        if not line:
            return
        try:
            req = json.loads(line)
        except ValueError as e:
            send({"id": -1, "ok": False, "cause": "invalid_request", "error": "the helper got a line that isn't JSON: %s" % e})
            continue
        rid = req.get("id", -1)
        req["deadline"] = time.monotonic() + req.get("deadline_ms", 10000) / 1000.0
        fn = OPS.get(req.get("op"))
        try:
            if fn is None:
                raise Failure("invalid_request", "the helper has no operation %r" % req.get("op"))
            if fn is not op_audio:
                round_trip()
            send({"id": rid, "ok": True, "result": fn(req)})
        except Failure as f:
            send({"id": rid, "ok": False, "cause": f.cause, "error": f.message})
        except Exception as e:
            send({"id": rid, "ok": False, "cause": "driver_failed", "error": "%s: %s" % (type(e).__name__, e)})


main()
