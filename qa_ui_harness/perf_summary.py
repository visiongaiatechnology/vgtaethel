#!/usr/bin/env python3
"""Aggregate the before/after performance evidence written by run_qa.py into report tables.

Layout expected under the evidence dir (all written by qa_ui_harness/run_qa.py
`--run-label perf/<phase>/<mode>`):

    <evidence>/<phase>/<mode>/raw/<scenario>_<viewport>.json

`phase` is `before` or `after` (a product change between the two, e.g. the splash
budget), `mode` is `normal`, `fallback` or a `repeat-*` repetition of one of them.
Every JSON is the full case record from run_qa.py; this script reads the boot milestones
and rAF FPS records from it, prints the Markdown tables used by
go-aethel/docs/evidence/qa/PERFORMANCE_REPORT.md, and writes PERF_SUMMARY.json next to
the phase directories.

Every number printed is read from the raw case JSON; the only arithmetic is
before/after deltas and per-phase min/median/max aggregates. Nothing is estimated.
"""
from __future__ import annotations

import argparse
import json
import statistics
import sys
from pathlib import Path

HARNESS_DIR = Path(__file__).resolve().parent
REPO_ROOT = HARNESS_DIR.parent
DEFAULT_PERF_DIR = REPO_ROOT / "go-aethel" / "docs" / "evidence" / "qa" / "perf"

MAIN_MODES = ["normal", "fallback"]
REPEAT_MODES = {"repeat-normal": "normal", "repeat-fallback": "fallback"}
MODE_ORDER = {"normal": 0, "fallback": 1}
VIEWPORT_ORDER = {"desktop": 0, "tablet": 1, "mobile": 2}
SCENARIO_ORDER = {"dashboard": 0, "gw": 1, "shadow": 2}
VIEW_ORDER = {"dashboard": 0, "gw": 1, "shadow": 2}
BOOT_FIELDS = [
    "driver_start_ms",
    "dom_content_loaded_ms",
    "first_paint_ms",
    "first_contentful_paint_ms",
    "splash_ready_ms",
    "click_to_splash_gone_ms",
    "splash_gone_ms",
    "core_view_ms",
    "app_ready_ms",
]


def de(value: float) -> str:
    """Format a number the way the German evidence reports write it (decimal comma)."""
    return f"{value:.1f}".replace(".", ",")


def fmt(value) -> str:
    if value is None:
        return "–"
    if isinstance(value, float):
        return de(value)
    return str(value)


def load_cases(perf_dir: Path, phases: list[str], modes: list[str]) -> list[dict]:
    cases = []
    for phase in phases:
        for mode in modes:
            for path in sorted((perf_dir / phase / mode / "raw").glob("*.json")):
                data = json.loads(path.read_text(encoding="utf-8"))
                cases.append({"phase": phase, "mode": mode, "path": path, "case": data})
    cases.sort(
        key=lambda item: (
            phases.index(item["phase"]),
            MODE_ORDER.get(item["mode"], 99),
            SCENARIO_ORDER.get(item["case"].get("scenario"), 99),
            VIEWPORT_ORDER.get(item["case"].get("viewport"), 99),
        )
    )
    return cases


def summarise(item: dict) -> dict:
    case = item["case"]
    result = case.get("result") or {}
    boot = result.get("boot") or {}
    fps = result.get("fps") or {}
    assertions = result.get("assertions") or []
    return {
        "phase": item["phase"],
        "mode": item["mode"],
        "scenario": case.get("scenario"),
        "viewport": case.get("viewport"),
        "width": case.get("width"),
        "height": case.get("height"),
        "expect": result.get("expect", case.get("expect")),
        "webgl2": (result.get("webgl") or {}).get("webgl2"),
        "harness_error": case.get("harness_error"),
        "assertions_total": len(assertions),
        "assertions_passed": sum(1 for assertion in assertions if assertion.get("ok")),
        "failed_assertions": [assertion.get("name") for assertion in assertions if not assertion.get("ok")],
        "console_errors": len(((case.get("console") or {}).get("errors") or [])),
        "boot": {field: boot.get(field) for field in BOOT_FIELDS},
        "app_container_box_at_driver_start": boot.get("app_container_box_at_driver_start"),
        "navigation": boot.get("navigation"),
        "fps": {
            view: {
                "fps": value.get("fps"),
                "frames": value.get("frames"),
                "span_seconds": value.get("spanSeconds"),
                "duration_ms": value.get("durationMs"),
                "hidden": value.get("hidden"),
                "visibility_state": value.get("visibilityState"),
            }
            for view, value in fps.items()
        },
        "raw": str(item["path"].relative_to(REPO_ROOT)),
    }


