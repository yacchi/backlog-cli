// Deno persistent sandbox worker — runs Pyodide (Python on WASM) in a restricted environment.
// Communicates with Node.js parent via HTTP on 127.0.0.1:<random-port>.
//
// Multi-tenant isolation model: each request runs on its OWN fresh Pyodide instance
// that is discarded afterward. A shared warm interpreter cannot be cleaned reliably
// between requests — Python state (sys.modules, monkeypatched builtins/stdlib) and
// MEMFS files written to arbitrary paths leak across requests, letting one tenant
// poison or exfiltrate another's data.
//
// A naive fresh loadPyodide() costs ~700ms (WASM instantiate + stdlib init), which
// would be far too slow per request. Instead we build a memory snapshot ONCE at boot
// (after applying the pure-Python sandbox setup) and restore each per-request instance
// from it in ~55ms. The snapshot cannot capture JS references, so the backlog() bridge
// (which holds a JS function) is wired up AFTER restore, not baked into the snapshot.
//
// backlog() is an ordinary synchronous Python function: it blocks on the async JS
// bridge via pyodide.ffi.run_sync (WebAssembly JSPI), bound after restore.
//
// Concurrency: instances share no mutable state, so requests run concurrently, bounded
// by a semaphore (each in-flight instance costs memory). The single JS thread means no
// CPU parallelism, but concurrent requests overlap their backlog() I/O waits. The
// callback URL is captured per-instance (a closure), never a shared global, so
// concurrent requests cannot cross-talk.

import { loadPyodide } from "npm:pyodide";

const startupMs = performance.now();

if (typeof WebAssembly.Suspending !== "function") {
    console.error("Sandbox worker requires WebAssembly JSPI (WebAssembly.Suspending is not available)");
    Deno.exit(1);
}

// Max concurrent in-flight instances. Defaults to the CPU count (capped for memory);
// overridable via the first CLI arg. Reading argv/navigator needs no Deno permission.
const CONCURRENCY = Math.max(
    1,
    Math.min(Number(Deno.args[0]) || navigator.hardwareConcurrency || 4, 8),
);

// Snapshot-safe setup: PURE PYTHON ONLY (no JS references). Applied once before the
// snapshot is taken, so every restored instance starts with the sandbox in place.
const SETUP_CORE = `
import sys

# Blocked modules — only things genuinely dangerous inside Pyodide/WASM.
# Most I/O and network modules (os, socket, http, urllib.request, etc.) are
# already non-functional in WASM. We keep a minimal deny-list for defense-in-depth:
# process spawning, FFI, arbitrary code execution via deserialization, and
# package-management escape hatches.
_BLOCKED_TOP = frozenset({
    'subprocess', 'ctypes', 'pickle',
    'code', 'codeop', 'compileall', 'py_compile',
    'ensurepip', 'venv', 'pip', 'setuptools',
})

# Remove any pre-imported dangerous modules from sys.modules
for m in list(sys.modules.keys()):
    if m.split('.')[0] in _BLOCKED_TOP:
        del sys.modules[m]

# Install import hook (PEP 451 find_spec)
from importlib.abc import MetaPathFinder
from importlib.machinery import ModuleSpec

class _SandboxFinder(MetaPathFinder):
    def find_spec(self, name, path, target=None):
        top = name.split('.')[0]
        if top.startswith('_') and top != '_backlog_bridge':
            return None
        if top in _BLOCKED_TOP:
            return ModuleSpec(name, _BlockLoader())
        return None

class _BlockLoader:
    def create_module(self, spec):
        return None
    def exec_module(self, mod):
        raise ImportError(f"'{mod.__name__}' is blocked in sandbox")

sys.meta_path.insert(0, _SandboxFinder())

# Override dangerous builtins.
# NOTE: open()/io.open are intentionally NOT blocked. Python file I/O in Pyodide
# targets the in-memory MEMFS, which is isolated from the host filesystem (the host
# FS is protected by the worker running with net-only Deno permissions). This lets
# scripts use temp files for write/read/analyze workflows. Files written to MEMFS
# do not leak across requests because each request runs on a fresh Pyodide instance.
import builtins
def _blocked_input(*a, **kw):
    raise PermissionError("input() is blocked in sandbox")
def _blocked_breakpoint(*a, **kw):
    raise PermissionError("breakpoint() is blocked in sandbox")

builtins.input = _blocked_input
builtins.breakpoint = _blocked_breakpoint

import io
import json as _json

def _format_result(val):
    if val is None:
        return "None"
    try:
        return _json.dumps(val, ensure_ascii=False, default=str, indent=2)
    except (TypeError, ValueError):
        return str(val)

# stdout capture buffer
class _CaptureIO(io.StringIO):
    pass

_capture_buf = _CaptureIO()

# Strip await from await backlog(...) in old scripts (AST: strings/comments untouched).
import ast as _ast


class _StripBacklogAwait(_ast.NodeTransformer):
    changed = False

    def visit_Await(self, node):
        self.generic_visit(node)
        call = node.value
        if isinstance(call, _ast.Call) and isinstance(call.func, _ast.Name) and call.func.id == 'backlog':
            self.changed = True
            return call
        return node


def _strip_backlog_await(src):
    stripper = _StripBacklogAwait()
    tree = stripper.visit(_ast.parse(src, filename='<exec>'))
    return _ast.unparse(tree) if stripper.changed else src
`;

