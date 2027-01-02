"""Run python3 scripts/benchmark-charts.py after updating the tables in docs/benchmarks.md."""
from html import escape
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
MEASUREMENTS = (ROOT / "docs/benchmarks.md").read_text()
MARK = (ROOT / "docs/brand/kern-mark-dark.svg").read_text().split("</title>")[1].split("</svg>")[0]
WHITE, MUTED, CYAN = "#f6f8ff", "#b3bfdf", "#57f4ed"
INK = "#090e20"


def table(heading):
    block = MEASUREMENTS.split(f"### {heading}\n", 1)[1].split("</details>", 1)[0]
    rows = [[v.strip().strip("*") for v in line.split("|")[1:-1]]
            for line in block.splitlines() if line.startswith("| ")]
    return rows[0], rows[2:]


def text(x, y, label, size=20, color=WHITE, weight=500, anchor="start"):
    return (f'<text x="{x}" y="{y}" font-size="{size}" fill="{color}" '
            f'font-weight="{weight}" text-anchor="{anchor}">{escape(str(label))}</text>')


def rect(x, y, width, height, fill, radius=0):
    return (f'<rect x="{x}" y="{y}" width="{width:.2f}" height="{height}" '
            f'rx="{radius}" fill="{fill}"/>')


def chart(name, height, title, subtitle, description, contents):
    # A miniature Nightline skyline. Paths and local gradients keep the SVG self-contained.
    top, middle, base = {
        "selfhost": ("#ffeba1", "#ff7390", "#bf49ff"),
        "edit": ("#ffe48b", "#ff7957", "#ff1886"),
        "compile": ("#ffcf97", "#ff5389", "#b82fe2"),
        "runtime": ("#bfffff", "#6aaaff", "#8653ff"),
    }[name]
    svg = f"""<svg xmlns="http://www.w3.org/2000/svg" width="912" height="{height*1.2:g}" viewBox="0 0 760 {height}" role="img" aria-labelledby="title desc">
<title id="title">{escape(title)}</title>
<desc id="desc">{escape(description)}</desc>
<defs>
  <clipPath id="frame"><rect width="760" height="{height}" rx="16"/></clipPath>
  <linearGradient id="sky" x2="0" y2="1"><stop stop-color="#161839"/><stop offset="1" stop-color="#241a48"/></linearGradient>
  <radialGradient id="glow"><stop stop-color="{middle}"/><stop offset=".49" stop-color="{base}" stop-opacity=".5"/><stop offset="1" stop-color="#69178e" stop-opacity="0"/></radialGradient>
  <linearGradient id="sun" x2="0" y2="1"><stop stop-color="{top}"/><stop offset=".5" stop-color="{middle}"/><stop offset="1" stop-color="{base}"/></linearGradient>
  <linearGradient id="teal"><stop stop-color="#229ccc"/><stop offset="1" stop-color="{CYAN}"/></linearGradient>
  <linearGradient id="blue"><stop stop-color="#4755b1"/><stop offset="1" stop-color="#a5aaff"/></linearGradient>
  <clipPath id="bands"><path d="M560 10h130v40H560z M560 52h130v7H560z M560 62h130v6H560z M560 72h130v5H560z M560 82h130v4H560z M560 92h130v3H560z"/></clipPath>
</defs>
<g clip-path="url(#frame)" font-family="Arial, Helvetica, sans-serif" style="font-variant-numeric:tabular-nums">
<rect width="760" height="{height}" fill="{INK}"/>
<rect width="760" height="106" fill="url(#sky)"/>
<ellipse cx="619" cy="80" rx="177" ry="134" fill="url(#glow)"/>
<circle cx="619" cy="64" r="48" fill="url(#sun)" clip-path="url(#bands)"/>
<path fill="#161530" d="M439 106V91h21V75h12v12h15V57h16v27h9V68h19V36h17v48h10V67h17v13h14v10h7v-9h10v10h7v-5h22v-9h8v10h5V65h13v20h8V48h18v26h6V32h10v38h23v36Z"/>
<path fill="{INK}" d="M428 106V99h35V89h16V67h18v27h12V39h7V29h13v10h6v53h12V76h10V57h16v39h8V84h8v13h23v6h15v-8h14v-6h15V73h9V40h15v36h10V56h22V21h6V8h21v72h9V43h18v63Z"/>
<path fill="none" stroke="#6d71c9" stroke-width="1.5" d="M520 29V12m45 45V39m108 1V16m53-8V0m-174 76V61"/>
<path fill="none" stroke="#37dbe5" stroke-width="2" d="M514 46v40m46-25v16m111-32h6m-6 5h6m-6 5h6M718 25v46m-236 1h11"/>
<path fill="none" stroke="#ff478d" stroke-width="2" d="M522 45h9m-9 6h9m-9 6h9m37 9v15M698 60v24m35-70v43M661 77v11"/>
<path fill="none" stroke="#fac4a0" stroke-width="1.5" d="M520 12v4m45 23v3m108-26v4m-92 5h2m102-16h2m-188 9h2m52 6h2m-83 23h2"/>
<path d="M470 106l143-11h14l133 8v3" fill="#37204b"/>
<path d="M467 106l146-11-99 11" fill="#22bbeb"/><path d="M760 106L627 95l90 11" fill="#ff387f"/>
<rect y="106" width="760" height="{height-106}" fill="{INK}"/>
<g transform="translate(26 22) scale(.31)">{MARK}</g>
{text(70, 49, title, 33, WHITE, 700)}
{text(27, 83, subtitle, 19, "#c4ccec")}
{chr(10).join(contents)}
</g>
</svg>
"""
    (ROOT / "docs/images" / f"bench-{name}.svg").write_text(svg)


