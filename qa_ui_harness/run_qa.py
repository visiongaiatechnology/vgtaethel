#!/usr/bin/env python3
"""AETHEL mock-backend multi-viewport UI QA harness (P12 / task-14).

Serves a temporary copy of go-aethel/frontend through Python's http.server, injects a
deterministic in-page mock backend (qa_mock.js) plus a scenario driver (qa_driver.js)
into the *copy* of index.html only, and runs real headless Chrome at exactly
1440x900 / 1024x768 / 390x844 via the DevTools protocol (Emulation + Page.captureScreenshot).

The DevTools client is a small, self-contained WebSocket implementation on the Python
standard library: no selenium/playwright dependency, and the chrome process is started
and stopped by this script only (by handle, AGENTS.md rule 1).

WebGL-failure mode (task-28): `--probe-webgl` measures which Chrome switch actually
makes canvas.getContext('webgl2'|'webgl') return null; `--disable-webgl` relaunches the
whole matrix with the measured switch so the app's Cesium/WebGL2 failure path runs for
real, and `--expect fallback` makes the driver hard-assert the visible 2D fallback
(canvas painted, banner + reason text, no uncaught exceptions) instead of accepting
either the 3D canvas or the fallback.

Repository files are never modified except the evidence this script writes:
  go-aethel/docs/evidence/qa/*.png and QA_HARNESS_RESULT.json (or <run-label>/...)
  go-aethel/docs/evidence/qa/raw/*.json (or <run-label>/raw/*.json)
  go-aethel/docs/evidence/qa/QA_WEBGL_PROBE.json (--probe-webgl)
"""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import re
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import traceback
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import unquote, urlparse

HARNESS_DIR = Path(__file__).resolve().parent
REPO_ROOT = HARNESS_DIR.parent
AETHEL_DIR = REPO_ROOT / "go-aethel"
FRONTEND_DIR = AETHEL_DIR / "frontend"
EVIDENCE_DIR = AETHEL_DIR / "docs" / "evidence" / "qa"

CHROME_CANDIDATES = [
    os.environ.get("CHROME_PATH", ""),
    r"C:\Program Files\Google\Chrome\Application\chrome.exe",
    r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
]

VIEWPORTS = {
    "desktop": {"width": 1440, "height": 900, "mobile": False},
    "tablet": {"width": 1024, "height": 768, "mobile": False},
    "mobile": {"width": 390, "height": 844, "mobile": True},
}

SCENARIOS = [
    "dashboard",
    "gw",
    "space-partial",
    "space-unavailable",
    "shadow",
    "plan-approve",
    "plan-reject",
]

# ------------------------------------------------------------------ webgl-off ---
# The original defect: Cesium 1.122 needs WebGL2; when Chrome/WebView2 refuses the
# context the 3D view must hand over to the visible 2D fallback. To test that path
# for real the browser -- not a JS stub -- must refuse the context.
#
# Which switch actually does that is measured, never assumed. `--probe-webgl`
# launches Chrome with each candidate set and reads back canvas.getContext('webgl2')
# / ('webgl'). See docs/evidence/qa/WEBGL_FALLBACK_REPORT.md for the measured table
# of Chrome 158.0.8127.37 in this checkout.
WEBGL_PROBE_FLAG_SETS = [
    ("baseline", []),
    ("--disable-webgl", ["--disable-webgl"]),
    ("--disable-3d-apis", ["--disable-3d-apis"]),
    ("--disable-webgl --disable-3d-apis", ["--disable-webgl", "--disable-3d-apis"]),
]

# The flag set used by `--disable-webgl` for the app runs. Measured to make both
# webgl2 and webgl return null while leaving the 2D canvas path untouched; the
# 2D fallback itself renders with getContext('2d').
WEBGL_DISABLE_FLAGS = ["--disable-webgl"]

WEBGL_PROBE_EXPRESSION = """
(function () {
  var probe = { webgl2: null, webgl: null, experimental: null, errors: {} };
  function freshCanvas() { return document.createElement('canvas'); }
  try { probe.webgl2 = Boolean(freshCanvas().getContext('webgl2')); }
  catch (error) { probe.errors.webgl2 = String((error && error.message) || error); }
  try { probe.webgl = Boolean(freshCanvas().getContext('webgl')); }
  catch (error) { probe.errors.webgl = String((error && error.message) || error); }
  try { probe.experimental = Boolean(freshCanvas().getContext('experimental-webgl')); }
  catch (error) { probe.errors.experimental = String((error && error.message) || error); }
  probe.userAgent = String(navigator.userAgent || '');
  return probe;
})()
"""