// Bridge init: imports the JS-backed _backlog_bridge module. Run AFTER snapshot
// restore (it holds a JS function reference, which a snapshot cannot serialize).
const BRIDGE_INIT = `
from _backlog_bridge import call as _bl_call
from pyodide.ffi import can_run_sync as _can_run_sync, run_sync as _run_sync

def backlog(args):
    """Execute a backlog CLI command and return the result as native Python types."""
    if not _can_run_sync():
        raise RuntimeError("backlog() cannot run here: synchronous calls are unavailable in this context")
    raw = _run_sync(_bl_call(args))
    if hasattr(raw, 'to_py'):
        raw = raw.to_py()
    text = str(raw)
    try:
        data = _json.loads(text)
    except (ValueError, TypeError):
        return text
    if isinstance(data, dict) and 'error' in data and len(data) == 1:
        raise RuntimeError(data['error'])
    return data
`;

// Time the WebAssembly compile/instantiate calls made while loadPyodide() runs, so the
// "load" phase can be split into: before the first wasm call (reading Pyodide's files
// out of the binary, JS init), inside wasm calls (compile + instantiate), and after the
// last one (stdlib/interpreter init). Measurement only: arguments and results pass
// through untouched, and the originals are put back before any script can run.
function profileWasmCalls() {
    const W = globalThis.WebAssembly;
    const names = ["compile", "compileStreaming", "instantiate", "instantiateStreaming"];
    const originals = new Map();
    const calls = [];
    for (const name of names) {
        const fn = W[name];
        if (typeof fn !== "function") continue;
        originals.set(name, fn);
        W[name] = function (...args) {
            const call = { start: performance.now(), end: undefined };
            calls.push(call);
            const done = () => { call.end = performance.now(); };
            const result = fn.apply(W, args);
            Promise.resolve(result).then(done, done);
            return result;
        };
    }
    return {
        restore() {
            for (const [name, fn] of originals) W[name] = fn;
        },
        split(loadStart, loadEnd) {
            const finished = calls.filter((c) => c.end !== undefined);
            if (finished.length === 0) return {};
            const firstStart = Math.min(...finished.map((c) => c.start));
            const lastEnd = Math.max(...finished.map((c) => c.end));
            return {
                load_pre_wasm: Math.round(firstStart - loadStart),
                load_wasm: Math.round(lastEnd - firstStart),
                load_post_wasm: Math.round(loadEnd - lastEnd),
                load_wasm_calls: finished.length,
            };
        },
    };
}

// Build the snapshot once at boot. _makeSnapshot must be passed to loadPyodide for
// makeMemorySnapshot() to be allowed.
const { snapshot, bootMs } = await (async () => {
    const wasmProfile = profileWasmCalls();
    const t0 = performance.now();
    let boot;
    try {
        boot = await loadPyodide({ _makeSnapshot: true });
    } finally {
        wasmProfile.restore();
    }
    const t1 = performance.now();
    await boot.runPythonAsync(SETUP_CORE);
    const t2 = performance.now();
    const snapshot = boot.makeMemorySnapshot();
    const t3 = performance.now();
    return {
        snapshot,
        bootMs: {
            startup: Math.round(startupMs),
            load: Math.round(t1 - t0),
            ...wasmProfile.split(t0, t1),
            setup: Math.round(t2 - t1),
            snapshot: Math.round(t3 - t2),
        },
    };
})();

// Restore a fresh, isolated instance from the snapshot and wire its backlog() bridge
// to THIS request's callback URL (captured in the closure — never a shared global).
function ensureParentDir(fs, path) {
    const parts = path.split("/").filter(Boolean);
    parts.pop();
    let cur = "";
    for (const part of parts) {
        cur += "/" + part;
        try { fs.mkdir(cur); } catch { /* exists */ }
    }
}

// Every instance is restored from the same memory snapshot, so Python's random module
// would start from the same state on every request. Reseed it per instance. The seed
// comes from the Node parent (fresh per request, and still unique after a Lambda
// SnapStart restore duplicates this worker's own state); fall back to local entropy.
const SEED_PATTERN = /^[0-9a-f]{64}$/;

