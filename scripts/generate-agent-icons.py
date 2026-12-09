#!/usr/bin/env python3
"""Regenerate the embedded agent icons using Pillow 10+ and resvg 2.6.2."""
import argparse
import concurrent.futures
import csv
import io
from http.client import IncompleteRead
import json
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import time
import urllib.request

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / "internal/core/agent/assets"
LOBE = "https://registry.npmjs.org/@lobehub/icons-static-svg/-/icons-static-svg-1.107.0.tgz"
ATLASKIT = "https://registry.npmjs.org/@atlaskit/logo/-/logo-23.3.3.tgz"
RAW = "https://raw.githubusercontent.com/"
QUALITY = 4
THEMES = {
    "light": ("#f2f2f3", "#22242a"),
    "dark": ("#303035", "#f4f4f5"),
}


def download(url):
    for attempt in range(3):
        try:
            with urllib.request.urlopen(url, timeout=30) as response:
                return response.read()
        except (OSError, IncompleteRead):
            if attempt == 2:
                raise
            time.sleep(attempt + 1)


def in_archive(archive, path):
    with tarfile.open(fileobj=io.BytesIO(archive), mode="r:gz") as tar:
        return tar.extractfile(f"package/{path}").read()


def wordmark_svg(source):
    # Codebuff's compact terminal mark uses solid box characters for its face.
    lines = re.search(r"LOGO_SMALL_CODEBUFF = `\n(.*?)\n`", source, re.S)[1].splitlines()
    cells = []
    for y, line in enumerate(lines):
        for x, cell in enumerate(line):
            if cell == "█":
                cells.append(f'<rect x="{x}" y="{y}" width="1" height="1"/>')
    return f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 17 6">' + "".join(cells) + "</svg>"


def normalize_svg(source, color):
    # The npm collection uses em units and CSS currentColor. Resolve them
    # before rasterization so the output has no stylesheet or font dependency.
    source = re.sub(r'\b(width|height)="1em"', r'\1="24"', source)
    source = source.replace("currentColor", color)
    return source


def rasterize(svg, resvg, scratch):
    source = scratch / "source.svg"
    target = scratch / "render.png"
    source.write_text(svg, encoding="utf-8")
    subprocess.run([resvg, "--width", "384", source, target], check=True)
    with Image.open(target) as img:
        return img.convert("RGBA")


def load_mark(row, theme, fg, sources, resvg, scratch):
    _, _, kind, source, _, style, *_ = row
    data = sources[kind, source]
    if source.endswith(".png"):
        return Image.open(io.BytesIO(data)).convert("RGBA")
    if style == "wordmark":
        svg = wordmark_svg(data.decode())
        svg = svg.replace("<rect ", f'<rect fill="{fg}" ')
    elif kind == "atlaskit":
        svg = json.loads(re.search(r'var svg = (".*?");', data.decode())[1])
        svg = re.sub(r"var\(--[\w-]+,\s*(#[\da-fA-F]+)\)", r"\1", svg)
        svg = svg.replace('<svg height="100%"', '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"')
    else:
        if style == "jcode" and theme == "dark":
            data = sources[kind, source.replace("-mark.svg", "-mark-inverse.svg")]
        svg = data.decode("utf-8-sig")
    return rasterize(normalize_svg(svg, fg), resvg, scratch)


# Marks that ship on their own light plate. The plate is removed so only the
# mark sits on the shared tile; otherwise the tile shows as a dark frame.
PLATED = {"codex-color"}


def strip_plate(mark):
    px = mark.load()
    width, height = mark.size

    def plate(x, y):
        r, g, b, a = px[x, y]
        return a == 0 or min(r, g, b) > 236

    stack = [(x, y) for x in range(width) for y in (0, height - 1)]
    stack += [(x, y) for y in range(height) for x in (0, width - 1)]
    seen = set()
    while stack:
        x, y = stack.pop()
        if (x, y) in seen or not (0 <= x < width and 0 <= y < height) or not plate(x, y):
            continue
        seen.add((x, y))
        r, g, b, _ = px[x, y]
        px[x, y] = (r, g, b, 0)
        stack += [(x + 1, y), (x - 1, y), (x, y + 1), (x, y - 1)]
    return mark