# 1x1 transparent PNG used for every <img> request the page makes to /v1/*.
TINY_PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
)


def find_chrome() -> str:
    for candidate in CHROME_CANDIDATES:
        if candidate and Path(candidate).is_file():
            return candidate
    raise SystemExit("Chrome not found; set CHROME_PATH")


class QAServerHandler(SimpleHTTPRequestHandler):
    """Static file server; any /v1/* request that reaches the server is an <img>."""

    misses: list[str] = []

    def do_GET(self):  # noqa: N802 (http.server API)
        if self.path == "/favicon.ico":
            self.send_response(204)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        if self.path.startswith("/v1/") or self.path.startswith("/browser/"):
            self.send_response(200)
            self.send_header("Content-Type", "image/png")
            self.send_header("Content-Length", str(len(TINY_PNG)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(TINY_PNG)
            return
        requested = unquote(urlparse(self.path).path).lstrip("/")
        if requested:
            target = Path(self.directory) / requested
            if not target.exists():
                type(self).misses.append(self.path)
        super().do_GET()

    def log_message(self, *args):  # silence per-request logging
        return


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def sanitize_run_label(raw: str) -> str:
    """Allow nested labels such as `perf/normal`, but never escape docs/evidence/qa."""
    parts = []
    for part in raw.strip().replace("\\", "/").split("/"):
        clean = re.sub(r"[^A-Za-z0-9_.-]+", "-", part).strip("-.")
        if not clean or clean == "..":
            continue
        parts.append(clean)
    return "/".join(parts)


def build_workdir(work_root: Path) -> Path:
    """Copy the shipped frontend and inject the mock + driver into the copy only."""
    frontend_copy = work_root / "frontend"
    shutil.copytree(FRONTEND_DIR, frontend_copy)
    shutil.copy2(HARNESS_DIR / "qa_mock.js", frontend_copy / "qa_mock.js")
    shutil.copy2(HARNESS_DIR / "qa_driver.js", frontend_copy / "qa_driver.js")
    index_path = frontend_copy / "index.html"
    html = index_path.read_text(encoding="utf-8")
    head_marker = "<head>"
    # The cache-buster is bumped by other workstreams; match it instead of pinning a number.
    app_matches = re.findall(r"<script type='module' src='app\.js\?v=\d+'></script>", html)
    if html.count(head_marker) != 1 or len(app_matches) != 1:
        raise SystemExit("index.html markers changed; cannot inject the harness safely")
    app_marker = app_matches[0]
    html = html.replace(head_marker, head_marker + "\n    <script src=\"qa_mock.js\"></script>", 1)
    html = html.replace(
        app_marker,
        app_marker + "\n    <script type='module' src='qa_driver.js'></script>",
        1,
    )
    index_path.write_text(html, encoding="utf-8")
    return frontend_copy


def start_server(directory: Path) -> tuple[ThreadingHTTPServer, str]:
    port = free_port()
    handler = lambda *args, **kwargs: QAServerHandler(  # noqa: E731
        *args, directory=str(directory), **kwargs
    )
    server = ThreadingHTTPServer(("127.0.0.1", port), handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server, f"http://127.0.0.1:{port}"


# --------------------------------------------------------------------------- ws ---
class WebSocketClient:
    """Minimal RFC6455 client (text frames only) for the Chrome DevTools protocol."""

    def __init__(self, host: str, port: int, path: str):
        self.sock = socket.create_connection((host, port), timeout=60)
        self.sock.settimeout(60)
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        request = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host}:{port}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n\r\n"
        )
        self.sock.sendall(request.encode("ascii"))
        response = b""
        while b"\r\n\r\n" not in response:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise ConnectionError("devtools websocket handshake closed")
            response += chunk
        status_line = response.split(b"\r\n", 1)[0]
        if b"101" not in status_line:
            raise ConnectionError(f"devtools websocket handshake failed: {status_line!r}")
        self._buffer = response.split(b"\r\n\r\n", 1)[1]

    def _read_exact(self, count: int) -> bytes:
        data = b""
        if self._buffer:
            take = self._buffer[:count]
            self._buffer = self._buffer[len(take):]
            data = take
        while len(data) < count:
            chunk = self.sock.recv(min(262144, count - len(data)))
            if not chunk:
                raise ConnectionError("devtools websocket closed")
            data += chunk
        return data

    def _recv_frame(self) -> tuple[bool, int, bytes]:
        first, second = self._read_exact(2)
        fin = bool(first & 0x80)
        opcode = first & 0x0F
        masked = bool(second & 0x80)
        length = second & 0x7F
        if length == 126:
            length = struct.unpack("!H", self._read_exact(2))[0]
        elif length == 127:
            length = struct.unpack("!Q", self._read_exact(8))[0]
        mask = self._read_exact(4) if masked else b""
        payload = self._read_exact(length) if length else b""
        if masked and payload:
            payload = bytes(payload[i] ^ mask[i % 4] for i in range(len(payload)))
        return fin, opcode, payload

    def send_text(self, message: str) -> None:
        payload = message.encode("utf-8")
        header = bytearray([0x81])
        length = len(payload)
        if length < 126:
            header.append(0x80 | length)
        elif length < 65536:
            header.append(0x80 | 126)
            header += struct.pack("!H", length)
        else:
            header.append(0x80 | 127)
            header += struct.pack("!Q", length)
        mask = os.urandom(4)
        header += mask
        masked = bytes(payload[i] ^ mask[i % 4] for i in range(length))
        self.sock.sendall(bytes(header) + masked)

    def recv_text(self) -> str:
        fragments = []
        while True:
            fin, opcode, payload = self._recv_frame()
            if opcode == 0x8:
                raise ConnectionError("devtools websocket closed by peer")
            if opcode == 0x9:
                self.sock.sendall(bytes([0x8A, 0x80]) + os.urandom(4))
                continue
            if opcode == 0xA:
                continue
            fragments.append(payload)
            if fin:
                break
        return b"".join(fragments).decode("utf-8", "replace")

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass


class DevTools:
    """Thin CDP client: request/response plus buffered page events."""

    def __init__(self, websocket_url: str):
        match = re.match(r"ws://([^:/]+):(\d+)(/.*)", websocket_url)
        if not match:
            raise ValueError(f"unsupported devtools url: {websocket_url}")
        host, port, path = match.group(1), int(match.group(2)), match.group(3)
        self.ws = WebSocketClient(host, port, path)
        self._next_id = 0
        self.events: list[dict] = []

    def call(self, method: str, params: dict | None = None, timeout: float = 60.0) -> dict:
        self._next_id += 1
        message_id = self._next_id
        self.ws.send_text(json.dumps({"id": message_id, "method": method, "params": params or {}}))
        deadline = time.time() + timeout
        while time.time() < deadline:
            text = self.ws.recv_text()
            try:
                message = json.loads(text)
            except json.JSONDecodeError:
                continue
            if message.get("id") == message_id:
                if "error" in message:
                    raise RuntimeError(f"{method} failed: {message['error']}")
                return message.get("result", {})
            if "method" in message:
                self.events.append(message)
        raise TimeoutError(f"{method} timed out")

    def evaluate(self, expression: str, await_promise: bool = False, timeout: float = 60.0):
        result = self.call(
            "Runtime.evaluate",
            {
                "expression": expression,
                "returnByValue": True,
                "awaitPromise": await_promise,
                "userGesture": True,
            },
            timeout=timeout,
        )
        if "exceptionDetails" in result:
            description = result["exceptionDetails"].get("exception", {}).get("description") or result["exceptionDetails"].get("text")
            raise RuntimeError(f"page evaluation failed: {description}")
        return result.get("result", {}).get("value")

    def drain_events(self, duration: float = 0.35) -> None:
        deadline = time.time() + duration
        self.ws.sock.settimeout(0.1)
        try:
            while time.time() < deadline:
                try:
                    text = self.ws.recv_text()
                except (socket.timeout, TimeoutError):
                    continue
                except ConnectionError:
                    break
                try:
                    message = json.loads(text)
                except json.JSONDecodeError:
                    continue
                if "method" in message:
                    self.events.append(message)
        finally:
            try:
                self.ws.sock.settimeout(60)
            except OSError:
                pass

    def close(self) -> None:
        self.ws.close()


def collect_console(devtools: DevTools) -> dict:
    messages: list[dict] = []
    for event in devtools.events:
        method = event.get("method")
        params = event.get("params", {})
        if method == "Runtime.consoleAPICalled":
            kind = params.get("type", "log")
            parts = []
            for arg in params.get("args", []):
                if "value" in arg:
                    parts.append(str(arg["value"]))
                else:
                    parts.append(str(arg.get("description") or arg.get("type") or ""))
            messages.append({"type": kind, "text": " ".join(parts)[:1200]})
        elif method == "Runtime.exceptionThrown":
            details = params.get("exceptionDetails", {})
            description = details.get("exception", {}).get("description") or details.get("text") or "unknown exception"
            messages.append({"type": "exception", "text": str(description)[:1600]})
        elif method == "Log.entryAdded":
            entry = params.get("entry", {})
            messages.append({"type": "log-" + str(entry.get("level", "info")), "text": str(entry.get("text", ""))[:1600]})
    errors = [m for m in messages if m["type"] in ("error", "exception", "assert") or (m["type"] == "log-error")]
    return {"messages": messages[:150], "errors": errors[:60], "uncaught": [m for m in messages if m["type"] == "exception"]}


def start_chrome(
    chrome: str,
    profile_dir: Path,
    width: int,
    height: int,
    extra_flags: list[str] | None = None,
) -> tuple[subprocess.Popen, str]:
    port = free_port()
    args = [
        chrome,
        "--headless=new",
        "--no-sandbox",
        "--disable-gpu",
        "--disable-dev-shm-usage",
        "--no-first-run",
        "--no-default-browser-check",
        "--disable-extensions",
        "--disable-background-networking",
        "--disable-sync",
        "--mute-audio",
        # --mute-audio only mutes the audio stream; Web Speech/SAPI can still speak on the
        # host. A QA run must never make the operator's machine talk.
        "--disable-speech-api",
        "--autoplay-policy=user-gesture-required",
        "--hide-crash-restore-bubble",
        f"--remote-debugging-port={port}",
        f"--user-data-dir={profile_dir}",
        f"--window-size={width},{height}",
        "--force-device-scale-factor=1",
        *(extra_flags or []),
        "about:blank",
    ]
    process = subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
    deadline = time.time() + 25
    while time.time() < deadline:
        if process.poll() is not None:
            raise RuntimeError(f"chrome exited early: {process.stderr.read(4000).decode('utf-8', 'replace')}")
        try:
            import urllib.request

            with urllib.request.urlopen(f"http://127.0.0.1:{port}/json/list", timeout=1) as response:
                targets = json.load(response)
            for target in targets:
                if target.get("type") == "page" and target.get("webSocketDebuggerUrl"):
                    return process, target["webSocketDebuggerUrl"]
        except Exception:  # noqa: BLE001 - devtools endpoint not ready yet
            time.sleep(0.15)
    process.kill()
    raise RuntimeError("chrome devtools endpoint did not become ready")


def stop_process(process: subprocess.Popen) -> None:
    """Stop only the chrome process handle this harness started."""
    if process.poll() is None:
        try:
            process.terminate()
        except OSError:
            pass
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=10)