function seedOrLocal(seed) {
    if (typeof seed === "string" && SEED_PATTERN.test(seed)) return seed;
    const bytes = crypto.getRandomValues(new Uint8Array(32));
    return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

async function createInstance(callbackUrl, seed) {
    const py = await loadPyodide({ _loadSnapshot: snapshot });
    // seedOrLocal() returns 64 hex chars only, so the interpolation cannot inject code.
    await py.runPythonAsync(
        `import random as _bl_random\n_bl_random.seed(int("${seedOrLocal(seed)}", 16))\ndel _bl_random`,
    );
    py.registerJsModule("_backlog_bridge", {
        call: async (args) => {
            const res = await fetch(callbackUrl, {
                method: "POST",
                headers: { "Content-Type": "application/json" },
                body: JSON.stringify({ args }),
            });
            const text = await res.text();
            try {
                const data = JSON.parse(text);
                if (data && data.__backlog_files) {
                    for (const f of data.__backlog_files) {
                        ensureParentDir(py.FS, f.path);
                        const raw = atob(f.data);
                        const bytes = new Uint8Array(raw.length);
                        for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
                        py.FS.writeFile(f.path, bytes);
                    }
                    return JSON.stringify(data.__backlog_output);
                }
            } catch { /* not an envelope, return raw text */ }
            return text;
        },
    });
    await py.runPythonAsync(BRIDGE_INIT);
    return py;
}

// Simple async semaphore to bound concurrent in-flight instances (memory).
class Semaphore {
    constructor(max) {
        this.max = max;
        this.cur = 0;
        this.waiters = [];
    }
    async acquire() {
        if (this.cur >= this.max) {
            await new Promise((resolve) => this.waiters.push(resolve));
        }
        this.cur++;
    }
    release() {
        this.cur--;
        const next = this.waiters.shift();
        if (next) next();
    }
}

const sem = new Semaphore(CONCURRENCY);

// HTTP server for IPC with Node.js
const server = Deno.serve({ hostname: "127.0.0.1", port: 0 }, async (req) => {
    if (req.method !== "POST") {
        return new Response("POST only", { status: 405 });
    }

    const body = await req.json();
    const script = body.script || "";
    const callbackUrl = body.callbackUrl || "";

    if (!callbackUrl) {
        return new Response(
            JSON.stringify({ ok: false, error: "Missing callbackUrl", category: "runtime_error" }),
            { status: 400, headers: { "content-type": "application/json" } },
        );
    }

    await sem.acquire();
    try {
        const py = await createInstance(callbackUrl, body.seed);
        return await executeScript(py, script);
        // Instance goes out of scope here; GC reclaims its WASM memory. It must
        // never serve another request.
    } catch (err) {
        return new Response(
            JSON.stringify({ ok: false, error: `Sandbox error: ${err.message}`, category: "runtime_error" }),
            { status: 500, headers: { "content-type": "application/json" } },
        );
    } finally {
        sem.release();
    }
});

// Remove `await` from `await backlog(...)` via the Python AST pass. The script is
// passed as a call argument, never spliced into Python source. A SyntaxError from
// ast.parse surfaces as a PythonError and is categorized by executeScript's catch.
function prepareScript(pyodide, script) {
    const strip = pyodide.globals.get("_strip_backlog_await");
    try {
        return strip(script);
    } finally {
        strip.destroy();
    }
}

async function executeScript(pyodide, script) {
    try {
        // Fresh instance per request — no cross-request cleanup needed. Just point
        // stdout at the capture buffer for this run.
        await pyodide.runPythonAsync(`import sys as _sys\n_sys.stdout = _capture_buf`);
        const result = await pyodide.runPythonAsync(prepareScript(pyodide, script));
        const captured = await pyodide.runPythonAsync(`
_sys.stdout = _sys.__stdout__
_capture_buf.getvalue()
`);
        const printed = String(captured ?? "").trimEnd();
        if (captured?.destroy) captured.destroy();

        let output;
        if (printed) {
            output = printed;
        } else if (result != null && result !== undefined) {
            pyodide.globals.set("__last__", result);
            const formatted = await pyodide.runPythonAsync("_format_result(__last__)");
            output = String(formatted ?? "");
            if (formatted?.destroy) formatted.destroy();
        } else {
            output = "None";
        }
        if (result?.destroy) result.destroy();

        return new Response(
            JSON.stringify({ ok: true, result: output }),
            { headers: { "content-type": "application/json" } },
        );
    } catch (e) {
        const fullError = String(e);
        const errorLines = fullError.split("\n").filter((l) => l.trim());
        const lastLine = errorLines.pop() || fullError;
        const category = lastLine.startsWith("ImportError") ? "import_error"
            : lastLine.startsWith("PermissionError") ? "permission_error"
            : lastLine.startsWith("SyntaxError") ? "syntax_error"
            : "runtime_error";
        return new Response(
            JSON.stringify({ ok: false, error: lastLine, category }),
            { status: 400, headers: { "content-type": "application/json" } },
        );
    }
}

// Report port to parent
console.log(JSON.stringify({ port: server.addr.port, boot_ms: bootMs }));
