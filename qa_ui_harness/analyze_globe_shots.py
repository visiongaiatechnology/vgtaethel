#!/usr/bin/env python3
"""Quantify the QA globe screenshots (fallback canvas vs Cesium WebGL canvas).

The harness assertions grade the live DOM/canvas API. This tool grades the saved
PNGs: how much of the captured globe area is actually non-black, so "the screenshot
shows the fallback" and "the 3D canvas is black in headless" are measured, not
asserted from memory.

Usage:
    python qa_ui_harness/analyze_globe_shots.py \
        go-aethel/docs/evidence/qa/webgl-off \
        go-aethel/docs/evidence/qa/webgl-on

Writes SHOT_ANALYSIS.json next to the evidence directories' shared parent
(go-aethel/docs/evidence/qa/) and prints a table. Requires Pillow.
"""
from __future__ import annotations

import json
import sys
from pathlib import Path

try:
    from PIL import Image
except ImportError:  # pragma: no cover - evidence tooling only
    raise SystemExit("Pillow is required: python -m pip install Pillow")

LUMA = (0.2126, 0.7152, 0.0722)
THRESHOLD = 10.0  # luma above this counts as "not black"


def stats(path: Path) -> dict:
    with Image.open(path) as image:
        rgb = image.convert("RGB")
        width, height = rgb.size
        raw = rgb.tobytes()
    total = width * height
    luma_sum = 0.0
    not_black = 0
    bright = 0
    colors: set[int] = set()
    for index in range(0, len(raw), 3):
        red, green, blue = raw[index], raw[index + 1], raw[index + 2]
        luma = LUMA[0] * red + LUMA[1] * green + LUMA[2] * blue
        luma_sum += luma
        if luma > THRESHOLD:
            not_black += 1
        if luma > 32:
            bright += 1
        colors.add((red >> 3 << 10) | (green >> 3 << 5) | (blue >> 3))
    return {
        "width": width,
        "height": height,
        "mean_luma": round(luma_sum / total, 2),
        "not_black_fraction": round(not_black / total, 4),
        "bright_fraction": round(bright / total, 4),
        "quantized_colors": len(colors),
    }


def classify(name: str, shot: dict) -> str:
    fraction = shot["not_black_fraction"]
    if "banner" in name:
        return "fallback-banner-visible" if fraction >= 0.05 else "fallback-banner-dark"
    if "globe" in name:
        return "fallback-canvas-visible" if fraction >= 0.10 else "fallback-canvas-dark"
    if "cesium" in name:
        # NOTE: the clip is the composited page region, so GW HUD overlays are included;
        # the mean luma / clean shadow canvas are the meaningful numbers, not the label.
        return "cesium-canvas-near-black" if shot["mean_luma"] < 6 else "cesium-canvas-overlaid-or-dark"
    return "page"


def main() -> int:
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    evidence_root = Path(sys.argv[1]).parent
    rows = []
    for argument in sys.argv[1:]:
        directory = Path(argument)
        for path in sorted(directory.glob("*.png")):
            entry = {"directory": directory.name, "file": path.name, "bytes": path.stat().st_size}
            entry.update(stats(path))
            entry["classification"] = classify(path.name, entry)
            rows.append(entry)
            print(
                f"{directory.name:10s} {path.name:34s} {entry['width']:5d}x{entry['height']:<5d} "
                f"meanLuma={entry['mean_luma']:6.2f} notBlack={entry['not_black_fraction']:.3f} "
                f"bright={entry['bright_fraction']:.3f} colors={entry['quantized_colors']:5d} "
                f"{entry['classification']}"
            )
    output = evidence_root / "SHOT_ANALYSIS.json"
    output.write_text(json.dumps({"threshold_luma": THRESHOLD, "shots": rows}, indent=2, ensure_ascii=False), encoding="utf-8")
    print(f"[analyze] {output}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