def probe_webgl(chrome: str, work_root: Path) -> dict:
    """Measure, for each candidate flag set, whether canvas.getContext returns a context.

    Chrome's GPU-process/SwiftShader state is what decides this; a JS stub would only
    test the stub. Every candidate gets its own browser profile and process handle.
    """
    records = []
    for name, flags in WEBGL_PROBE_FLAG_SETS:
        safe = re.sub(r"[^a-z0-9]+", "-", name.lower()).strip("-") or "baseline"
        profile = work_root / "profiles" / f"webgl-probe-{safe}"
        profile.mkdir(parents=True, exist_ok=True)
        record = {
            "name": name,
            "flags": list(flags),
            "webgl2": None,
            "webgl": None,
            "experimental": None,
            "errors": {},
            "user_agent": "",
            "harness_error": None,
        }
        process = None
        devtools = None
        try:
            process, websocket_url = start_chrome(chrome, profile, 800, 600, extra_flags=flags)
            devtools = DevTools(websocket_url)
            devtools.call("Runtime.enable")
            value = devtools.evaluate(WEBGL_PROBE_EXPRESSION, timeout=20)
            if isinstance(value, dict):
                record["webgl2"] = value.get("webgl2")
                record["webgl"] = value.get("webgl")
                record["experimental"] = value.get("experimental")
                record["errors"] = value.get("errors") or {}
                record["user_agent"] = value.get("userAgent") or ""
            devtools.call("Browser.close", timeout=5)
        except Exception as exc:  # noqa: BLE001 - one candidate failure must not stop the probe
            record["harness_error"] = f"{exc}"
        finally:
            if devtools is not None:
                devtools.close()
            if process is not None:
                stop_process(process)
            shutil.rmtree(profile, ignore_errors=True)
        records.append(record)
        print(
            f"    {name:38s} webgl2={record['webgl2']} webgl={record['webgl']} "
            f"experimental={record['experimental']} error={record['harness_error'] or record['errors'] or '-'}",
            flush=True,
        )
    return {
        "measured_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "chrome": chrome,
        "chrome_version": chrome_version(chrome),
        "candidates": records,
    }