def badge(mark, color, size):
    side = size * QUALITY
    canvas = Image.new("RGBA", (side, side))
    ImageDraw.Draw(canvas).rounded_rectangle((0, 0, side - 1, side - 1), radius=side / 4, fill=color)
    bounds = mark.getbbox(alpha_only=True)
    if bounds is None:
        raise ValueError("source mark rendered transparent")
    mark = mark.crop(bounds)
    inset = round(side * 2 / 3)
    mark.thumbnail((inset, inset), Image.Resampling.LANCZOS)
    # A few official PNGs are smaller than the supersampled tile.
    if max(mark.size) < inset:
        width, height = mark.size
        ratio = inset / max(mark.size)
        mark = mark.resize((round(width * ratio), round(height * ratio)), Image.Resampling.LANCZOS)
    canvas.alpha_composite(mark, ((side - mark.width) // 2, (side - mark.height) // 2))
    return canvas.resize((size, size), Image.Resampling.LANCZOS)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--resvg", default="resvg", help="path to the resvg CLI")
    args = parser.parse_args()
    with (ASSETS / "sources.tsv").open(encoding="utf-8") as file:
        rows = list(csv.reader(file, delimiter="\t"))
    branded = [row for row in rows if row[1]]
    unique = {row[1]: row for row in branded}
    sources = {}
    with concurrent.futures.ThreadPoolExecutor() as pool:
        lobe = pool.submit(download, LOBE)
        atlassian = pool.submit(download, ATLASKIT)
        vendors = {row[3] for row in unique.values() if row[2] == "github"}
        vendors |= {path.replace("-mark.svg", "-mark-inverse.svg") for path in vendors if path.endswith("jcode-mark.svg")}
        pending = {source: pool.submit(download, RAW + source) for source in vendors}
        for row in unique.values():
            _, _, kind, source, *_ = row
            if kind == "lobe":
                sources[kind, source] = in_archive(lobe.result(), "icons/" + source)
            elif kind == "atlaskit":
                sources[kind, source] = in_archive(atlassian.result(), source)
        sources.update({("github", source): fetched.result() for source, fetched in pending.items()})

    with tempfile.TemporaryDirectory() as tmp:
        scratch = Path(tmp)
        output = scratch / "icons"
        output.mkdir()
        for key, row in unique.items():
            for index, (theme, (bg, fg)) in enumerate(THEMES.items()):
                if len(row) > 6 + index:
                    bg = row[6 + index]
                mark = load_mark(row, theme, fg, sources, args.resvg, scratch)
                if key in PLATED:
                    mark = strip_plate(mark)
                for scale in (1, 2, 3):
                    badge(mark, bg, 24 * scale).save(output / f"{key}-{theme}@{scale}x.png", optimize=True)
        (ASSETS / "icons").mkdir(exist_ok=True)
        for old in (ASSETS / "icons").glob("*.png"):
            if not (output / old.name).exists():
                old.unlink()
        for icon in output.iterdir():
            (ASSETS / "icons" / icon.name).write_bytes(icon.read_bytes())

    assignments = [f'\t"{row[0]}": "{row[1]}",' for row in branded]
    generated = ASSETS.parent / "icons_catalog.go"
    generated.write_text(
        "// Code generated by scripts/generate-agent-icons.py. DO NOT EDIT.\n"
        "\npackage agent\n\nvar iconAssets = map[ID]string{\n"
        + "\n".join(assignments) + "\n}\n", encoding="utf-8"
    )
    subprocess.run(["gofmt", "-w", generated], check=True)


if __name__ == "__main__":
    main()
