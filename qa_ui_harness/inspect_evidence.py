#!/usr/bin/env python3
"""Read back AETHEL QA evidence: globe-fallback assertions, FPS and console.

Usage:
    python qa_ui_harness/inspect_evidence.py go-aethel/docs/evidence/qa/webgl-off/raw/gw_desktop.json
    python qa_ui_harness/inspect_evidence.py go-aethel/docs/evidence/qa/webgl-off/QA_HARNESS_RESULT.json

The harness itself only records; this viewer prints the parts the fallback/FPS
report depends on so the numbers are transcribed from the JSON, never invented.
"""
from __future__ import annotations

import json
import sys
from pathlib import Path


def show_case(case: dict) -> None:
    result = case.get("result") or {}
    print(f"case {case.get('scenario')} @ {case.get('viewport')} expect={case.get('expect')} url={case.get('url')}")
    print(f"  inner={case.get('inner')} qa_done={case.get('qa_done')} harness_error={case.get('harness_error')}")
    print(f"  webgl={result.get('webgl')}")
    print(f"  globe={json.dumps(result.get('globe'), ensure_ascii=False)}")
    print(f"  fps={json.dumps(result.get('fps'), ensure_ascii=False)}")
    print(f"  screenshot={json.dumps(case.get('screenshot'), ensure_ascii=False)}")
    print(f"  globe_screenshot={json.dumps(case.get('globe_screenshot'), ensure_ascii=False)}")
    print(f"  banner_screenshot={json.dumps(case.get('banner_screenshot'), ensure_ascii=False)}")
    print(f"  cesium_screenshot={json.dumps(case.get('cesium_screenshot'), ensure_ascii=False)}")
    console = case.get("console") or {}
    print(f"  page errors={result.get('errors')} fatal={result.get('fatal')}")
    for entry in console.get("errors") or []:
        print(f"  console[{entry.get('type')}] {entry.get('text', '')[:320]}")
    print("  globe/fps/uncaught assertions:")
    for assertion in result.get("assertions") or []:
        name = assertion.get("name", "")
        if any(token in name for token in ("globe", "fps", "uncaught", "evidence")):
            flag = "PASS" if assertion.get("ok") else "FAIL"
            print(f"    {flag} {name} | {assertion.get('detail', '')[:260]}")


def show_result(result: dict) -> None:
    print(f"run label={result.get('run_label')!r} expect={result.get('expect')!r} chrome_flags={result.get('chrome_flags')}")
    print(f"assertions {result.get('assertions_passed')}/{result.get('assertions_total')} failed={result.get('assertions_failed')} defects={len(result.get('defects') or [])}")
    print(f"webgl rows={json.dumps(result.get('webgl'), ensure_ascii=False)}")
    print("fps table:")
    for row in result.get("fps") or []:
        print(
            f"  {row['scenario']:8s} {row['viewport']:8s} view={row['view']:7s} mode={row['mode']:8s} "
            f"fps={row['fps']:>6} frames={row['frames']:>4} span={row['span_seconds']}s"
        )
    print("globe table:")
    for row in result.get("globe") or []:
        canvas = row.get("can_draw") or {}
        print(
            f"  {row['scenario']:8s} {row['viewport']:8s} expect={row['expect']:8s} mounted={row['mounted']} "
            f"visible={row['visible']} rect={row.get('rect')} banner={row.get('banner')!r} "
            f"reason={(row.get('reason') or '')[:90]!r} paint={canvas.get('paintRatio')} luma={canvas.get('averageLuma')} "
            f"cesiumWidget={row.get('cesium_widget')} occlusion={json.dumps(row.get('occlusion'), ensure_ascii=False)} "
            f"bannerLayout={row.get('banner_layout')!r} compact={row.get('compact')}"
        )
        print(f"           shot={row.get('globe_screenshot')}")
    print("failed assertions:")
    for failure in result.get("failed_assertions") or []:
        print(f"  FAIL {failure['scenario']}@{failure['viewport']} {failure['name']} | {failure['detail'][:240]}")
    uncaught = result.get("uncaught_exceptions") or []
    print(f"uncaught exceptions={len(uncaught)}")
    for entry in uncaught[:20]:
        print(f"  {entry['scenario']}@{entry['viewport']} {entry['text'][:240]}")
    errors = result.get("console_errors") or []
    print(f"console errors={len(errors)}")
    for entry in errors[:24]:
        print(f"  {entry['scenario']}@{entry['viewport']} [{entry['type']}] {entry['text'][:240]}")


def main() -> int:
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    for argument in sys.argv[1:]:
        path = Path(argument)
        payload = json.loads(path.read_text(encoding="utf-8"))
        print(f"===== {path}")
        if "cases" in payload:
            show_result(payload)
        else:
            show_case(payload)
        print()
    return 0


if __name__ == "__main__":
    sys.exit(main())