def chrome_version(chrome: str) -> str:
    try:
        completed = subprocess.run(
            [chrome, "--version"], capture_output=True, text=True, timeout=20, check=False
        )
        return (completed.stdout or completed.stderr or "").strip()
    except Exception:  # noqa: BLE001 - version is evidence decoration only
        return ""


def run_case(
    chrome: str,
    base_url: str,
    scenario: str,
    viewport_name: str,
    work_root: Path,
    shots: bool,
    extra_query: str = "",
    expect: str = "",
    chrome_flags: list[str] | None = None,
    evidence_dir: Path = EVIDENCE_DIR,
) -> dict:
    viewport = VIEWPORTS[viewport_name]
    width, height = viewport["width"], viewport["height"]
    url = f"{base_url}/index.html?qa={scenario}&vp={viewport_name}"
    if expect:
        url += f"&qa_expect={expect}"
    if extra_query:
        url += "&" + extra_query
    case = {
        "scenario": scenario,
        "viewport": viewport_name,
        "width": width,
        "height": height,
        "url": url,
        "expect": expect or "either",
        "chrome_flags": list(chrome_flags or []),
        "screenshot": None,
        "globe_screenshot": None,
        "banner_screenshot": None,
        "cesium_screenshot": None,
        "result": None,
        "console": None,
        "harness_error": None,
    }
    profile = work_root / "profiles" / f"{scenario}-{viewport_name}"
    profile.mkdir(parents=True, exist_ok=True)
    process = None
    devtools = None
    try:
        process, websocket_url = start_chrome(chrome, profile, width, height, extra_flags=chrome_flags)
        devtools = DevTools(websocket_url)
        devtools.call("Page.enable")
        devtools.call("Runtime.enable")
        devtools.call("Log.enable")
        devtools.call(
            "Emulation.setDeviceMetricsOverride",
            {
                "width": width,
                "height": height,
                "deviceScaleFactor": 1,
                "mobile": bool(viewport["mobile"]),
                "screenWidth": width,
                "screenHeight": height,
            },
        )
        if viewport["mobile"]:
            devtools.call("Emulation.setTouchEmulationEnabled", {"enabled": True, "maxTouchPoints": 5})
        devtools.call("Page.navigate", {"url": url})

        deadline = time.time() + 120
        done = False
        while time.time() < deadline:
            time.sleep(0.25)
            try:
                done = devtools.evaluate(
                    "Boolean(window.__QA && window.__QA.result && document.body && document.body.dataset.qaDone === 'true')",
                    timeout=5,
                )
            except Exception:  # noqa: BLE001 - execution context replaced during navigation
                continue
            if done:
                break
        devtools.drain_events(0.4)
        console = collect_console(devtools)
        result = devtools.evaluate("window.__QA && window.__QA.result ? JSON.stringify(window.__QA.result) : null", timeout=20)
        inner = devtools.evaluate("JSON.stringify({w: innerWidth, h: innerHeight, dpr: devicePixelRatio, scrollW: document.documentElement.scrollWidth})", timeout=10)
        case["result"] = json.loads(result) if result else None
        case["inner"] = json.loads(inner) if inner else None
        case["console"] = console
        case["qa_done"] = done
        if shots:
            evidence_dir.mkdir(parents=True, exist_ok=True)
            screenshot = devtools.call(
                "Page.captureScreenshot",
                {"format": "png", "fromSurface": True, "captureBeyondViewport": False},
                timeout=60,
            )
            png_bytes = base64.b64decode(screenshot.get("data", ""))
            shot_path = evidence_dir / f"{scenario}_{width}x{height}.png"
            shot_path.write_bytes(png_bytes)
            case["screenshot"] = {
                "path": str(shot_path.relative_to(AETHEL_DIR)),
                "bytes": len(png_bytes),
                "sha256": hashlib.sha256(png_bytes).hexdigest(),
            }
            # The visible-globe evidence also gets its own cropped shots: the full page
            # proves the banner/canvas exist, the clips prove the globe surface is the
            # rendered 2D fallback and that its banner text is really on screen.
            globe = (case.get("result") or {}).get("globe") or {}

            def capture_clip(suffix: str, clip_rect: dict) -> dict | None:
                """Capture the viewport at clip_rect (CSS px); None when the rect is unusable."""
                try:
                    clip_width = int(clip_rect.get("width") or 0)
                    clip_height = int(clip_rect.get("height") or 0)
                    clip_x = max(0, int(clip_rect.get("x") or 0))
                    clip_y = max(0, int(clip_rect.get("y") or 0))
                    clip_width = min(clip_width, width - clip_x)
                    clip_height = min(clip_height, height - clip_y)
                    if clip_width < 40 or clip_height < 40:
                        return {"error": "clip too small", "clip": clip_rect}
                    captured = devtools.call(
                        "Page.captureScreenshot",
                        {
                            "format": "png",
                            "fromSurface": True,
                            "captureBeyondViewport": False,
                            "clip": {
                                "x": clip_x,
                                "y": clip_y,
                                "width": clip_width,
                                "height": clip_height,
                                "scale": 1,
                            },
                        },
                        timeout=60,
                    )
                    clipped_bytes = base64.b64decode(captured.get("data", ""))
                    clipped_path = evidence_dir / f"{scenario}_{width}x{height}_{suffix}.png"
                    clipped_path.write_bytes(clipped_bytes)
                    return {
                        "path": str(clipped_path.relative_to(AETHEL_DIR)),
                        "bytes": len(clipped_bytes),
                        "sha256": hashlib.sha256(clipped_bytes).hexdigest(),
                        "clip": {"x": clip_x, "y": clip_y, "width": clip_width, "height": clip_height},
                    }
                except Exception as clip_error:  # noqa: BLE001 - clip is extra evidence, keep the case
                    return {"error": f"{clip_error}"}

            globe_clip = capture_clip("globe", globe.get("rect") or {})
            if globe_clip:
                globe_clip["fallback_reason"] = globe.get("reason", "")
                case["globe_screenshot"] = globe_clip
            banner_clip = capture_clip("banner", globe.get("bannerRect") or {})
            if banner_clip:
                banner_clip["banner"] = globe.get("banner", "")
                case["banner_screenshot"] = banner_clip
            cesium_clip = capture_clip("cesium", globe.get("cesiumCanvasRect") or {})
            if cesium_clip:
                case["cesium_screenshot"] = cesium_clip
        devtools.evaluate("true")  # keep the protocol round-trip before closing
        devtools.call("Browser.close", timeout=5)
    except Exception as exc:  # noqa: BLE001 - report the case, keep the matrix running
        case["harness_error"] = f"{exc}"
        case["trace"] = traceback.format_exc()[-2500:]
    finally:
        if devtools is not None:
            devtools.close()
        if process is not None:
            stop_process(process)
        shutil.rmtree(profile, ignore_errors=True)
    return case


