package code

// pythonRunnerSource is the Python program RunPython runs with
// "python3 -I -c". It reads a JSON envelope from stdin:
//
//	{"code": "...", "mode": "runOnceForAllItems"|"runOnceForEachItem",
//	 "items": [{"json": {...}, "binary": {...}}],
//	 "maxMemoryBytes": N, "cpuSeconds": N}
//
// The user code is never interpolated into this source: it is parsed with
// ast.parse, its statements become the body of a function (so a top-level
// return works, as in n8n), and that function is compiled and called.
//
// Before running user code the runner moves its stdout to a private file
// descriptor and points fd 1 at stderr, so print() and anything else the
// code writes goes to stderr. The single JSON reply on the private
// descriptor is {"ok": true, "result": ...} (all items) or
// {"ok": true, "results": [...]} (each item), or {"ok": false, "error":
// "...", "traceback": "..."}.
const pythonRunnerSource = `
import ast, datetime, json, linecache, os, re, sys, traceback

_USER_FILE = "<code>"

envelope = json.loads(sys.stdin.buffer.read() or b"{}")

if sys.platform.startswith("linux"):
    try:
        import resource
        mem = int(envelope.get("maxMemoryBytes") or 0)
        if mem > 0:
            resource.setrlimit(resource.RLIMIT_AS, (mem, mem))
        cpu = int(envelope.get("cpuSeconds") or 0)
        if cpu > 0:
            resource.setrlimit(resource.RLIMIT_CPU, (cpu, cpu + 1))
    except Exception as exc:
        sys.stderr.write("m9m: could not set resource limits: %s\n" % exc)

_reply_fd = os.dup(1)
os.dup2(2, 1)
sys.stdout = sys.stderr


def _reply(obj):
    data = json.dumps(obj, allow_nan=False, default=_json_default).encode("utf-8")
    view = memoryview(data)
    while view:
        n = os.write(_reply_fd, view)
        view = view[n:]


def _json_default(value):
    if isinstance(value, (datetime.datetime, datetime.date, datetime.time)):
        return value.isoformat()
    if isinstance(value, (set, frozenset, tuple)):
        return list(value)
    raise TypeError("Object of type %s is not JSON serializable" % type(value).__name__)


class N8nDict(dict):
    """A dict whose keys can also be read and written as attributes, like the
    JsProxy objects n8n's Python Code node exposes (item.json.name)."""

    __slots__ = ()

    def __getattr__(self, key):
        try:
            return self[key]
        except KeyError:
            raise AttributeError("'%s' has no attribute or key '%s'" % (type(self).__name__, key)) from None

    def __setattr__(self, key, value):
        self[key] = value

    def __delattr__(self, key):
        try:
            del self[key]
        except KeyError:
            raise AttributeError(key) from None

    def to_py(self):
        return _to_plain(self)


def _wrap(value):
    if isinstance(value, dict):
        return N8nDict((k, _wrap(v)) for k, v in value.items())
    if isinstance(value, list):
        return [_wrap(v) for v in value]
    return value


def _to_plain(value):
    if isinstance(value, dict):
        return {k: _to_plain(v) for k, v in value.items()}
    if isinstance(value, (list, tuple)):
        return [_to_plain(v) for v in value]
    return value


class _Input:
    def __init__(self, items):
        self._items = items
        self._current = None
        self._has_current = False

    def all(self):
        return self._items

    def first(self):
        return self._items[0] if self._items else None

    def last(self):
        return self._items[-1] if self._items else None

    @property
    def item(self):
        if not self._has_current:
            raise RuntimeError("_input.item is only available in 'Run Once for Each Item' mode; use _input.all() or _input.first()")
        return self._current


_DOLLAR = re.compile(r"\$(input|json|items|item|now|today)\b")


def _compile_user(code):
    try:
        tree = ast.parse(code, _USER_FILE)
    except SyntaxError:
        # n8n's JavaScript names ($input, $json) are not valid Python; accept
        # them by mapping to the underscore form, only when the code does not
        # otherwise parse.
        alt = _DOLLAR.sub(r"_\1", code)
        if alt == code:
            raise
        tree = ast.parse(alt, _USER_FILE)
        code = alt
    linecache.cache[_USER_FILE] = (len(code), None, code.splitlines(True), _USER_FILE)
    template = ast.parse("def __m9m_code__():\n    pass\n", _USER_FILE)
    fn = template.body[0]
    fn.body = tree.body or [ast.Pass()]
    ast.fix_missing_locations(template)
    return compile(template, _USER_FILE, "exec")


def _user_traceback(exc):
    tb = traceback.TracebackException.from_exception(exc)
    # Drop the runner's own frames (and ast/compile frames for syntax
    # errors): the traceback starts at the first frame of the user code.
    frames = list(tb.stack)
    while frames and frames[0].filename != _USER_FILE:
        frames.pop(0)
    tb.stack = traceback.StackSummary.from_list(frames)
    return "".join(tb.format())


def main():
    mode = envelope.get("mode") or "runOnceForAllItems"
    items = _wrap(envelope.get("items") or [])
    for it in items:
        it.setdefault("json", N8nDict())
    inp = _Input(items)
    now = datetime.datetime.now().astimezone()
    scope = {
        "__name__": "__m9m_code__",
        "__builtins__": __builtins__,
        "_input": inp,
        "_now": now,
        "_today": now.replace(hour=0, minute=0, second=0, microsecond=0),
    }

    try:
        exec(_compile_user(envelope.get("code") or ""), scope)
    except BaseException as exc:
        _reply({"ok": False, "error": "%s: %s" % (type(exc).__name__, exc), "traceback": _user_traceback(exc)})
        return
    fn = scope["__m9m_code__"]

    if mode == "runOnceForEachItem":
        results = []
        for index, it in enumerate(items):
            inp._current = it
            inp._has_current = True
            scope["_json"] = it["json"]
            scope["_item"] = it
            scope["item"] = it
            try:
                results.append(_to_plain(fn()))
            except BaseException as exc:
                _reply({"ok": False, "item": index, "error": "%s: %s" % (type(exc).__name__, exc), "traceback": _user_traceback(exc)})
                return
        payload = {"ok": True, "results": results}
    else:
        scope["_items"] = items
        scope["items"] = items
        try:
            payload = {"ok": True, "result": _to_plain(fn())}
        except BaseException as exc:
            _reply({"ok": False, "error": "%s: %s" % (type(exc).__name__, exc), "traceback": _user_traceback(exc)})
            return

    try:
        _reply(payload)
    except (TypeError, ValueError) as exc:
        _reply({"ok": False, "error": "Code returned a value that is not JSON-serialisable: %s" % exc})


main()
`
