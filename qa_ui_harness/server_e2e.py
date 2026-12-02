#!/usr/bin/env python3
"""AETHEL server-mode authenticated E2E + real-CSP/Cesium QA (task-34 / P12d).

What this harness proves, against the SHIPPED binary (go-aethel/build/bin/AETHEL.exe):

  1. Server mode starts in an isolated temp workspace. The operator's real workspace is
     NOT touched: the binary chdirs to %LOCALAPPDATA%\\VGT\\AETHEL (configureRuntimeWorkingDirectory),
     so this harness overrides LOCALAPPDATA/APPDATA/USERPROFILE/TEMP for the child process
     and verifies from the server log that the runtime root is inside the temp dir.
     The operator's server password is NOT touched: the temp workspace gets a fresh
     Argon2id seal, and this harness never reads or writes the real one.
  2. The one-time setup token contract is measured, not assumed. A loopback-only bind
     (--addr 127.0.0.1:<port>) deliberately does NOT generate a token; that path is unit
     tested in server_setup_token_test.go. This harness records the fact instead of
     pretending a token was printed.
  3. Auth: /v1/auth/status -> /v1/auth/setup -> logout -> login, session cookie + CSRF,
     unauthenticated 401, CSRF-less POST 401, CSRF-authenticated POST passes the gate.
  4. Authenticated smoke calls for the task-listed endpoints; status/latency/keys only,
     never response bodies or secrets.
  5. Real headless Chrome against the authenticated server (session cookie injected via
     CDP Network.setCookie before navigation), capturing console, page errors and
     document `securitypolicyviolation` events under the REAL CSP header the binary sends.
     Reports whether Cesium mounted or the 2D fallback did, and whether CSP blocked
     WebAssembly/eval. With --csp-variant a header-rewrite proxy serves the identical
     server through a replaced CSP header, so a candidate fix can be A/B measured without
     rebuilding the binary.
  6. Cleanup: only the child PIDs this harness started are terminated (never by name),
     the temp dir is removed, evidence is copied to docs/evidence/qa/server-e2e/.

Usage:
    python qa_ui_harness/server_e2e.py                 # API + UI baseline
    python qa_ui_harness/server_e2e.py --skip-ui       # API only
    python qa_ui_harness/server_e2e.py --csp-variant "script-src 'self' 'wasm-unsafe-eval'" ...
    python qa_ui_harness/server_e2e.py --keep-temp --verbose

No third-party packages: stdlib only (the CDP client is imported from run_qa.py, which
already ships a stdlib-only WebSocket implementation).
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import traceback
import urllib.error
import urllib.request
from http.cookiejar import CookieJar
from pathlib import Path
from threading import Thread
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HARNESS_DIR = Path(__file__).resolve().parent
REPO_ROOT = HARNESS_DIR.parent
AETHEL_DIR = REPO_ROOT / "go-aethel"
DEFAULT_EXE = AETHEL_DIR / "build" / "bin" / "AETHEL.exe"
EVIDENCE_ROOT = AETHEL_DIR / "docs" / "evidence" / "qa" / "server-e2e"
DLLS = ("onnxruntime.dll", "sherpa-onnx-c-api.dll", "sherpa-onnx-cxx-api.dll")

# The task contract: these must answer 200 JSON after login, no 401, no 5xx/panic.
SMOKE_ENDPOINTS = [
    ("/health", 30),
    ("/v1/auth/status", 20),
    ("/v1/settings", 30),
    ("/v1/security/status", 30),
    ("/v1/models", 30),
    ("/v1/agent/plans", 30),
    ("/v1/space/weather", 90),   # live network upstreams, bounded
    ("/v1/osint/feeds", 60),     # live collectors, bounded
]

VERBOSE = False


def log(message: str) -> None:
    print(f"[server-e2e] {message}", flush=True)


def debug(message: str) -> None:
    if VERBOSE:
        print(f"[server-e2e:dbg] {message}", flush=True)


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def sha256_of(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


# ------------------------------------------------------------------ isolated env ---
def isolated_child_env(temp_root: Path) -> dict:
    """Environment for the child server: every persistent path under temp_root.

    LOCALAPPDATA is the one that matters: configureRuntimeWorkingDirectory() chdirs the
    process to $LOCALAPPDATA/VGT/AETHEL. Overriding it puts the fresh vgt_workspace
    (auth seal, plans, vault, ...) in the temp tree instead of the operator's real one.
    All inherited AETHEL_* variables are dropped so an operator shell cannot redirect
    the test server (bind address, TLS certs, init password, setup token).
    """
    env = {key: value for key, value in os.environ.items() if not key.upper().startswith("AETHEL_")}
    profile = temp_root / "profile"
    appdata = profile / "AppData"
    local = appdata / "Local"
    roaming = appdata / "Roaming"
    temp = temp_root / "tmp"
    for path in (profile, local, roaming, temp):
        path.mkdir(parents=True, exist_ok=True)
    env.update(
        {
            "LOCALAPPDATA": str(local),
            "APPDATA": str(roaming),
            "USERPROFILE": str(profile),
            "HOMEDRIVE": profile.drive or "C:",
            "HOMEPATH": str(profile)[2:] if profile.drive else str(profile),
            "TEMP": str(temp),
            "TMP": str(temp),
            "HOME": str(profile),
        }
    )
    return env


# ------------------------------------------------------------------ HTTP client ---
class ApiClient:
    """Cookie-jar HTTP client. Records status/latency/headers; never prints bodies."""

    def __init__(self, base: str):
        self.base = base
        self.jar = CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))
        self.csrf_token = ""

    def request(self, method: str, path: str, body=None, headers=None, timeout: float = 30.0) -> dict:
        url = self.base + path
        data = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
        request = urllib.request.Request(url, data=data, method=method)
        if data is not None:
            request.add_header("Content-Type", "application/json")
        request.add_header("Accept", "application/json")
        for key, value in (headers or {}).items():
            request.add_header(key, value)
        started = time.perf_counter()
        response_headers = None
        try:
            with self.opener.open(request, timeout=timeout) as response:
                raw = response.read()
                status = int(response.status)
                response_headers = response.headers
        except urllib.error.HTTPError as error:
            raw = error.read()
            status = int(error.code)
            response_headers = error.headers
        except Exception as error:  # noqa: BLE001 - network errors are evidence, not crashes
            return {
                "path": path,
                "method": method,
                "status": None,
                "error": f"{type(error).__name__}: {error}",
                "latency_ms": round((time.perf_counter() - started) * 1000, 1),
            }
        latency = round((time.perf_counter() - started) * 1000, 1)
        payload = None
        json_error = None
        try:
            payload = json.loads(raw.decode("utf-8")) if raw else None
        except Exception as error:  # noqa: BLE001 - invalid JSON is a finding
            json_error = f"{type(error).__name__}: {error}"
        headers_out = {}
        if response_headers is not None:
            for key in response_headers.keys():
                headers_out[key] = response_headers.get(key)
        return {
            "path": path,
            "method": method,
            "status": status,
            "latency_ms": latency,
            "content_type": headers_out.get("Content-Type", ""),
            "csp": headers_out.get("Content-Security-Policy", ""),
            "cache_control": headers_out.get("Cache-Control", ""),
            "json": payload,
            "json_error": json_error,
            "body_bytes": len(raw),
            "set_cookies": response_headers.get_all("Set-Cookie") or [] if response_headers is not None else [],
        }

    def session_cookie(self):
        for cookie in self.jar:
            if cookie.name == "aethel_session":
                return cookie
        return None


def public_get(base: str, path: str, timeout: float = 15.0) -> dict:
    started = time.perf_counter()
    try:
        with urllib.request.urlopen(base + path, timeout=timeout) as response:
            raw = response.read()
            status = int(response.status)
            headers = dict(response.headers)
    except urllib.error.HTTPError as error:
        raw = error.read()
        status = int(error.code)
        headers = dict(error.headers)
    latency = round((time.perf_counter() - started) * 1000, 1)
    payload = None
    try:
        payload = json.loads(raw.decode("utf-8")) if raw else None
    except Exception:  # noqa: BLE001
        payload = None
    return {"path": path, "status": status, "latency_ms": latency, "headers": headers, "json": payload, "body_bytes": len(raw)}


# ------------------------------------------------------------------ server child ---
class ChildServer:
    """Owns exactly one server process handle. Never stops anything it did not start."""

    def __init__(self, exe: Path, temp_root: Path):
        if not exe.is_file():
            raise SystemExit(f"binary not found: {exe}")
        self.temp_root = temp_root
        self.binary_dir = temp_root / "bin"
        self.binary_dir.mkdir(parents=True, exist_ok=True)
        self.exe = self.binary_dir / "AETHEL.exe"
        shutil.copy2(exe, self.exe)
        for dll in DLLS:
            # Runtime DLLs must sit beside the EXE. A rebuilt binary passed via --exe may
            # live in a scratch directory, so fall back to the reviewed release DLLs next
            # to the shipped binary.
            candidates = [exe.parent / dll, DEFAULT_EXE.parent / dll]
            source = next((candidate for candidate in candidates if candidate.is_file()), None)
            if source is None:
                raise SystemExit(f"runtime DLL missing beside the binary: {candidates}")
            shutil.copy2(source, self.binary_dir / dll)
        self.logs = temp_root / "logs"
        self.logs.mkdir(parents=True, exist_ok=True)
        self.stdout_path = self.logs / "server.stdout.log"
        self.stderr_path = self.logs / "server.stderr.log"
        self.port = free_port()
        self.addr = f"127.0.0.1:{self.port}"
        self.base = f"http://{self.addr}"
        self.argv = [str(self.exe), "--server", "--addr", self.addr]
        self.process = None
        self.evidence = {
            "exe": str(exe),
            "exe_sha256": sha256_of(exe),
            "copied_to": str(self.exe),
            "argv": self.argv,
            "addr": self.addr,
            "port": self.port,
            "runtime_dir_override": "LOCALAPPDATA",
            "started_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        }

    def start(self) -> None:
        env = isolated_child_env(self.temp_root)
        creationflags = 0
        if os.name == "nt":
            creationflags = subprocess.CREATE_NO_WINDOW  # headless; speech/console safe
        self.stdout_file = open(self.stdout_path, "wb")
        self.stderr_file = open(self.stderr_path, "wb")
        started = time.perf_counter()
        self.process = subprocess.Popen(
            self.argv,
            cwd=str(self.binary_dir),
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=self.stdout_file,
            stderr=self.stderr_file,
            creationflags=creationflags,
        )
        self.evidence["pid"] = self.process.pid
        self._started = started
        log(f"server PID {self.process.pid} -> {self.base} (logs: {self.stderr_path})")

    def read_logs(self) -> str:
        chunks = []
        for path in (self.stdout_path, self.stderr_path):
            try:
                chunks.append(path.read_text(encoding="utf-8", errors="replace"))
            except OSError:
                pass
        return "\n".join(chunks)

    def wait_ready(self, timeout: float = 240.0) -> dict:
        deadline = time.time() + timeout
        last_error = None
        while time.time() < deadline:
            if self.process.poll() is not None:
                raise SystemExit(
                    f"server exited during startup with code {self.process.returncode}\n"
                    f"--- log ---\n{self.read_logs()[-6000:]}"
                )
            try:
                probe = public_get(self.base, "/health", timeout=3.0)
                if probe["status"] == 200:
                    self._ready_seconds = time.perf_counter() - self._started
                    self.evidence["startup_seconds"] = round(self._ready_seconds, 2)
                    self.evidence["health"] = {
                        "status": probe["status"],
                        "latency_ms": probe["latency_ms"],
                        "json": probe["json"],
                    }
                    log(f"healthy after {self._ready_seconds:.1f}s")
                    return self.evidence
                last_error = f"HTTP {probe['status']}"
            except Exception as error:  # noqa: BLE001 - server still booting
                last_error = f"{type(error).__name__}: {error}"
            time.sleep(0.25)
        raise SystemExit(f"server did not become healthy within {timeout:.0f}s (last: {last_error})\n{self.read_logs()[-4000:]}")

    def stop(self) -> dict:
        """Terminate only this handle; never by image name (AGENTS.md rule 1)."""
        result = {"pid": self.evidence.get("pid"), "already_exited": False, "exit_code": None}
        if self.process is None:
            return result
        if self.process.poll() is not None:
            result["already_exited"] = True
            result["exit_code"] = self.process.returncode
            return result
        try:
            self.process.terminate()
        except OSError as error:
            result["terminate_error"] = f"{type(error).__name__}: {error}"
        try:
            result["exit_code"] = self.process.wait(timeout=20)
        except subprocess.TimeoutExpired:
            self.process.kill()
            try:
                result["exit_code"] = self.process.wait(timeout=20)
                result["killed"] = True
            except subprocess.TimeoutExpired:
                result["kill_failed"] = True
        for handle in (getattr(self, "stdout_file", None), getattr(self, "stderr_file", None)):
            try:
                handle.close()
            except Exception:  # noqa: BLE001
                pass
        return result


# ------------------------------------------------------------------ evidence helpers ---
def scan_log(text: str) -> dict:
    token_matches = re.findall(r"Setup-Token lautet:\s*([0-9a-fA-F]{32,})", text)
    panic_lines = [line for line in text.splitlines() if re.search(r"\bpanic\b|goroutine \d+ \[running\]", line)]
    fatal_lines = [line for line in text.splitlines() if re.search(r"\bfatal error\b|log\.Fatal|Failed to initialize", line)]
    runtime_root = ""
    match = re.search(r"\[RUNTIME\] Persistent workspace root:\s*(.+)", text)
    if match:
        runtime_root = match.group(1).strip()
    return {
        "lines": len(text.splitlines()),
        "bytes": len(text.encode("utf-8", "replace")),
        "setup_token_in_log": bool(token_matches),
        "setup_token_lengths": sorted({len(value) for value in token_matches}),
        "loopback_no_password_notice": "Kein Server-Passwort konfiguriert" in text and "nur lokal erreichbar" in text,
        "login_protection_active_notice": "Login-Schutz aktiv" in text,
        "runtime_root": runtime_root,
        "panic_lines": panic_lines[:10],
        "fatal_lines": fatal_lines[:10],
        "listening_lines": [line for line in text.splitlines() if "[SERVER]" in line][:10],
    }


def sanitize_body_for_evidence(payload) -> dict:
    """Top-level shape only. Never values: /v1/settings may carry operator configuration."""
    if not isinstance(payload, dict):
        return {"type": type(payload).__name__}
    shape = {}
    for key, value in payload.items():
        if isinstance(value, (dict, list)):
            shape[key] = f"{type(value).__name__}[{len(value)}]"
        elif isinstance(value, bool) or value is None:
            shape[key] = value
        elif isinstance(value, (int, float)):
            shape[key] = value
        else:
            shape[key] = f"{type(value).__name__}(len={len(str(value))})"
    return shape


def redact_auth_status(payload):
    """Keep the auth status contract, but never store a live CSRF/session secret."""
    if not isinstance(payload, dict):
        return payload
    redacted = dict(payload)
    if "csrf_token" in redacted:
        token = redacted["csrf_token"] or ""
        redacted["csrf_token"] = f"str(len={len(token)})" if token else ""
    return redacted


def cookie_flags(set_cookie_headers) -> dict:
    """Attribute facts from Set-Cookie without storing the session value."""
    headers = list(set_cookie_headers or [])
    flags = {
        "set_cookie_count": len(headers),
        "http_only": any("HttpOnly" in header for header in headers),
        "secure": any("Secure" in header for header in headers),
        "same_site": "",
        "path": "",
        "max_age": "",
    }
    for header in headers:
        for part in header.split(";")[1:]:
            part = part.strip()
            lower = part.lower()
            if lower.startswith("samesite="):
                flags["same_site"] = part.split("=", 1)[1].strip()
            elif lower.startswith("path="):
                flags["path"] = part.split("=", 1)[1].strip()
            elif lower.startswith("max-age="):
                flags["max_age"] = part.split("=", 1)[1].strip()
    return flags


# Whitelisted, non-sensitive fields per endpoint: enough to state the honest live state
# without copying configuration or secrets into evidence.
SELECTED_FIELDS = {
    "/health": ("status", "mode", "os", "core", "openai_ready", "deepseek_ready", "ollama_ready"),
    "/v1/auth/status": ("mode", "os", "auth_required", "configured", "authenticated", "setup_token_required"),
    "/v1/agent/plans": ("status", "count", "limit"),
    "/v1/models": "models_length",
    "/v1/osint/feeds": "events_length",
    "/v1/space/weather": ("snapshot_state", "partial", "stale", "cache", "failed_sources", "kp_index", "kp_source", "kp_status"),
    "/v1/security/status": ("firewall_status", "security_status", "audit_tampered", "audit_available", "active_leases_count"),
}


def selected_fields(path: str, payload) -> dict:
    if not isinstance(payload, dict):
        return {}
    spec = SELECTED_FIELDS.get(path)
    if spec == "models_length":
        return {"models_length": len(payload.get("models") or []) if isinstance(payload.get("models"), list) else None}
    if spec == "events_length":
        return {"events_length": len(payload.get("events") or []) if isinstance(payload.get("events"), list) else None}
    if not spec:
        return {}
    out = {}
    for key in spec:
        value = payload.get(key)
        if isinstance(value, list):
            out[key] = value[:8]
        elif isinstance(value, (str, int, float, bool)) or value is None:
            out[key] = value
        else:
            out[key] = f"{type(value).__name__}"
    return out


# ------------------------------------------------------------------ API phase ---
def run_api_phase(server: ChildServer, password: str) -> dict:
    client = ApiClient(server.base)
    evidence = {"client": "stdlib urllib + http.cookiejar", "base": server.base}

    initial = client.request("GET", "/v1/auth/status")
    evidence["initial_status"] = {
        "status": initial.get("status"),
        "latency_ms": initial.get("latency_ms"),
        "json": redact_auth_status(initial.get("json")),
    }

    unauth = client.request("GET", "/v1/settings")
    evidence["unauthenticated_protected_get"] = {
        "path": "/v1/settings",
        "status": unauth["status"],
        "json": unauth.get("json"),
        "expectation": "401",
        "pass": unauth["status"] == 401,
    }

    setup = client.request("POST", "/v1/auth/setup", {"password": password})
    setup_second = client.request("POST", "/v1/auth/setup", {"password": password})
    evidence["setup"] = {
        "status": setup["status"],
        "json_shape": sanitize_body_for_evidence(setup.get("json")),
        "json_error": setup.get("json_error"),
        "cookie": cookie_flags(setup.get("set_cookies")),
        "pass": setup["status"] == 200 and client.session_cookie() is not None,
    }
    evidence["setup_second_attempt"] = {
        "status": setup_second["status"],
        "expectation": "403 once configured",
        "pass": setup_second["status"] == 403,
    }
    evidence["status_after_setup"] = redact_auth_status(client.request("GET", "/v1/auth/status").get("json"))

    logout = client.request("POST", "/v1/auth/logout")
    evidence["logout"] = {"status": logout["status"], "json": logout.get("json")}
    status_after_logout = client.request("GET", "/v1/auth/status")
    evidence["status_after_logout"] = {
        "json": redact_auth_status(status_after_logout.get("json")),
        "unauthenticated_probe_status": client.request("GET", "/v1/settings")["status"],
    }

    wrong = client.request("POST", "/v1/auth/login", {"password": "qa-deliberately-wrong-" + secrets.token_hex(6)})
    evidence["login_wrong_password"] = {
        "status": wrong["status"],
        "expectation": "401",
        "pass": wrong["status"] == 401,
    }

    login = client.request("POST", "/v1/auth/login", {"password": password})
    cookie = client.session_cookie()
    csrf_from_login = (login.get("json") or {}).get("csrf_token") or ""
    if csrf_from_login:
        client.csrf_token = csrf_from_login
    status_after_login = client.request("GET", "/v1/auth/status")
    csrf_from_status = (status_after_login.get("json") or {}).get("csrf_token") or ""
    evidence["login"] = {
        "status": login["status"],
        "json_shape": sanitize_body_for_evidence(login.get("json")),
        "cookie": cookie_flags(login.get("set_cookies")),
        "csrf_token_length": len(csrf_from_login),
        "pass": login["status"] == 200 and cookie is not None and len(csrf_from_login) >= 32,
    }
    evidence["status_after_login"] = {
        "json": redact_auth_status(status_after_login.get("json")),
        "authenticated": bool((status_after_login.get("json") or {}).get("authenticated")),
    }
    if csrf_from_status:
        client.csrf_token = csrf_from_status
    evidence["session_cookie"] = {
        "name": cookie.name if cookie else None,
        "value_length": len(cookie.value) if cookie else 0,
        "http_only": bool(cookie.has_nonstandard_attr("HttpOnly")) if cookie and hasattr(cookie, "has_nonstandard_attr") else None,
        "secure": bool(cookie.secure) if cookie else None,
        "same_site": getattr(cookie, "same_site", None) if cookie else None,
        "single_cookie_only": len([c for c in client.jar if c.name == "aethel_session"]) == 1,
    }

    csrf_missing = client.request("POST", "/v1/agent/plan/reject", {"id": "qa-nonexistent-plan"})
    csrf_ok = client.request(
        "POST",
        "/v1/agent/plan/reject",
        {"id": "qa-nonexistent-plan"},
        headers={"X-Aethel-CSRF": client.csrf_token},
    )
    evidence["csrf"] = {
        "missing_header": {"status": csrf_missing["status"], "expectation": "401", "pass": csrf_missing["status"] == 401},
        "with_header": {
            "status": csrf_ok["status"],
            "json": csrf_ok.get("json"),
            "note": "gate passed; handler rejects the deliberately nonexistent plan id",
            "pass": csrf_ok["status"] not in (401, 403),
        },
    }

    endpoint_rows = []
    for path, timeout in SMOKE_ENDPOINTS:
        response = client.request("GET", path, timeout=timeout)
        status = response.get("status")
        payload = response.get("json")
        keys = sanitize_body_for_evidence(payload) if isinstance(payload, dict) else None
        row = {
            "path": path,
            "status": status,
            "latency_ms": response.get("latency_ms"),
            "content_type": response.get("content_type"),
            "body_bytes": response.get("body_bytes"),
            "json_ok": isinstance(payload, (dict, list)) and response.get("json_error") is None,
            "top_level": keys,
            "selected_fields": selected_fields(path, payload),
            "documented_non_200": None,
            "pass": status == 200 and response.get("json_error") is None,
        }
        if status != 200:
            # An honest unavailability document is allowed only if it is JSON that says so.
            honest = isinstance(payload, dict) and any(
                str(payload.get(key, "")).lower() in ("unavailable", "not_configured", "disabled", "degraded", "error")
                for key in ("status", "state", "error", "mode")
            )
            row["documented_non_200"] = {
                "json": payload,
                "honest_unavailability": bool(honest),
                "accepted": bool(honest) and int(status or 0) < 500,
            }
            row["pass"] = bool(row["documented_non_200"]["accepted"])
        endpoint_rows.append(row)
        log(
            f"GET {path:26s} -> {status} {row['latency_ms']}ms json={row['json_ok']} "
            f"{'PASS' if row['pass'] else 'FAIL'}"
        )

    evidence["endpoints"] = endpoint_rows
    evidence["no_401_after_login"] = all(row["status"] != 401 for row in endpoint_rows)
    evidence["no_5xx"] = all((row["status"] or 0) < 500 for row in endpoint_rows)
    evidence["all_json"] = all(row["json_ok"] for row in endpoint_rows)
    evidence["all_pass"] = all(row["pass"] for row in endpoint_rows)
    return evidence


# ------------------------------------------------------------------ CDP browser ---
INJECT_JS = r"""
(() => {
  if (window.__serverE2E) return;
  const probe = { violations: [], errors: [], unhandled: [], wasm: typeof WebAssembly === 'object', startedAt: Date.now() };
  window.__serverE2E = probe;
  const record = (v) => { if (probe.violations.length < 500) probe.violations.push(v); };
  document.addEventListener('securitypolicyviolation', (event) => {
    record({
      directive: String(event.violatedDirective || ''),
      effective: String(event.effectiveDirective || ''),
      blockedURI: String(event.blockedURI || ''),
      sourceFile: String(event.sourceFile || ''),
      line: event.lineNumber || 0,
      column: event.columnNumber || 0,
      disposition: String(event.disposition || ''),
      sample: String(event.sample || '').slice(0, 200),
    });
  }, true);
  window.addEventListener('error', (event) => {
    if (probe.errors.length < 200) probe.errors.push(String((event && (event.message || event.error)) || 'error').slice(0, 400));
  });
  window.addEventListener('unhandledrejection', (event) => {
    if (probe.unhandled.length < 200) probe.unhandled.push(String((event && event.reason && (event.reason.message || event.reason)) || 'rejection').slice(0, 400));
  });
})();
"""

GLOBE_PROBE_JS = r"""
(() => {
  const host = document.getElementById('osint-globe');
  const view = document.getElementById('view-global-watch');
  const out = {
    readyState: document.readyState,
    viewPresent: !!view,
    viewVisible: !!view && !view.classList.contains('hidden'),
    hostPresent: !!host,
    cesiumGlobal: typeof window.Cesium,
    cesiumVersion: (window.Cesium && (window.Cesium.VERSION || window.Cesium.VERSION)) || '',
    widget: false,
    widgetCanvas: false,
    fallback: false,
    fallbackBanner: '',
    fallbackReason: '',
    canvasRect: null,
    webgl2: null,
  };
  try { out.webgl2 = Boolean(document.createElement('canvas').getContext('webgl2')); } catch (error) { out.webgl2 = 'error: ' + error.message; }
  if (host) {
    const widget = host.querySelector('.cesium-widget');
    out.widget = Boolean(widget);
    const canvas = host.querySelector('canvas');
    out.widgetCanvas = Boolean(canvas);
    if (canvas) {
      const rect = canvas.getBoundingClientRect();
      out.canvasRect = { width: Math.round(rect.width), height: Math.round(rect.height) };
    }
    const fallback = host.querySelector('.globe-fallback');
    out.fallback = Boolean(fallback);
    if (fallback) {
      const banner = fallback.querySelector('.globe-fallback-banner strong');
      const reason = fallback.querySelector('.globe-fallback-reason');
      out.fallbackBanner = banner ? String(banner.textContent || '').trim().slice(0, 160) : '';
      out.fallbackReason = reason ? String(reason.textContent || '').trim().slice(0, 300) : '';
      out.fallbackDrawn = fallback.dataset ? String(fallback.dataset.drawn || '') : '';
    }
  }
  const gate = document.getElementById('aethel-auth-gate');
  out.authGatePresent = Boolean(gate);
  out.authGateHidden = Boolean(gate && gate.classList.contains('hidden'));
  const probe = window.__serverE2E || null;
  out.probe = probe ? {
    violations: probe.violations.length,
    errors: probe.errors.length,
    unhandled: probe.unhandled.length,
    wasm: probe.wasm,
  } : null;
  return out;
})()
"""

WAIT_JS = r"""
(() => {
  const gate = document.getElementById('aethel-auth-gate');
  const nav = document.getElementById('nav-btn-global-watch');
  const view = document.getElementById('view-global-watch');
  return {
    readyState: document.readyState,
    gatePresent: !!gate,
    gateHidden: Boolean(gate && gate.classList.contains('hidden')),
    nav: Boolean(nav),
    viewVisible: Boolean(view && !view.classList.contains('hidden')),
    cesium: typeof window.Cesium,
    probeAttached: Boolean(window.__serverE2E),
  };
})()
"""


def wait_js(devtools, expression: str, predicate, timeout: float, label: str, interval: float = 0.3):
    deadline = time.time() + timeout
    last = None
    while time.time() < deadline:
        try:
            value = devtools.evaluate(expression)
        except Exception as error:  # noqa: BLE001 - navigation replaces the execution context
            last = {"error": f"{type(error).__name__}: {error}"}
            time.sleep(interval)
            continue
        last = value
        try:
            if predicate(value):
                return value
        except Exception:  # noqa: BLE001
            pass
        time.sleep(interval)
    debug(f"timeout waiting for {label}; last={json.dumps(last)[:600]}")
    return {"timeout": True, "label": label, "last": last}


def headless_chrome_binary() -> str:
    candidates = [
        os.environ.get("CHROME_PATH", ""),
        r"C:\Program Files\Google\Chrome\Application\chrome.exe",
        r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
        os.environ.get("LOCALAPPDATA", "") + r"\Google\Chrome\Application\chrome.exe",
    ]
    for candidate in candidates:
        if candidate and Path(candidate).is_file():
            return candidate
    raise SystemExit("Chrome not found; set CHROME_PATH")


SPLASH_JS = r"""
(() => {
  const splash = document.getElementById('startup-splash-screen');
  const start = document.getElementById('splash-start-button');
  const warning = document.getElementById('startup-warning-modal');
  return {
    readyState: document.readyState,
    splashPresent: Boolean(splash),
    startVisible: Boolean(start && !start.hidden),
    warningVisible: Boolean(warning && !warning.classList.contains('hidden')),
    gateHidden: Boolean(document.getElementById('aethel-auth-gate') && document.getElementById('aethel-auth-gate').classList.contains('hidden')),
  };
})()
"""

BOOT_JS = r"""
(() => {
  const splash = document.getElementById('startup-splash-screen');
  const core = document.getElementById('view-core');
  const gate = document.getElementById('aethel-auth-gate');
  return {
    readyState: document.readyState,
    splashGone: !splash,
    corePresent: Boolean(core),
    coreVisible: Boolean(core && !core.classList.contains('hidden')),
    gateHidden: Boolean(gate && gate.classList.contains('hidden')),
    appReady: !splash && Boolean(core) && !core.classList.contains('hidden')
      && Boolean(gate) && gate.classList.contains('hidden'),
  };
})()
"""

CLICK_JS = {
    "start": "(() => { const b = document.getElementById('splash-start-button'); if (!b) return false; b.click(); return true; })()",
    "warning": "(() => { const b = document.getElementById('startup-warning-btn-accept'); if (!b) return false; b.click(); return true; })()",
    "global_watch": "(() => { const b = document.getElementById('nav-btn-global-watch'); if (!b) return false; b.click(); return true; })()",
}

NETWORK_SUMMARY_LIMIT = 40


def summarize_network(events) -> dict:
    """Authenticated UI API results and resource failures from CDP Network events."""
    from urllib.parse import urlsplit

    v1_statuses = {}
    non_2xx = {}
    failures = []
    for event in events:
        method = event.get("method")
        params = event.get("params") or {}
        if method == "Network.responseReceived":
            response = params.get("response") or {}
            url = str(response.get("url", ""))
            status = int(response.get("status") or 0)
            path = urlsplit(url).path or url
            if path.startswith("/v1/") or path in ("/health",):
                v1_statuses[path] = status
            if status >= 400:
                non_2xx[path] = status
        elif method == "Network.loadingFailed":
            error = str(params.get("errorText", ""))
            if error and error != "net::ERR_ABORTED":
                failures.append({"url": str(params.get("url", ""))[:200], "error": error[:120]})
    return {
        "v1_statuses": dict(list(v1_statuses.items())[:NETWORK_SUMMARY_LIMIT]),
        "v1_http_401_count": sum(1 for status in v1_statuses.values() if status == 401),
        "non_2xx_paths": dict(list(non_2xx.items())[:NETWORK_SUMMARY_LIMIT]),
        "loading_failed": failures[:NETWORK_SUMMARY_LIMIT],
    }


def run_ui_variant(
    server: ChildServer,
    cookie,
    label: str,
    url: str,
    out_dir: Path,
    timeout: float,
    extra_flags=None,
    expected_mode: str = "either",
) -> dict:
    """Render the real UI against the authenticated server in headless Chrome.

    Speech-safe flags come from run_qa.start_chrome (--mute-audio, --disable-speech-api).
    The session cookie is injected through CDP before the first navigation. The boot
    sequence is the operator's: wait for START, click it, accept the startup disclosure,
    then open Global Watch, which owns the Cesium globe.
    """
    from run_qa import DevTools, chrome_version, start_chrome, stop_process  # stdlib-only sibling

    chrome = headless_chrome_binary()
    profile = server.temp_root / "chrome-profile" / label
    profile.mkdir(parents=True, exist_ok=True)
    record = {
        "label": label,
        "url": url,
        "expected_mode": expected_mode,
        "chrome": chrome,
        "chrome_version": chrome_version(chrome),
        "chrome_flags": list(extra_flags or []),
        "session_cookie_injected": False,
        "boot": None,
        "auth_gate_hidden": None,
        "globe": None,
        "assertions": {},
        "csp_violations": {"count": 0, "by_directive": {}, "items": []},
        "console": {"messages": [], "errors": [], "uncaught": []},
        "network": {},
        "page_errors": [],
        "unhandled_rejections": [],
        "capability_probe": {},
        "screenshot": None,
        "harness_error": None,
    }
    process = None
    devtools = None
    try:
        process, websocket_url = start_chrome(chrome, profile, 1440, 900, extra_flags=extra_flags)
        record["chrome_pid"] = process.pid
        devtools = DevTools(websocket_url)
        devtools.call("Runtime.enable")
        devtools.call("Log.enable")
        devtools.call("Page.enable")
        devtools.call("Network.enable")
        devtools.call("Page.addScriptToEvaluateOnNewDocument", {"source": INJECT_JS})
        set_cookie = devtools.call(
            "Network.setCookie",
            {
                "name": cookie.name,
                "value": cookie.value,
                "url": url.rstrip("/") + "/",
                "path": "/",
                "httpOnly": True,
                "sameSite": "Strict",
            },
        )
        record["session_cookie_injected"] = bool(set_cookie.get("success"))
        if not record["session_cookie_injected"]:
            raise RuntimeError(f"Network.setCookie failed: {set_cookie}")

        devtools.call("Page.navigate", {"url": url})
        splash = wait_js(devtools, SPLASH_JS, lambda value: isinstance(value, dict) and value.get("startVisible"), 60, "splash START button")
        record["splash"] = splash
        try:
            devtools.evaluate(CLICK_JS["start"])
        except Exception as error:  # noqa: BLE001
            record["splash_click_error"] = f"{type(error).__name__}: {error}"

        # After START the startup disclosure may appear; accept it when it does.
        deadline = time.time() + 20
        accepted_warning = False
        while time.time() < deadline:
            try:
                state = devtools.evaluate(SPLASH_JS)
            except Exception:  # noqa: BLE001
                state = {}
            if isinstance(state, dict) and state.get("warningVisible"):
                devtools.evaluate(CLICK_JS["warning"])
                accepted_warning = True
                time.sleep(0.3)
            if isinstance(state, dict) and not state.get("splashPresent"):
                break
            time.sleep(0.2)
        record["startup_warning_accepted"] = accepted_warning

        boot = wait_js(
            devtools,
            BOOT_JS,
            lambda value: isinstance(value, dict) and value.get("appReady"),
            timeout=min(60.0, timeout),
            label="app ready (splash gone, core view, auth gate hidden)",
        )
        record["boot"] = boot
        record["auth_gate_hidden"] = bool((boot or {}).get("gateHidden")) if isinstance(boot, dict) else None

        # A fresh isolated workspace reports SETUP_REQUIRED until a provider marker exists;
        # the harness configures the test-only "local" marker beforehand, but record and
        # clear the first-run wizard if it still blocks the workbench (documented in evidence).
        wizard_state = devtools.evaluate(
            """
            (() => {
              const wizard = document.getElementById('setup-wizard');
              const app = document.getElementById('app-container');
              const visible = Boolean(wizard && !wizard.classList.contains('hidden'));
              if (visible && wizard && app) {
                wizard.classList.add('hidden');
                app.classList.remove('hidden');
                return { visible: true, dismissed_by_harness: true };
              }
              return { visible: false, dismissed_by_harness: false };
            })()
            """
        )
        record["setup_wizard"] = wizard_state
        if isinstance(wizard_state, dict) and wizard_state.get("dismissed_by_harness"):
            log(f"UI[{label}]: first-run setup wizard was visible and was dismissed to reach the workbench (recorded)")
            time.sleep(0.5)

        # Open the Cesium/Global-Watch surface the same way an operator does.
        try:
            devtools.evaluate(CLICK_JS["global_watch"])
        except Exception as error:  # noqa: BLE001
            record["nav_click_error"] = f"{type(error).__name__}: {error}"

        globe = wait_js(
            devtools,
            GLOBE_PROBE_JS,
            lambda value: isinstance(value, dict)
            and value.get("viewVisible")
            and (value.get("widget") or value.get("fallback")),
            timeout=timeout,
            label="cesium widget or 2D fallback",
        )
        time.sleep(1.5)
        # The workbench was hidden behind the splash/auth/wizard for the first layout pass;
        # a resize nudge gives Cesium's ResizeObserver a real box to measure.
        try:
            devtools.evaluate("window.dispatchEvent(new Event('resize'))")
        except Exception:  # noqa: BLE001
            pass
        time.sleep(1.5)  # let Cesium finish its asynchronous widget construction
        final_state = wait_js(devtools, GLOBE_PROBE_JS, lambda value: isinstance(value, dict), timeout=10, label="final globe state")

        # Cesium's Viewer runs in requestRenderMode: after idle the presented frame can be
        # stale. A pointer drag is a real operator interaction that requests a render, so
        # the screenshot shows what Cesium can actually draw (same technique as qa_driver).
        if isinstance(final_state, dict) and final_state.get("widget"):
            try:
                devtools.evaluate(
                    """
                    (() => {
                      const host = document.getElementById('osint-globe');
                      const canvas = host && host.querySelector('.cesium-widget canvas');
                      if (!canvas) return false;
                      const rect = canvas.getBoundingClientRect();
                      const x = rect.left + rect.width / 2;
                      const y = rect.top + rect.height / 2;
                      const fire = (type, px, py, buttons) => canvas.dispatchEvent(new PointerEvent(type, {
                        bubbles: true, cancelable: true, composed: true, pointerId: 1, pointerType: 'mouse',
                        isPrimary: true, clientX: px, clientY: py, buttons: buttons,
                      }));
                      fire('pointerdown', x, y, 1);
                      fire('pointermove', x + 60, y + 14, 1);
                      fire('pointerup', x + 60, y + 14, 0);
                      canvas.dispatchEvent(new MouseEvent('wheel', { bubbles: true, cancelable: true, deltaY: -120 }));
                      return true;
                    })()
                    """
                )
                time.sleep(1.2)
                final_state = wait_js(devtools, GLOBE_PROBE_JS, lambda value: isinstance(value, dict), timeout=10, label="globe state after render nudge")
            except Exception as error:  # noqa: BLE001 - nudge is evidence decoration
                record["render_nudge_error"] = f"{type(error).__name__}: {error}"
        record["globe"] = final_state if isinstance(final_state, dict) else {"raw": final_state}
        record["globe_wait"] = globe if isinstance(globe, dict) and globe.get("timeout") else {"mounted": True}
        devtools.drain_events(0.4)
        devtools.drain_events(0.4)

        probe_state = wait_js(
            devtools,
            "(() => window.__serverE2E ? JSON.parse(JSON.stringify({violations: window.__serverE2E.violations, errors: window.__serverE2E.errors, unhandled: window.__serverE2E.unhandled, wasm: window.__serverE2E.wasm})) : null)()",
            lambda value: isinstance(value, dict),
            timeout=10,
            label="csp probe snapshot",
        )
        record["globe"] = final_state if isinstance(final_state, dict) else {"raw": final_state}
        record["globe_wait"] = globe if isinstance(globe, dict) and globe.get("timeout") else {"mounted": True}

        violations = (probe_state or {}).get("violations") or []
        by_directive = {}
        for violation in violations:
            key = violation.get("effective") or violation.get("directive") or "unknown"
            by_directive[key] = by_directive.get(key, 0) + 1
        blocked_uris = {}
        for violation in violations:
            key = str(violation.get("blockedURI") or "")
            blocked_uris[key] = blocked_uris.get(key, 0) + 1
        record["csp_violations"] = {
            "count": len(violations),
            "by_directive": by_directive,
            "by_blocked_uri": blocked_uris,
            "items": violations[:40],
        }
        record["page_errors"] = (probe_state or {}).get("errors") or []
        record["unhandled_rejections"] = (probe_state or {}).get("unhandled") or []
        record["network"] = summarize_network(devtools.events)

        from run_qa import collect_console

        console = collect_console(devtools)
        record["console"] = {
            "messages": console["messages"][:60],
            "errors": console["errors"][:40],
            "uncaught": console["uncaught"][:20],
        }

        # Deliberate capability probes AFTER the app snapshot. The WebAssembly gate is a
        # context-wide CSP gate and is blocked even when evaluated from DevTools. eval()
        # evaluated from DevTools is NOT a reliable page-context probe (DevTools scripts
        # bypass eval gating), so its result is recorded as auxiliary only; the
        # app-attributed `securitypolicyviolation` events for blockedURI=eval are the
        # authoritative page-script evidence.
        capability = devtools.evaluate(
            """
            (async () => {
              const result = { wasmCompile: 'unknown', wasmError: '', evalFromDevTools: 'unknown', evalError: '' };
              try {
                await WebAssembly.instantiate(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0]));
                result.wasmCompile = 'allowed';
              } catch (error) { result.wasmCompile = 'blocked'; result.wasmError = String(error).slice(0, 240); }
              try { result.evalFromDevTools = String(eval('1+1')); } catch (error) { result.evalFromDevTools = 'blocked'; result.evalError = String(error).slice(0, 240); }
              return result;
            })()
            """,
            await_promise=True,
            timeout=30,
        )
        record["capability_probe"] = capability

        globe_state = record["globe"] or {}
        widget_ok = bool(globe_state.get("widget")) and bool((globe_state.get("canvasRect") or {}).get("width", 0) >= 200)
        fallback_ok = bool(globe_state.get("fallback"))
        record["assertions"] = {
            "authenticated_ui_booted": bool(record["boot"] and record["boot"].get("appReady")),
            "auth_gate_hidden": record["auth_gate_hidden"] is True,
            "first_run_wizard_not_blocking": not bool((record.get("setup_wizard") or {}).get("visible")),
            "global_watch_view_visible": bool(globe_state.get("viewVisible")),
            "cesium_widget_mounted": bool(globe_state.get("widget")),
            "cesium_canvas_sized": widget_ok,
            "fallback_mounted": fallback_ok,
            "expected_mode_satisfied": (widget_ok if expected_mode == "3d" else fallback_ok if expected_mode == "fallback" else (widget_ok or fallback_ok)),
            "no_401_in_ui_api_calls": record["network"].get("v1_http_401_count", 0) == 0,
            "no_page_exceptions": len(record["page_errors"]) == 0,
            "wasm_eval_blocked_by_csp": (record["csp_violations"]["by_blocked_uri"].get("wasm-eval", 0) > 0)
            or (capability or {}).get("wasmCompile") == "blocked",
            "eval_blocked_by_csp": record["csp_violations"]["by_blocked_uri"].get("eval", 0) > 0,
        }

        screenshot = devtools.call("Page.captureScreenshot", {"format": "png", "captureBeyondViewport": False})
        screenshot_path = out_dir / f"server_e2e_{label}.png"
        import base64

        screenshot_path.write_bytes(base64.b64decode(screenshot.get("data", "")))
        record["screenshot"] = str(screenshot_path)

        # A clipped capture of the globe host is the readable evidence for 3D vs fallback.
        globe_host_rect = devtools.evaluate(
            """
            (() => {
              const host = document.getElementById('osint-globe');
              if (!host) return null;
              const rect = host.getBoundingClientRect();
              if (rect.width < 50 || rect.height < 50) return null;
              return { x: rect.left, y: rect.top, width: rect.width, height: rect.height };
            })()
            """
        )
        if isinstance(globe_host_rect, dict):
            try:
                clipped = devtools.call(
                    "Page.captureScreenshot",
                    {
                        "format": "png",
                        "captureBeyondViewport": False,
                        "clip": {
                            "x": max(0.0, globe_host_rect["x"]),
                            "y": max(0.0, globe_host_rect["y"]),
                            "width": globe_host_rect["width"],
                            "height": globe_host_rect["height"],
                            "scale": 1,
                        },
                    },
                )
                globe_shot = out_dir / f"server_e2e_{label}_globe.png"
                globe_shot.write_bytes(base64.b64decode(clipped.get("data", "")))
                record["globe_screenshot"] = str(globe_shot)
            except Exception as error:  # noqa: BLE001 - clipped evidence is optional
                record["globe_screenshot_error"] = f"{type(error).__name__}: {error}"
        document = public_get(url, "/")
        record["csp_header_document"] = document.get("headers", {}).get("Content-Security-Policy", "")
        record["document_status"] = document.get("status")
        log(
            f"UI[{label}]: boot={record['assertions']['authenticated_ui_booted']} gateHidden={record['auth_gate_hidden']} "
            f"csrf3d={record['assertions']['cesium_widget_mounted']} fallback={fallback_ok} "
            f"violations={record['csp_violations']['count']} {record['csp_violations']['by_directive']} "
            f"blocked={record['csp_violations']['by_blocked_uri']} v1_401={record['network'].get('v1_http_401_count')}"
        )
        try:
            devtools.call("Browser.close", timeout=5)
        except Exception:  # noqa: BLE001 - browser may already be closing
            pass
    except Exception as error:  # noqa: BLE001 - one UI variant failing must not abort evidence
        record["harness_error"] = f"{type(error).__name__}: {error}"
        record["harness_traceback"] = traceback.format_exc()[-2500:]
        log(f"UI[{label}] harness error: {record['harness_error']}")
    finally:
        if devtools is not None:
            try:
                devtools.close()
            except Exception:  # noqa: BLE001
                pass
        if process is not None:
            stop_process(process)  # handle only; never a process name
            record["chrome_exit_code"] = process.poll()
        shutil.rmtree(profile, ignore_errors=True)
    return record


# ------------------------------------------------------------------ CSP proxy ---
class CspRewriteProxy:
    """Forwards to the real authenticated server and replaces ONLY the CSP header.

    This is the documented "equivalent header harness": same binary, same assets, same
    /v1 API, same session cookie; only the Content-Security-Policy response header is
    swapped, so a candidate fix is measurable without rebuilding.
    """

    def __init__(self, target_base: str, policy: str):
        self.target = target_base
        self.policy = policy
        self.port = free_port()
        self.base = f"http://127.0.0.1:{self.port}"
        proxy = self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.0"

            def log_message(self, *args):
                return

            def _forward(self):
                length = int(self.headers.get("Content-Length") or 0)
                body = self.rfile.read(length) if length else None
                url = proxy.target + self.path
                request = urllib.request.Request(url, data=body, method=self.command)
                for key, value in self.headers.items():
                    if key.lower() in ("host", "connection", "content-length", "accept-encoding", "transfer-encoding"):
                        continue
                    request.add_header(key, value)
                try:
                    response = urllib.request.urlopen(request, timeout=180)
                    status = int(response.status)
                    headers = response.headers
                except urllib.error.HTTPError as error:
                    response = error
                    status = int(error.code)
                    headers = error.headers
                self.send_response(status)
                for key, value in headers.items():
                    if key.lower() in ("connection", "transfer-encoding", "content-length", "content-security-policy"):
                        continue
                    self.send_header(key, value)
                self.send_header("Content-Security-Policy", proxy.policy)
                self.end_headers()
                try:
                    while True:
                        chunk = response.read(65536)
                        if not chunk:
                            break
                        self.wfile.write(chunk)
                        self.wfile.flush()
                except (BrokenPipeError, ConnectionResetError, OSError):
                    pass
                finally:
                    try:
                        response.close()
                    except Exception:  # noqa: BLE001
                        pass

            do_GET = _forward
            do_POST = _forward
            do_PUT = _forward
            do_DELETE = _forward
            do_HEAD = _forward

        self.httpd = ThreadingHTTPServer(("127.0.0.1", self.port), Handler)
        self.httpd.daemon_threads = True
        self.thread = Thread(target=self.httpd.serve_forever, daemon=True)

    def start(self):
        self.thread.start()
        return self

    def stop(self):
        self.httpd.shutdown()
        self.httpd.server_close()


def summarize_ui(ui: dict) -> dict:
    """Flat comparison table: baseline vs fallback vs CSP variant."""
    rows = []
    for key in ("baseline", "fallback_variant"):
        variant = ui.get(key)
        if variant:
            rows.append(compact_ui_row(variant))
    for variant in ui.get("csp_variants") or []:
        rows.append(compact_ui_row(variant))
    return {"variants": rows}


def compact_ui_row(variant: dict) -> dict:
    globe = variant.get("globe") or {}
    return {
        "label": variant.get("label"),
        "csp_policy_under_test": variant.get("csp_policy") or variant.get("csp_header_document"),
        "harness_error": variant.get("harness_error"),
        "authenticated_ui_booted": (variant.get("assertions") or {}).get("authenticated_ui_booted"),
        "first_run_wizard_not_blocking": (variant.get("assertions") or {}).get("first_run_wizard_not_blocking"),
        "cesium_widget_mounted": (variant.get("assertions") or {}).get("cesium_widget_mounted"),
        "cesium_canvas_sized": (variant.get("assertions") or {}).get("cesium_canvas_sized"),
        "fallback_mounted": (variant.get("assertions") or {}).get("fallback_mounted"),
        "fallback_reason": globe.get("fallbackReason", "")[:200],
        "viewport": (globe.get("canvasRect") or None),
        "csp_violation_count": (variant.get("csp_violations") or {}).get("count"),
        "csp_by_directive": (variant.get("csp_violations") or {}).get("by_directive"),
        "csp_by_blocked_uri": (variant.get("csp_violations") or {}).get("by_blocked_uri"),
        "wasm_compile": (variant.get("capability_probe") or {}).get("wasmCompile"),
        "v1_http_401_count": (variant.get("network") or {}).get("v1_http_401_count"),
        "page_exception_count": len(variant.get("page_errors") or []),
        "unhandled_rejection_count": len(variant.get("unhandled_rejections") or []),
        "non_2xx_paths": (variant.get("network") or {}).get("non_2xx_paths"),
        "screenshot": variant.get("screenshot"),
        "globe_screenshot": variant.get("globe_screenshot"),
    }


# ------------------------------------------------------------------ main ---
def main() -> int:
    global VERBOSE
    parser = argparse.ArgumentParser(description="AETHEL authenticated server-mode E2E + CSP/Cesium QA")
    parser.add_argument("--exe", default=str(DEFAULT_EXE), help="shipped binary to test")
    parser.add_argument("--skip-ui", action="store_true", help="API phase only")
    parser.add_argument("--skip-api", action="store_true", help="UI phase only (still starts the server)")
    parser.add_argument("--skip-ui-fallback", action="store_true", help="do not run the forced-WebGL-off fallback variant")
    parser.add_argument("--ui-timeout", type=float, default=45.0, help="seconds to wait for the Cesium/fallback surface")
    parser.add_argument(
        "--csp-variant",
        action="append",
        default=[],
        help="candidate CSP policy; measured through a header-rewrite proxy (repeatable)",
    )
    parser.add_argument("--label", default="run", help="evidence file label")
    parser.add_argument("--keep-temp", action="store_true", help="keep the temp workspace for debugging")
    parser.add_argument("--verbose", action="store_true")
    args = parser.parse_args()
    VERBOSE = args.verbose

    exe = Path(args.exe).resolve()
    temp_root = Path(tempfile.mkdtemp(prefix="aethel-server-e2e-"))
    out_dir = EVIDENCE_ROOT
    out_dir.mkdir(parents=True, exist_ok=True)
    run_dir = out_dir / "runs"
    run_dir.mkdir(parents=True, exist_ok=True)
    stamp = time.strftime("%Y%m%dT%H%M%S")
    evidence_path = run_dir / f"server_e2e_{stamp}_{args.label}.json"

    report = {
        "task": "task-34",
        "kind": "authenticated-server-mode-e2e",
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "harness": {
            "script": str(Path(__file__).resolve()),
            "python": sys.version.split()[0],
            "cwd": os.getcwd(),
        },
        "isolation": {
            "temp_root": str(temp_root),
            "operator_workspace_touched": False,
            "operator_password_touched": False,
            "note": (
                "The shipped binary chdirs to %LOCALAPPDATA%\\VGT\\AETHEL "
                "(configureRuntimeWorkingDirectory). LOCALAPPDATA/APPDATA/USERPROFILE/TEMP are "
                "overridden for the child process, so the fresh vgt_workspace (auth seal, vault, "
                "plans) lives inside temp_root. The operator's real workspace and password are "
                "never read or written."
            ),
        },
        "not_tested": [
            "real provider/model inference (no API keys configured in the isolated workspace)",
            "IMAP/mailbox accounts (no credentials; not configured)",
            "hardware-bound features (microphone, speakers/TTS voices, GPU-specific Cesium rendering on WebView2)",
            "non-loopback server setup-token E2E over a network interface (covered by unit tests; this harness binds loopback only by design)",
        ],
    }
    server = None
    proxy = None
    cleanup = {"server": None, "proxy_stopped": False, "temp_removed": False}
    exit_code = 0
    try:
        server = ChildServer(exe, temp_root)
        report["server"] = server.evidence
        server.start()
        server.wait_ready()
        log_text = server.read_logs()
        report["server"]["log_scan"] = scan_log(log_text)
        report["server"]["setup_token_note"] = (
            "Loopback bind (127.0.0.1): prepareServerSetupToken deliberately generates NO token; "
            "setupTokenRequired() is false for loopback peers, so /v1/auth/setup needs no token "
            "from this machine. The token contract for non-loopback binds is unit-tested in "
            "server_setup_token_test.go (403 without/wrong token, 200 with token, cleared after use)."
        )
        runtime_root = report["server"]["log_scan"]["runtime_root"]
        report["isolation"]["runtime_root_from_log"] = runtime_root
        report["isolation"]["runtime_root_in_temp"] = bool(runtime_root) and str(temp_root).lower() in runtime_root.lower()
        report["isolation"]["log_setup_token_found"] = report["server"]["log_scan"]["setup_token_in_log"]
        if not report["isolation"]["runtime_root_in_temp"]:
            raise SystemExit(
                "ABORT: the server is not writing into the temp workspace "
                f"(runtime root: {runtime_root!r}, temp: {temp_root}); refusing to continue."
            )

        password = "Aethel-QA-" + secrets.token_hex(9) + "!x"
        if not args.skip_api:
            report["auth"] = run_api_phase(server, password)
            log(
                "auth: setup=%s login=%s logout_clears=%s csrf=%s unauth_get=%s"
                % (
                    report["auth"]["setup"]["pass"],
                    report["auth"]["login"]["pass"],
                    not (report["auth"]["status_after_logout"]["json"] or {}).get("authenticated", True),
                    report["auth"]["csrf"]["missing_header"]["pass"] and report["auth"]["csrf"]["with_header"]["pass"],
                    report["auth"]["unauthenticated_protected_get"]["pass"],
                )
            )
        else:
            # UI-only mode still needs a configured server and a live session.
            client = ApiClient(server.base)
            client.request("POST", "/v1/auth/setup", {"password": password})
            client.request("POST", "/v1/auth/logout")
            client.request("POST", "/v1/auth/login", {"password": password})
            report["auth"] = {"mode": "ui-only", "session": bool(client.session_cookie())}
        cookie = None
        if not args.skip_ui:
            from run_qa import WEBGL_DISABLE_FLAGS

            client = ApiClient(server.base)
            login = client.request("POST", "/v1/auth/login", {"password": password})
            client.csrf_token = (login.get("json") or {}).get("csrf_token") or ""
            cookie = client.session_cookie()
            if cookie is None:
                raise SystemExit(f"could not obtain a session cookie for the UI phase (login status {login.get('status')})")
            # A fresh isolated workspace has no provider configured; /health then reports
            # SETUP_REQUIRED and the first-run wizard hides the workbench. "local" is the
            # documented local-AI marker: it unlocks the UI without a provider call
            # (validDiscoveryKey rejects it, so no request leaves the machine) and it is
            # written ONLY into the temp workspace config.
            provider_setup = client.request(
                "POST",
                "/v1/setup",
                {"api_key": "local"},
                headers={"X-Aethel-CSRF": client.csrf_token},
            )
            health_after = client.request("GET", "/health")
            report["ui_environment"] = {
                "provider_setup_status": provider_setup.get("status"),
                "provider_setup_json": provider_setup.get("json"),
                "health_after_setup": health_after.get("json"),
                "note": "test-only 'local' marker in the isolated temp workspace; no provider call is made with it",
            }
            baseline = run_ui_variant(server, cookie, "baseline", server.base + "/", out_dir, args.ui_timeout, expected_mode="3d")
            report["ui"] = {"baseline": baseline, "fallback_variant": None, "csp_variants": []}
            if not args.skip_ui_fallback:
                fallback = run_ui_variant(
                    server,
                    cookie,
                    "fallback-webgl-off",
                    server.base + "/",
                    out_dir,
                    args.ui_timeout,
                    extra_flags=list(WEBGL_DISABLE_FLAGS),
                    expected_mode="fallback",
                )
                report["ui"]["fallback_variant"] = fallback
            for index, policy in enumerate(args.csp_variant):
                proxy = CspRewriteProxy(server.base, policy).start()
                label = f"csp-variant-{index + 1}"
                variant = run_ui_variant(server, cookie, label, proxy.base + "/", out_dir, args.ui_timeout, expected_mode="3d")
                variant["csp_policy"] = policy
                report["ui"]["csp_variants"].append(variant)
                proxy.stop()
                proxy = None
                cleanup["proxy_stopped"] = True
            report["ui"]["summary"] = summarize_ui(report["ui"])
        log(f"evidence: {evidence_path}")
    except SystemExit as error:
        report["fatal"] = str(error)
        exit_code = 1
        log(f"FATAL: {error}")
    except Exception as error:  # noqa: BLE001 - always write evidence + clean up
        report["fatal"] = f"{type(error).__name__}: {error}"
        report["traceback"] = traceback.format_exc()[-4000:]
        exit_code = 1
        log(f"FATAL: {error}")
    finally:
        if proxy is not None:
            try:
                proxy.stop()
            except Exception:  # noqa: BLE001
                pass
        if server is not None:
            cleanup["server"] = server.stop()
            report["server"]["log_scan_after_stop"] = scan_log(server.read_logs())
            try:
                (out_dir / f"server_e2e_{stamp}_{args.label}.server.log").write_text(
                    server.read_logs(), encoding="utf-8", errors="replace"
                )
            except Exception:  # noqa: BLE001
                pass
        # Cleanup proof: the child PID must be gone; the temp tree must be removable.
        pid = (cleanup.get("server") or {}).get("pid")
        if pid:
            probe = subprocess.run(
                ["tasklist", "/FI", f"PID eq {pid}", "/FO", "CSV", "/NH"],
                capture_output=True,
                text=True,
                timeout=20,
                check=False,
            )
            cleanup["pid_still_running"] = "AETHEL" in (probe.stdout or "").upper()
        if args.keep_temp:
            cleanup["temp_removed"] = False
            cleanup["temp_kept_at"] = str(temp_root)
        else:
            shutil.rmtree(temp_root, ignore_errors=True)
            cleanup["temp_removed"] = not temp_root.exists()
        report["cleanup"] = cleanup
        report["duration_seconds_unknown_note"] = "wall clock is in generated_at of each phase"
        try:
            evidence_path.write_text(json.dumps(report, indent=2, ensure_ascii=False), encoding="utf-8")
            log(f"wrote {evidence_path}")
        except Exception as error:  # noqa: BLE001
            log(f"could not write evidence: {error}")
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