def aggregate(rows: list[dict], phases: list[str]) -> dict:
    """min/median/max FPS and boot times per phase/mode; only from the measured rows."""
    aggregates = {}
    for phase in phases:
        for mode in MAIN_MODES:
            mode_rows = [row for row in rows if row["phase"] == phase and row["mode"] == mode]
            if not mode_rows:
                continue
            fps_values = [record["fps"] for row in mode_rows for record in row["fps"].values() if record["fps"] is not None]
            boot_values = [row["boot"]["app_ready_ms"] for row in mode_rows if row["boot"]["app_ready_ms"] is not None]
            aggregates[f"{phase}/{mode}"] = {
                "phase": phase,
                "mode": mode,
                "cases": len(mode_rows),
                "fps_samples": len(fps_values),
                "fps_min": min(fps_values) if fps_values else None,
                "fps_median": statistics.median(fps_values) if fps_values else None,
                "fps_max": max(fps_values) if fps_values else None,
                "fps_below_floor": sum(1 for value in fps_values if value < 30),
                "fps_below_target": sum(1 for value in fps_values if value < 50),
                "app_ready_ms_min": min(boot_values) if boot_values else None,
                "app_ready_ms_median": statistics.median(boot_values) if boot_values else None,
                "app_ready_ms_max": max(boot_values) if boot_values else None,
                "assertions_total": sum(row["assertions_total"] for row in mode_rows),
                "assertions_passed": sum(row["assertions_passed"] for row in mode_rows),
                "console_errors": sum(row["console_errors"] for row in mode_rows),
                "failed_assertions": [name for row in mode_rows for name in row["failed_assertions"]],
            }
    return aggregates


def index_rows(rows: list[dict]) -> dict:
    return {(row["phase"], row["mode"], row["scenario"], row["viewport"]): row for row in rows}


def compare(rows: list[dict], phases: list[str]) -> list[dict]:
    index = index_rows(rows)
    pairs = []
    for mode in MAIN_MODES:
        for scenario in SCENARIO_ORDER:
            for viewport in VIEWPORT_ORDER:
                before = index.get(("before", mode, scenario, viewport))
                after = index.get(("after", mode, scenario, viewport))
                if not before or not after:
                    continue
                pairs.append(
                    {
                        "mode": mode,
                        "scenario": scenario,
                        "viewport": viewport,
                        "before": before["boot"],
                        "after": after["boot"],
                        "before_fps": before["fps"],
                        "after_fps": after["fps"],
                        "app_ready_delta_ms": round(after["boot"]["app_ready_ms"] - before["boot"]["app_ready_ms"], 1),
                        "splash_ready_delta_ms": round(after["boot"]["splash_ready_ms"] - before["boot"]["splash_ready_ms"], 1),
                        "click_to_gone_delta_ms": round(
                            after["boot"]["click_to_splash_gone_ms"] - before["boot"]["click_to_splash_gone_ms"], 1
                        ),
                    }
                )
    return pairs


def variance(rows: list[dict], phases: list[str]) -> list[dict]:
    """Repetition runs: main mode run (first) vs repeat-* run, desktop only."""
    index = index_rows(rows)
    out = []
    for phase in phases:
        for repeat_mode, base_mode in REPEAT_MODES.items():
            for scenario in SCENARIO_ORDER:
                run1 = index.get((phase, base_mode, scenario, "desktop"))
                run2 = index.get((phase, repeat_mode, scenario, "desktop"))
                if not run1 or not run2:
                    continue
                fps1 = list(run1["fps"].values())[0]["fps"] if run1["fps"] else None
                fps2 = list(run2["fps"].values())[0]["fps"] if run2["fps"] else None
                boot1 = run1["boot"]["app_ready_ms"]
                boot2 = run2["boot"]["app_ready_ms"]
                out.append(
                    {
                        "phase": phase,
                        "mode": base_mode,
                        "scenario": scenario,
                        "fps_run1": fps1,
                        "fps_run2": fps2,
                        "fps_delta": round(fps2 - fps1, 1) if (fps1 is not None and fps2 is not None) else None,
                        "app_ready_run1_ms": boot1,
                        "app_ready_run2_ms": boot2,
                        "app_ready_delta_ms": round(boot2 - boot1, 1),
                    }
                )
    return out