def bar(x, y, width, label, caption, fraction, kern):
    color = CYAN if kern else WHITE
    return [
        text(x, y, label, 22, color, 700),
        text(x+width, y, caption, 22, color, 700, "end"),
        rect(x, y+9, width, 11, "#222c4b", 3),
        rect(x, y+9, width*fraction, 11, "url(#teal)" if kern else "url(#blue)", 3),
    ]


def selfhost():
    _, rows = table("Comparing the compilers")
    project, pairs, fresh, session, unchanged = rows[0]
    assert project == "Compiler"
    ratio = float(fresh) / float(session)
    items = [text(26, 206, f"{ratio:.2f}×", 67, CYAN, 700),
             text(30, 243, "faster checks", 24, WHITE, 700)]
    for y, label, value in [(149, "Fresh process", fresh),
                            (210, "Edit in kern dev", session),
                            (271, "No further edit", unchanged)]:
        items += bar(277, y, 456, label, value+" ms", float(value)/float(fresh), value != fresh)
    chart("selfhost", 316, "Kern checking Kern", f"M4 Pro   ·   {pairs} edits   ·   median time to reply",
          f"Fresh {fresh} ms, persistent {session} ms, repeated unchanged {unchanged} ms.", items)


def edit():
    _, rows = table("Iterating with an AI coding agent")
    host, task, pairs, fresh, session = rows[0]
    assert task == "Check" and "Linux" in host
    ratio = float(fresh) / float(session)
    items = [text(26, 203, f"{ratio:.2f}×", 70, CYAN, 700),
             text(31, 239, "faster checks", 24, WHITE, 700)]
    items += bar(277, 152, 456, "Fresh CLI", fresh+" ms", 1, False)
    items += bar(277, 219, 456, "Persistent session", session+" ms", 1/ratio, True)
    chart("edit", 274, "Time to check an edit", f"Linux   ·   {pairs} paired edits   ·   20,304 lines",
          f"Median check time fell from {fresh} ms to {session} ms with a persistent Kern session.", items)


def compile_times():
    _, rows = table("Compile times")
    items = [rect(379, 130, 1, 368, "#313858")]
    for col, x, title, limit in [(2, 27, "Debug", 1000), (3, 405, "Release", 18000)]:
        items += [text(x, 153, title, 25, WHITE, 700),
                  text(x+328, 153, f"0 – {limit//1000} s", 20, MUTED, 500, "end")]
        values = sorted((float(r[col].replace(",", "")), r[0]) for r in rows)
        for i, (value, name) in enumerate(values):
            assert 0 < value <= limit
            caption = f"{value:.1f} ms" if value < 1000 else f"{value/1000:.3f} s"
            items += bar(x, 194+56*i, 328, name, caption, value/limit, name == "Kern")
    chart("compile", 522, "Clean build times", "M1 Pro   ·   3 builds   ·   Lower median is better",
          "Debug and release use separate linear scales. Kern led debug builds and Go led release builds.", items)


def runtime():
    header, rows = table("Runtime benchmarks")
    colors = ["#312960", "#424996", "#5367b7", "#82cbdc", CYAN]
    labels = ["< 50%", "50–74%", "75–89%", "90–99%", "100%"]
    short = {"Page frame allocator": "Page frames", "Intrusive run queue": "Run queue",
             "Lock-protected map": "Locked map"}
    items = []
    for i, name in enumerate(header[1:]):
        items.append(text(249+88*i, 147, name, 22, CYAN if i == 0 else WHITE, 700, "middle"))
    for i, (label, *rates) in enumerate(rows):
        y = 162 + 38*i
        items.append(text(26, y+24, short.get(label, label), 20))
        values = list(map(float, rates))
        for j, value in enumerate(values):
            percent = 100 if value == max(values) else min(99, round(100*value/max(values)))
            level = sum(percent >= n for n in [50, 75, 90, 100])
            x = 207 + 88*j
            items += [rect(x, y, 84, 34, colors[level], 5),
                      text(x+42, y+24, f"{percent}%", 22, INK if level >= 3 else WHITE, 700, "middle")]
    for i, (fill, label) in enumerate(zip(colors, labels)):
        x = 40 + 142*i
        items += [rect(x, 681, 20, 20, fill, 4), text(x+30, 698, label, 19, MUTED)]
    chart("runtime", 726, "Release throughput", "M1 Pro   ·   100% = fastest mean in each row",
          "Each row compares six languages over ten rounds. Higher percentages mean more operations per second.", items)


if __name__ == "__main__":
    selfhost()
    edit()
    compile_times()
    runtime()