def frontend_snapshot() -> dict:
    digest = hashlib.sha256()
    files = 0
    for path in sorted(FRONTEND_DIR.rglob("*")):
        if not path.is_file():
            continue
        relative = path.relative_to(FRONTEND_DIR).as_posix()
        stat = path.stat()
        digest.update(f"{relative}:{stat.st_size}:{int(stat.st_mtime)}\n".encode("utf-8"))
        files += 1
    return {"files": files, "sha256": digest.hexdigest()}


def summarise(cases: list[dict]) -> dict:
    assertions = []
    defects = []
    for case in cases:
        result = case.get("result") or {}
        for item in result.get("assertions", []):
            assertions.append(
                {
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "name": item.get("name"),
                    "ok": bool(item.get("ok")),
                    "detail": item.get("detail", ""),
                }
            )
        overflow = result.get("overflow") or {}
        if overflow.get("page_horizontal_overflow", 0) > 1:
            defects.append(
                {
                    "kind": "horizontal-overflow",
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "detail": overflow,
                }
            )
        for clip in overflow.get("clipped", []):
            defects.append(
                {
                    "kind": "clipping",
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "detail": clip,
                }
            )
        for outside in overflow.get("outside_viewport_right", []):
            defects.append(
                {
                    "kind": "outside-viewport-right",
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "detail": outside,
                }
            )
        if not result:
            defects.append(
                {
                    "kind": "no-qa-result",
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "detail": case.get("harness_error") or "driver did not report",
                }
            )
    passed = sum(1 for a in assertions if a["ok"])
    failed = [a for a in assertions if not a["ok"]]
    console_errors = []
    for case in cases:
        for entry in ((case.get("console") or {}).get("errors") or []):
            console_errors.append(
                {"scenario": case["scenario"], "viewport": case["viewport"], "type": entry.get("type"), "text": entry.get("text")}
            )
    globe_rows = []
    fps_rows = []
    boot_rows = []
    webgl_rows = []
    for case in cases:
        result = case.get("result") or {}
        globe = result.get("globe") or {}
        if globe:
            globe_rows.append(
                {
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "expect": result.get("expect", case.get("expect")),
                    "host": globe.get("hostSelector"),
                    "mounted": globe.get("mounted"),
                    "visible": globe.get("visible"),
                    "rect": globe.get("rect"),
                    "banner": globe.get("banner"),
                    "reason": globe.get("reason"),
                    "can_draw": (globe.get("canvas") or {}).get("paint"),
                    "cesium_widget": globe.get("cesiumWidget"),
                    "occlusion": globe.get("occlusion"),
                    "banner_layout": globe.get("bannerLayout"),
                    "compact": globe.get("compact"),
                    "stacking_ancestors": globe.get("stackingAncestors"),
                    "screenshot": case.get("screenshot"),
                    "globe_screenshot": case.get("globe_screenshot"),
                    "banner_screenshot": case.get("banner_screenshot"),
                    "cesium_screenshot": case.get("cesium_screenshot"),
                }
            )
        boot = result.get("boot") or {}
        if boot:
            boot_rows.append(
                {
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "mode": "fallback" if result.get("expect") == "fallback" else (result.get("expect") or case.get("expect") or "either"),
                    "measured_from": boot.get("measured_from"),
                    "driver_start_ms": boot.get("driver_start_ms"),
                    "dom_content_loaded_ms": boot.get("dom_content_loaded_ms"),
                    "splash_ready_ms": boot.get("splash_ready_ms"),
                    "splash_gone_ms": boot.get("splash_gone_ms"),
                    "click_to_splash_gone_ms": boot.get("click_to_splash_gone_ms"),
                    "core_view_ms": boot.get("core_view_ms"),
                    "app_ready_ms": boot.get("app_ready_ms"),
                    "first_paint_ms": boot.get("first_paint_ms"),
                    "first_contentful_paint_ms": boot.get("first_contentful_paint_ms"),
                    "app_container_box_at_driver_start": boot.get("app_container_box_at_driver_start"),
                    "navigation": boot.get("navigation"),
                }
            )
        for view, value in (result.get("fps") or {}).items():
            fps_rows.append(
                {
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "view": view,
                    "fps": value.get("fps"),
                    "frames": value.get("frames"),
                    "span_seconds": value.get("spanSeconds"),
                    "duration_ms": value.get("durationMs"),
                    "mode": "fallback" if result.get("expect") == "fallback" else result.get("expect", "either"),
                }
            )
        webgl = result.get("webgl") or {}
        if webgl:
            webgl_rows.append(
                {
                    "scenario": case["scenario"],
                    "viewport": case["viewport"],
                    "webgl2": webgl.get("webgl2"),
                    "webgl": webgl.get("webgl"),
                }
            )
    return {
        "assertions_total": len(assertions),
        "assertions_passed": passed,
        "assertions_failed": len(failed),
        "failed_assertions": failed,
        "defects": defects,
        "console_errors": console_errors,
        "uncaught_exceptions": [
            entry for entry in console_errors if entry.get("type") == "exception"
        ],
        "globe": globe_rows,
        "boot": boot_rows,
        "fps": fps_rows,
        "webgl": webgl_rows,
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--only", default="", help="comma separated scenario names")
    parser.add_argument("--viewports", default="desktop,tablet,mobile")
    parser.add_argument("--no-shots", action="store_true")
    parser.add_argument("--keep-workdir", action="store_true")
    parser.add_argument("--extra-query", default="", help="appended to every case URL (defect probes)")
    parser.add_argument(
        "--disable-webgl",
        action="store_true",
        help="launch Chrome with the measured WebGL-off flag set so Cesium/WebGL2 init fails",
    )
    parser.add_argument(
        "--chrome-flag",
        action="append",
        default=[],
        help="additional raw Chrome flag (repeatable); use for measured flag experiments",
    )
    parser.add_argument(
        "--expect",
        default="",
        choices=["", "fallback", "either", "3d"],
        help="globe-mode expectation handed to the page driver as qa_expect",
    )
    parser.add_argument(
        "--run-label",
        default="",
        help="write screenshots/raw/result into docs/evidence/qa/<label>/ instead of the shared dir",
    )
    parser.add_argument(
        "--probe-webgl",
        action="store_true",
        help="measure canvas.getContext('webgl2'|'webgl') per candidate Chrome flag set and exit",
    )
    args = parser.parse_args()

    chrome = find_chrome()
    chrome_flags = list(WEBGL_DISABLE_FLAGS) if args.disable_webgl else []
    chrome_flags.extend(args.chrome_flag)
    work_root = Path(tempfile.mkdtemp(prefix="aethel-qa-", dir=os.environ.get("TEMP")))
    server = None
    try:
        if args.probe_webgl:
            print(f"[harness] measuring WebGL per Chrome flag set (chrome={chrome})", flush=True)
            probe = probe_webgl(chrome, work_root)
            EVIDENCE_DIR.mkdir(parents=True, exist_ok=True)
            probe_path = EVIDENCE_DIR / "QA_WEBGL_PROBE.json"
            probe_path.write_text(json.dumps(probe, indent=2, ensure_ascii=False), encoding="utf-8")
            print(f"[harness] webgl probe: {probe_path}", flush=True)
            return 0

        scenarios = [s for s in SCENARIOS if not args.only or s in {x.strip() for x in args.only.split(",")}]
        viewports = [v for v in VIEWPORTS if v in {x.strip() for x in args.viewports.split(",")}]
        if not scenarios or not viewports:
            raise SystemExit("nothing selected")

        label = sanitize_run_label(args.run_label)
        run_dir = EVIDENCE_DIR / label if label else EVIDENCE_DIR
        try:
            run_dir.resolve().relative_to(EVIDENCE_DIR.resolve())
        except ValueError:
            raise SystemExit(f"run label escapes the evidence dir: {args.run_label!r}")
        raw_dir = run_dir / "raw"
        run_dir.mkdir(parents=True, exist_ok=True)
        raw_dir.mkdir(parents=True, exist_ok=True)
        cases: list[dict] = []
        started = time.time()
        snapshot = frontend_snapshot()

        print(f"[harness] workdir: {work_root}", flush=True)
        print(
            f"[harness] run label={args.run_label or '-'} expect={args.expect or 'either'} "
            f"chrome_flags={chrome_flags or ['(baseline)']}",
            flush=True,
        )
        build_workdir(work_root)
        server, base_url = start_server(work_root / "frontend")
        print(f"[harness] serving {base_url}", flush=True)
        total = len(scenarios) * len(viewports)
        index = 0
        for scenario in scenarios:
            for viewport_name in viewports:
                index += 1
                viewport = VIEWPORTS[viewport_name]
                print(
                    f"[{index}/{total}] {scenario} @ {viewport_name} ({viewport['width']}x{viewport['height']})",
                    flush=True,
                )
                try:
                    QAServerHandler.misses.clear()
                    case = run_case(
                        chrome,
                        base_url,
                        scenario,
                        viewport_name,
                        work_root,
                        shots=not args.no_shots,
                        extra_query=args.extra_query,
                        expect=args.expect,
                        chrome_flags=chrome_flags,
                        evidence_dir=run_dir,
                    )
                    case["server_misses"] = list(QAServerHandler.misses)
                except Exception as exc:  # noqa: BLE001 - keep the matrix running
                    case = {
                        "scenario": scenario,
                        "viewport": viewport_name,
                        "harness_error": f"{exc}",
                        "trace": traceback.format_exc()[-2000:],
                    }
                cases.append(case)
                (raw_dir / f"{scenario}_{viewport_name}.json").write_text(
                    json.dumps(case, indent=2, ensure_ascii=False), encoding="utf-8"
                )
                result = case.get("result") or {}
                if result:
                    total_assertions = len(result.get("assertions", []))
                    ok_assertions = sum(1 for a in result.get("assertions", []) if a.get("ok"))
                    console = case.get("console") or {}
                    print(
                        f"    viewport {case.get('inner')} assertions {ok_assertions}/{total_assertions} "
                        f"page errors {len(result.get('errors', []))} "
                        f"console errors {len(console.get('errors', []))} "
                        f"webgl2={result.get('webgl', {}).get('webgl2')} "
                        f"app_ready={((result.get('boot') or {}).get('app_ready_ms'))}ms "
                        f"globe={((result.get('globe') or {}).get('mounted'))}"
                        f" screenshot={bool(case.get('screenshot'))}",
                        flush=True,
                    )
                else:
                    print(f"    NO RESULT: {case.get('harness_error')}", flush=True)
        summary = summarise(cases)
        summary["cases"] = cases
        summary["duration_seconds"] = round(time.time() - started, 1)
        summary["chrome"] = chrome
        summary["chrome_flags"] = chrome_flags
        summary["expect"] = args.expect or "either"
        summary["run_label"] = args.run_label
        summary["frontend_snapshot"] = snapshot
        out_path = run_dir / "QA_HARNESS_RESULT.json"
        out_path.write_text(json.dumps(summary, indent=2, ensure_ascii=False), encoding="utf-8")
        print(
            json.dumps(
                {
                    "assertions_total": summary["assertions_total"],
                    "assertions_passed": summary["assertions_passed"],
                    "assertions_failed": summary["assertions_failed"],
                    "defects": len(summary["defects"]),
                    "duration_seconds": summary["duration_seconds"],
                },
                indent=2,
            )
        )
        print(f"[harness] result: {out_path}")
        return 0
    finally:
        if server is not None:
            server.shutdown()
            server.server_close()
        if args.keep_workdir:
            print(f"[harness] kept {work_root}")
        else:
            shutil.rmtree(work_root, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