def print_tables(rows, aggregates, pairs, repeats) -> None:
    print("## Boot (ms ab navigationStart)")
    print()
    print("| Phase | Modus | Szenario | Viewport | Auflösung | DCL | FCP | Splash bereit | Splash weg | Klick→weg | App bereit | Assertions |")
    print("| --- | --- | --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for row in rows:
        boot = row["boot"]
        print(
            f"| {row['phase']} | {row['mode']} | {row['scenario']} | {row['viewport']} | {row['width']}x{row['height']} "
            f"| {fmt(boot['dom_content_loaded_ms'])} | {fmt(boot['first_contentful_paint_ms'])} "
            f"| {fmt(boot['splash_ready_ms'])} | {fmt(boot['splash_gone_ms'])} "
            f"| {fmt(boot['click_to_splash_gone_ms'])} | {fmt(boot['app_ready_ms'])} "
            f"| {row['assertions_passed']}/{row['assertions_total']} |"
        )
    print()
    print("## rAF-FPS (~2 s)")
    print()
    print("| Phase | Modus | Szenario | Viewport | View | FPS | Frames | Span (s) | Seite sichtbar | Assertions |")
    print("| --- | --- | --- | --- | --- | ---: | ---: | ---: | --- | ---: |")
    for row in rows:
        for view in sorted(row["fps"], key=lambda name: VIEW_ORDER.get(name, 99)):
            record = row["fps"][view]
            print(
                f"| {row['phase']} | {row['mode']} | {row['scenario']} | {row['viewport']} | {view} "
                f"| {fmt(record['fps'])} | {fmt(record['frames'])} | {fmt(record['span_seconds'])} "
                f"| {'nein (hidden)' if record['hidden'] else 'ja'} | {row['assertions_passed']}/{row['assertions_total']} |"
            )
    print()
    print("## Vorher/Nachher Page-Init (DCL/FCP)")
    print()
    print("| Modus | Szenario | Viewport | DCL vorher | nachher | Δ | FCP vorher | nachher | Δ |")
    print("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |")
    for pair in pairs:
        before = pair["before"]
        after = pair["after"]
        print(
            f"| {pair['mode']} | {pair['scenario']} | {pair['viewport']} "
            f"| {fmt(before['dom_content_loaded_ms'])} | {fmt(after['dom_content_loaded_ms'])} "
            f"| {de(round(after['dom_content_loaded_ms'] - before['dom_content_loaded_ms'], 1))} "
            f"| {fmt(before['first_contentful_paint_ms'])} | {fmt(after['first_contentful_paint_ms'])} "
            f"| {de(round(after['first_contentful_paint_ms'] - before['first_contentful_paint_ms'], 1))} |"
        )
    print()
    print("## Vorher/Nachher Splash/Boot (gleiche Szenario/Viewport-Paare)")
    print()
    print("| Modus | Szenario | Viewport | App bereit vorher | nachher | Δ | Splash bereit vorher | nachher | Δ | Klick→weg vorher | nachher | Δ |")
    print("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for pair in pairs:
        print(
            f"| {pair['mode']} | {pair['scenario']} | {pair['viewport']} "
            f"| {fmt(pair['before']['app_ready_ms'])} | {fmt(pair['after']['app_ready_ms'])} | {de(pair['app_ready_delta_ms'])} "
            f"| {fmt(pair['before']['splash_ready_ms'])} | {fmt(pair['after']['splash_ready_ms'])} | {de(pair['splash_ready_delta_ms'])} "
            f"| {fmt(pair['before']['click_to_splash_gone_ms'])} | {fmt(pair['after']['click_to_splash_gone_ms'])} | {de(pair['click_to_gone_delta_ms'])} |"
        )
    print()
    print("## Vorher/Nachher FPS (gleiche Szenario/Viewport-Paare)")
    print()
    print("| Modus | Szenario | Viewport | View | FPS vorher | nachher | Δ |")
    print("| --- | --- | --- | --- | ---: | ---: | ---: |")
    for pair in pairs:
        for view in sorted(pair["before_fps"], key=lambda name: VIEW_ORDER.get(name, 99)):
            if view not in pair["after_fps"]:
                continue
            before_fps = pair["before_fps"][view]["fps"]
            after_fps = pair["after_fps"][view]["fps"]
            print(
                f"| {pair['mode']} | {pair['scenario']} | {pair['viewport']} | {view} "
                f"| {fmt(before_fps)} | {fmt(after_fps)} | {de(round(after_fps - before_fps, 1))} |"
            )
    print()
    print("## Aggregate je Phase/Modus")
    print()
    print("| Phase/Modus | Fälle | FPS min | FPS median | FPS max | <30 | <50 | App bereit min | median | max | Assertions | Console-Errors |")
    print("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    for key, agg in aggregates.items():
        print(
            f"| {key} | {agg['cases']} | {de(agg['fps_min'])} | {de(agg['fps_median'])} | {de(agg['fps_max'])} "
            f"| {agg['fps_below_floor']} | {agg['fps_below_target']} "
            f"| {fmt(agg['app_ready_ms_min'])} | {fmt(agg['app_ready_ms_median'])} | {fmt(agg['app_ready_ms_max'])} "
            f"| {agg['assertions_passed']}/{agg['assertions_total']} | {agg['console_errors']} |"
        )
    for key, agg in aggregates.items():
        if agg["failed_assertions"]:
            print(f"\nFAILED assertions in {key}: {', '.join(agg['failed_assertions'])}")
    print()
    print("## Varianz (Wiederholungsläufe, desktop)")
    print()
    print("| Phase | Modus | Szenario | FPS Lauf 1 | FPS Lauf 2 | Δ FPS | App bereit Lauf 1 | Lauf 2 | Δ ms |")
    print("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |")
    for item in repeats:
        print(
            f"| {item['phase']} | {item['mode']} | {item['scenario']} "
            f"| {fmt(item['fps_run1'])} | {fmt(item['fps_run2'])} | {de(item['fps_delta'])} "
            f"| {fmt(item['app_ready_run1_ms'])} | {fmt(item['app_ready_run2_ms'])} | {de(item['app_ready_delta_ms'])} |"
        )


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--perf-dir", default=str(DEFAULT_PERF_DIR), help="dir with <phase>/<mode>/raw/*.json")
    parser.add_argument("--phases", default="before,after", help="comma separated phase dirs (default: before,after)")
    parser.add_argument("--json-out", default="", help="default: <perf-dir>/PERF_SUMMARY.json")
    args = parser.parse_args()
    perf_dir = Path(args.perf_dir)
    if not perf_dir.is_dir():
        print(f"no evidence dir: {perf_dir}", file=sys.stderr)
        return 2
    phases = [phase.strip() for phase in args.phases.split(",") if phase.strip()]
    items = load_cases(perf_dir, phases, MAIN_MODES + list(REPEAT_MODES))
    if not items:
        print(f"no raw case JSON under {perf_dir}/<phase>/<mode>/raw/", file=sys.stderr)
        return 2
    rows = [summarise(item) for item in items]
    aggregates = aggregate(rows, phases)
    pairs = compare(rows, phases)
    repeats = variance(rows, phases)
    summary = {
        "perf_dir": str(perf_dir),
        "phases": phases,
        "main_modes": MAIN_MODES,
        "cases": rows,
        "aggregates": aggregates,
        "comparison": pairs,
        "repeat_variance": repeats,
    }
    out_path = Path(args.json_out) if args.json_out else perf_dir / "PERF_SUMMARY.json"
    out_path.write_text(json.dumps(summary, indent=2, ensure_ascii=False), encoding="utf-8")
    print_tables(rows, aggregates, pairs, repeats)
    print()
    print(f"[perf_summary] summary: {out_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
