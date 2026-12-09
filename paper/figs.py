"""SVG figure helpers for the VIReX white paper. No third-party dependencies.

Every data figure is drawn from numbers recorded in the repository
(docs/phase-1-summary.md, docs/phase2-result.txt, research/chaitanya/research/*.md).
"""
import math
from html import escape

# Colour-blind-safe categorical palette (validated pairs: blue/orange/teal/purple/rose)
C = ["#2B5FB4", "#E0822B", "#2A9D8F", "#7B5EA7", "#C8486B", "#8A8F98"]
INK = "#1F2430"
MUTED = "#5F6673"
GRID = "#E3E6EB"
FONT = "font-family:Helvetica,Arial,sans-serif"


def _fmt(v):
    if abs(v) >= 100 or v == int(v):
        return f"{v:,.0f}"
    if abs(v) >= 10:
        return f"{v:.1f}"
    return f"{v:.2f}".rstrip("0").rstrip(".") if abs(v) < 1 else f"{v:.1f}"


def nice_ticks(lo, hi, n=5):
    if hi == lo:
        hi = lo + 1
    raw = (hi - lo) / n
    mag = 10 ** math.floor(math.log10(raw))
    for m in (1, 2, 2.5, 5, 10):
        if raw <= m * mag:
            step = m * mag
            break
    start = math.floor(lo / step) * step
    ticks = []
    v = start
    while v <= hi + step * 0.001:
        if v >= lo - step * 0.001:
            ticks.append(round(v, 10))
        v += step
    return ticks


class Chart:
    """Cartesian chart with optional log axes."""

    def __init__(self, w=620, h=330, xlabel="", ylabel="", xlog=False, ylog=False,
                 xlim=None, ylim=None, xticks=None, yticks=None, ml=62, mr=20, mt=16, mb=52,
                 xfmt=None, yfmt=None):
        self.w, self.h = w, h
        self.ml, self.mr, self.mt, self.mb = ml, mr, mt, mb
        self.xlabel, self.ylabel = xlabel, ylabel
        self.xlog, self.ylog = xlog, ylog
        self.xlim, self.ylim = xlim, ylim
        self.xticks, self.yticks = xticks, yticks
        self.xfmt = xfmt or _fmt
        self.yfmt = yfmt or _fmt
        self.body = []
        self.legend_items = []

    # coordinate transforms --------------------------------------------------
    def tx(self, x):
        lo, hi = self.xlim
        if self.xlog:
            f = (math.log10(x) - math.log10(lo)) / (math.log10(hi) - math.log10(lo))
        else:
            f = (x - lo) / (hi - lo)
        return self.ml + f * (self.w - self.ml - self.mr)

    def ty(self, y):
        lo, hi = self.ylim
        if self.ylog:
            f = (math.log10(max(y, lo)) - math.log10(lo)) / (math.log10(hi) - math.log10(lo))
        else:
            f = (y - lo) / (hi - lo)
        return self.h - self.mb - f * (self.h - self.mt - self.mb)

    def add(self, s):
        self.body.append(s)

    def legend(self, label, color, dash=None, marker=None):
        self.legend_items.append((label, color, dash, marker))

    def render(self, legend_pos="top"):
        out = []
        w, h = self.w, self.h
        top_pad = 0
        legend_h = 22 if (self.legend_items and legend_pos == "top") else 0
        total_h = h + legend_h
        out.append(f'<svg viewBox="0 0 {w} {total_h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">')
        out.append(f'<g transform="translate(0,{legend_h})">')
        # grid + axes
        xt = self.xticks if self.xticks is not None else nice_ticks(*self.xlim)
        yt = self.yticks if self.yticks is not None else nice_ticks(*self.ylim)
        for v in yt:
            y = self.ty(v)
            out.append(f'<line x1="{self.ml}" x2="{w - self.mr}" y1="{y:.1f}" y2="{y:.1f}" stroke="{GRID}" stroke-width="1"/>')
            out.append(f'<text x="{self.ml - 8}" y="{y + 4:.1f}" text-anchor="end" font-size="11" fill="{MUTED}">{escape(self.yfmt(v))}</text>')
        for v in xt:
            x = self.tx(v)
            out.append(f'<line x1="{x:.1f}" x2="{x:.1f}" y1="{self.mt}" y2="{h - self.mb}" stroke="{GRID}" stroke-width="1"/>')
            out.append(f'<text x="{x:.1f}" y="{h - self.mb + 16}" text-anchor="middle" font-size="11" fill="{MUTED}">{escape(self.xfmt(v))}</text>')
        out.append(f'<line x1="{self.ml}" x2="{w - self.mr}" y1="{h - self.mb}" y2="{h - self.mb}" stroke="{INK}" stroke-width="1.2"/>')
        out.append(f'<line x1="{self.ml}" x2="{self.ml}" y1="{self.mt}" y2="{h - self.mb}" stroke="{INK}" stroke-width="1.2"/>')
        out.extend(self.body)
        out.append(f'<text x="{(self.ml + w - self.mr) / 2:.0f}" y="{h - 10}" text-anchor="middle" font-size="12" fill="{INK}">{escape(self.xlabel)}</text>')
        out.append(f'<text transform="translate(15,{(self.mt + h - self.mb) / 2:.0f}) rotate(-90)" text-anchor="middle" font-size="12" fill="{INK}">{escape(self.ylabel)}</text>')
        out.append('</g>')
        if self.legend_items:
            x = self.ml
            for label, color, dash, marker in self.legend_items:
                if marker:
                    out.append(f'<circle cx="{x + 7}" cy="11" r="4.5" fill="{color}"/>')
                else:
                    d = f' stroke-dasharray="{dash}"' if dash else ''
                    out.append(f'<line x1="{x}" x2="{x + 18}" y1="11" y2="11" stroke="{color}" stroke-width="2.4"{d}/>')
                out.append(f'<text x="{x + 24}" y="15" font-size="11.5" fill="{INK}">{escape(label)}</text>')
                x += 34 + len(label) * 6.3
        out.append('</svg>')
        return "\n".join(out)

    # primitives -------------------------------------------------------------
    def line(self, pts, color, label=None, dash=None, markers=True, labels=None, lab_dy=-9):
        p = " ".join(f"{self.tx(x):.1f},{self.ty(y):.1f}" for x, y in pts)
        d = f' stroke-dasharray="{dash}"' if dash else ''
        self.add(f'<polyline points="{p}" fill="none" stroke="{color}" stroke-width="2.4" stroke-linejoin="round"{d}/>')
        if markers:
            for i, (x, y) in enumerate(pts):
                self.add(f'<circle cx="{self.tx(x):.1f}" cy="{self.ty(y):.1f}" r="3.8" fill="{color}" stroke="#fff" stroke-width="1.2"/>')
                if labels:
                    self.add(f'<text x="{self.tx(x):.1f}" y="{self.ty(y) + lab_dy:.1f}" text-anchor="middle" font-size="10.5" fill="{color}" font-weight="600">{escape(labels[i])}</text>')
        if label:
            self.legend(label, color, dash)

    def hline(self, y, color=MUTED, label=None, dash="5 4"):
        yy = self.ty(y)
        self.add(f'<line x1="{self.ml}" x2="{self.w - self.mr}" y1="{yy:.1f}" y2="{yy:.1f}" stroke="{color}" stroke-width="1.6" stroke-dasharray="{dash}"/>')
        if label:
            self.add(f'<text x="{self.w - self.mr - 4}" y="{yy - 5:.1f}" text-anchor="end" font-size="10.5" fill="{color}">{escape(label)}</text>')

    def text(self, x, y, s, anchor="start", size=11, color=INK, weight="400"):
        self.add(f'<text x="{self.tx(x):.1f}" y="{self.ty(y):.1f}" text-anchor="{anchor}" font-size="{size}" fill="{color}" font-weight="{weight}">{escape(s)}</text>')


def bar_chart(cats, series, ylabel="", w=620, h=330, ylog=False, ylim=None, colors=None, vfmt=None,
              show_vals=True, hline=None, hline_label=None, xlabel="", rotate=False, yfmt=None, mb=None,
              val_size=10):
    """Grouped vertical bars. series = [(name, [values])]."""
    colors = colors or C
    n = len(series)
    allv = [v for _, vs in series for v in vs if v is not None]
    if ylim is None:
        ylim = (0, max(allv) * 1.12) if not ylog else (min(allv) / 2 if min(allv) > 0 else 1, max(allv) * 2.5)
    mb = mb if mb is not None else (74 if rotate else 52)
    ch = Chart(w, h, xlabel, ylabel, ylog=ylog, xlim=(0, len(cats)), ylim=ylim, xticks=[], yticks=None, mb=mb, yfmt=yfmt)
    # redraw x tick labels manually
    gw = (w - ch.ml - ch.mr) / len(cats)
    bw = min(46, gw * 0.78 / n)
    for i, cat in enumerate(cats):
        cx = ch.ml + gw * (i + 0.5)
        if rotate:
            ch.add(f'<text transform="translate({cx:.1f},{h - mb + 14}) rotate(-35)" text-anchor="end" font-size="11" fill="{MUTED}">{escape(cat)}</text>')
        else:
            ch.add(f'<text x="{cx:.1f}" y="{h - mb + 16}" text-anchor="middle" font-size="11" fill="{MUTED}">{escape(cat)}</text>')
        for j, (name, vs) in enumerate(series):
            v = vs[i]
            if v is None:
                continue
            x0 = cx - (n * bw) / 2 + j * bw
            y1 = ch.ty(v)
            y0 = ch.ty(ylim[0]) if ylog else ch.ty(0)
            ch.add(f'<rect x="{x0 + 1:.1f}" y="{y1:.1f}" width="{bw - 2:.1f}" height="{max(y0 - y1, 0):.1f}" rx="2" fill="{colors[j % len(colors)]}"/>')
            if show_vals:
                s = (vfmt or _fmt)(v)
                ch.add(f'<text x="{x0 + bw / 2:.1f}" y="{y1 - 4:.1f}" text-anchor="middle" font-size="{val_size}" fill="{INK}">{escape(s)}</text>')
    if hline is not None:
        ch.hline(hline, label=hline_label)
    if n > 1:
        for j, (name, _) in enumerate(series):
            ch.legend(name, colors[j % len(colors)], marker=True)
    return ch.render()


def hbar_chart(items, xlabel="", w=620, color=C[0], vfmt=None, xlim=None, xlog=False, bar_h=26, colors=None, label_w=190):
    """Horizontal bars. items = [(label, value)]."""
    n = len(items)
    mt, mb, mr = 10, 44, 70
    ml = label_w
    h = mt + mb + n * (bar_h + 8)
    vmax = max(v for _, v in items)
    lo, hi = xlim or ((1, vmax * 3) if xlog else (0, vmax * 1.12))
    out = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']

    def tx(v):
        if xlog:
            f = (math.log10(max(v, lo)) - math.log10(lo)) / (math.log10(hi) - math.log10(lo))
        else:
            f = (v - lo) / (hi - lo)
        return ml + f * (w - ml - mr)

    ticks = ([10 ** k for k in range(int(math.log10(lo)), int(math.ceil(math.log10(hi))) + 1)] if xlog else nice_ticks(lo, hi))
    for t in ticks:
        if lo <= t <= hi:
            x = tx(t)
            out.append(f'<line x1="{x:.1f}" x2="{x:.1f}" y1="{mt}" y2="{h - mb}" stroke="{GRID}"/>')
            out.append(f'<text x="{x:.1f}" y="{h - mb + 15}" text-anchor="middle" font-size="11" fill="{MUTED}">{_fmt(t)}</text>')
    for i, (lab, v) in enumerate(items):
        y = mt + i * (bar_h + 8) + 4
        col = (colors[i] if colors else color)
        out.append(f'<text x="{ml - 10}" y="{y + bar_h / 2 + 4:.1f}" text-anchor="end" font-size="11.5" fill="{INK}">{escape(lab)}</text>')
        out.append(f'<rect x="{ml}" y="{y}" width="{max(tx(v) - ml, 1):.1f}" height="{bar_h}" rx="2" fill="{col}"/>')
        out.append(f'<text x="{tx(v) + 6:.1f}" y="{y + bar_h / 2 + 4:.1f}" font-size="11" fill="{INK}">{escape((vfmt or _fmt)(v))}</text>')
    out.append(f'<line x1="{ml}" x2="{ml}" y1="{mt}" y2="{h - mb}" stroke="{INK}" stroke-width="1.2"/>')
    out.append(f'<text x="{(ml + w - mr) / 2:.0f}" y="{h - 8}" text-anchor="middle" font-size="12" fill="{INK}">{escape(xlabel)}</text>')
    out.append('</svg>')
    return "\n".join(out)


def stacked_hbar(parts, w=620, total_label="", min_label_px=46):
    """One horizontal stacked bar on a log-free share scale; parts = [(label, value, colour)]."""
    tot = sum(v for _, v, _ in parts)
    ml, mr = 10, 10
    bw = w - ml - mr
    h = 170
    out = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']
    x = ml
    y, bh = 36, 44
    callouts = []
    for lab, v, col in parts:
        pw = bw * v / tot
        out.append(f'<rect x="{x:.1f}" y="{y}" width="{max(pw, 1.2):.1f}" height="{bh}" fill="{col}" stroke="#fff" stroke-width="1"/>')
        if pw >= min_label_px:
            out.append(f'<text x="{x + pw / 2:.1f}" y="{y + bh / 2 + 4:.1f}" text-anchor="middle" font-size="11" fill="#fff" font-weight="600">{escape(lab)}</text>')
        else:
            callouts.append((x + pw / 2, lab, col))
        x += pw
    cy = y + bh + 18
    for k, (cx, lab, col) in enumerate(callouts):
        yy = cy + k * 20
        out.append(f'<line x1="{cx:.1f}" x2="{cx:.1f}" y1="{y + bh}" y2="{yy - 8}" stroke="{col}" stroke-width="1.4"/>')
        anchor = "end" if cx > w * 0.6 else "start"
        tx_ = cx - 4 if anchor == "end" else cx + 4
        out.append(f'<text x="{tx_:.1f}" y="{yy}" text-anchor="{anchor}" font-size="11" fill="{INK}">{escape(lab)}</text>')
    out.append(f'<text x="{ml}" y="24" font-size="12" fill="{INK}" font-weight="600">{escape(total_label)}</text>')
    out.append('</svg>')
    return "\n".join(out)


# ---------------------------------------------------------------------------
# Diagrams
# ---------------------------------------------------------------------------

def _box(x, y, w, h, title, sub="", fill="#fff", stroke=C[0], tcol=INK, r=7, tsize=12.5):
    s = f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{r}" fill="{fill}" stroke="{stroke}" stroke-width="1.6"/>'
    if sub:
        s += f'<text x="{x + w / 2}" y="{y + h / 2 - 3}" text-anchor="middle" font-size="{tsize}" font-weight="600" fill="{tcol}">{escape(title)}</text>'
        s += f'<text x="{x + w / 2}" y="{y + h / 2 + 13}" text-anchor="middle" font-size="10.5" fill="{MUTED}">{escape(sub)}</text>'
    else:
        s += f'<text x="{x + w / 2}" y="{y + h / 2 + 4}" text-anchor="middle" font-size="{tsize}" font-weight="600" fill="{tcol}">{escape(title)}</text>'
    return s


def _arrow(x1, y1, x2, y2, col=MUTED, dash=None):
    ang = math.atan2(y2 - y1, x2 - x1)
    ax, ay = x2 - 8 * math.cos(ang), y2 - 8 * math.sin(ang)
    d = f' stroke-dasharray="{dash}"' if dash else ''
    s = f'<line x1="{x1}" y1="{y1}" x2="{ax:.1f}" y2="{ay:.1f}" stroke="{col}" stroke-width="1.8"{d}/>'
    p1 = (x2, y2)
    p2 = (x2 - 9 * math.cos(ang - 0.4), y2 - 9 * math.sin(ang - 0.4))
    p3 = (x2 - 9 * math.cos(ang + 0.4), y2 - 9 * math.sin(ang + 0.4))
    s += f'<polygon points="{p1[0]:.1f},{p1[1]:.1f} {p2[0]:.1f},{p2[1]:.1f} {p3[0]:.1f},{p3[1]:.1f}" fill="{col}"/>'
    return s


def fig_paradigm():
    w, h = 700, 330
    o = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']
    # conventional
    o.append(f'<text x="14" y="22" font-size="13" font-weight="700" fill="{C[1]}">(a) Conventional: analyse per question</text>')
    xs = [14, 170, 326, 482]
    names = [("Question 1", ""), ("Decode + sample", "frames"), ("Vision model", "detect / OCR / VLM"), ("Answer", "understanding discarded")]
    for i, (t, s) in enumerate(names):
        o.append(_box(xs[i], 36, 140, 52, t, s, stroke=C[1]))
        if i:
            o.append(_arrow(xs[i - 1] + 140, 62, xs[i], 62, C[1]))
    o.append(f'<path d="M552 90 C552 120 80 120 84 92" fill="none" stroke="{C[1]}" stroke-width="1.6" stroke-dasharray="5 4"/>')
    o.append(_arrow(84, 106, 84, 92, C[1]))
    o.append(f'<text x="318" y="128" text-anchor="middle" font-size="11" fill="{C[1]}">Question 2, 3, … N repeat the entire pipeline</text>')
    # virex
    o.append(f'<text x="14" y="172" font-size="13" font-weight="700" fill="{C[0]}">(b) VIReX: encode once, ask many times</text>')
    o.append(_box(14, 186, 130, 52, "Video", "mp4 / mkv", stroke=C[0]))
    o.append(_box(190, 186, 150, 52, "Encode once", "pixels + semantics", stroke=C[0], fill="#EAF0FB"))
    o.append(_box(386, 186, 150, 52, ".virex file", "pixel | SVIR | indexes", stroke=C[0], fill="#EAF0FB"))
    o.append(_arrow(144, 212, 190, 212, C[0]))
    o.append(_arrow(340, 212, 386, 212, C[0]))
    o.append(_box(386, 268, 150, 46, "Index lookup", "few facts, with citations", stroke=C[2]))
    o.append(_box(572, 268, 114, 46, "Answer", "timestamps", stroke=C[2]))
    o.append(_box(190, 268, 150, 46, "Question 1 … N", "", stroke=C[2]))
    o.append(_arrow(340, 291, 386, 291, C[2]))
    o.append(_arrow(536, 291, 572, 291, C[2]))
    o.append(_arrow(461, 238, 461, 268, C[0]))
    o.append(f'<text x="560" y="206" font-size="11" fill="{MUTED}">one-time cost</text>')
    o.append(f'<text x="560" y="222" font-size="11" fill="{MUTED}">paid per video</text>')
    o.append('</svg>')
    return "\n".join(o)


def fig_architecture():
    w, h = 700, 470
    o = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']
    o.append(f'<rect x="4" y="4" width="{w - 8}" height="{h - 8}" rx="10" fill="#FAFBFD" stroke="{GRID}"/>')
    # Go core region
    o.append(f'<rect x="14" y="14" width="470" height="440" rx="10" fill="#F2F6FD" stroke="{C[0]}" stroke-dasharray="6 4"/>')
    o.append(f'<text x="26" y="34" font-size="12" font-weight="700" fill="{C[0]}">Go core  (virex-encode)</text>')
    # ML region
    o.append(f'<rect x="504" y="14" width="182" height="300" rx="10" fill="#FDF5EC" stroke="{C[1]}" stroke-dasharray="6 4"/>')
    o.append(f'<text x="516" y="34" font-size="12" font-weight="700" fill="{C[1]}">Docker · Python</text>')
    o.append(_box(30, 50, 140, 48, "Video input", "mp4 / mkv"))
    o.append(_box(30, 126, 140, 48, "Ingest", "ffprobe PTS · RGB24 pipe"))
    o.append(_box(30, 202, 140, 48, "Scheduler", "bounded channels"))
    o.append(_box(30, 278, 140, 48, "Sampler", "scene / N / T seconds"))
    o.append(_arrow(100, 98, 100, 126)); o.append(_arrow(100, 174, 100, 202)); o.append(_arrow(100, 250, 100, 278))
    # pixel path
    o.append(_box(210, 126, 130, 48, "Pixel pipeline", "copy | x264 CRF 18", stroke=C[2]))
    o.append(_arrow(170, 150, 210, 150, C[2]))
    o.append(f'<path d="M100 98 L100 108 L275 108 L275 126" fill="none" stroke="{C[2]}" stroke-width="1.6"/>')
    # analyze
    o.append(_box(210, 278, 140, 48, "semantic/analyze", "parallel · ordered", stroke=C[1]))
    o.append(_arrow(170, 302, 210, 302, C[1]))
    o.append(_box(520, 54, 150, 100, "ObjectDetector", "YOLOv8n  :50051", stroke=C[1], fill="#fff"))
    o.append(_box(520, 178, 150, 100, "TextReader", "EasyOCR  :50052", stroke=C[1], fill="#fff"))
    o.append(_arrow(350, 296, 520, 120, C[1]))
    o.append(_arrow(350, 308, 520, 236, C[1]))
    o.append(f'<text x="436" y="196" font-size="10.5" fill="{C[1]}" transform="rotate(-38 436 196)">gRPC · RGB24</text>')
    # temporal engine
    o.append(_box(210, 356, 140, 48, "Temporal engine", "tracker · rules", stroke=C[3]))
    o.append(_arrow(280, 326, 280, 356, C[3]))
    o.append(_box(30, 356, 140, 48, "SVIR builder", "L0 · L1 · L2 · PixelRef", stroke=C[3]))
    o.append(_arrow(210, 380, 170, 380, C[3]))
    # container
    o.append(_box(380, 356, 90, 48, ".virex", "writer", stroke=C[0], fill="#EAF0FB"))
    o.append(_arrow(100, 404, 100, 430, C[3]));
    o.append(f'<path d="M100 430 L425 430 L425 404" fill="none" stroke="{C[3]}" stroke-width="1.8"/>')
    o.append(_arrow(425, 418, 425, 404, C[3]))
    o.append(f'<path d="M340 174 L340 190 L425 190 L425 356" fill="none" stroke="{C[2]}" stroke-width="1.8"/>')
    o.append(_arrow(425, 340, 425, 356, C[2]))
    o.append(f'<text x="430" y="232" font-size="10.5" fill="{C[2]}">pixel stream</text>')
    o.append(f'<text x="108" y="424" font-size="10.5" fill="{C[3]}">semantic stream</text>')
    # cost log
    o.append(_box(520, 340, 150, 48, "Cost logger", "per-call JSONL (C1)", stroke=C[5]))
    o.append(f'<line x1="350" y1="302" x2="590" y2="340" stroke="{C[5]}" stroke-dasharray="3 4"/>')
    o.append(_box(520, 400, 150, 42, "Decoder · API", "Phase 3 (planned)", stroke=C[5], fill="#F4F5F7"))
    o.append('</svg>')
    return "\n".join(o)


def fig_container(total_mb=17.70, pix=17.19):
    w, h = 700, 440
    o = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']
    x0, bw = 14, 380
    rows = [
        ("HEADER", ["72 B · magic VIRX · version · w×h · timescale", "codec · schema version · CRC32"], "#2B5FB4", 54,
         ["header_crc32 + table_crc32", "guard the front of the file"]),
        ("SECTION TABLE", ["n × 40 B entries · type · layer · flags", "offset · length · crc32 · start · end"], "#4C7BC7", 54,
         ["section_entry_size lets the", "table grow compatibly"]),
        ("PIXEL", ["H.264 Annex B elementary stream", "access-unit delimiter at every frame"], "#2A9D8F", 80,
         [f"≈{pix:.2f} MB on the real", "9.5-minute clip (97 % of file)"]),
        ("SEMANTIC", ["Protobuf SVIR · layer = ALL, or one", "section per layer / time segment"], "#E0822B", 54,
         ["≈0.07 MB for 124 events,", "110 text blocks, 9 scenes"]),
        ("TEMPORAL_INDEX", ["32 B per frame (required, decode order)", "pts · dts · offset · size · key flag"], "#7B5EA7", 54,
         ["13,673 frames × 32 B ≈ 0.44 MB", "binary-searchable by DTS"]),
        ("AUDIO", ["reserved · ADTS AAC · start tick", "rules fixed, not yet written"], "#9CA1AB", 54,
         ["dropped with a warning today", ""]),
        ("METADATA", ["JSON · tool version · config", "models used · pass statistics"], "#6B7280", 54,
         ["", ""]),
    ]
    y = 22
    o.append(f'<text x="{x0}" y="14" font-size="11" fill="{MUTED}">offset 0</text>')
    for name, d, col, hh, ann in rows:
        o.append(f'<rect x="{x0}" y="{y}" width="{bw}" height="{hh}" fill="{col}" stroke="#fff" stroke-width="2"/>')
        o.append(f'<text x="{x0 + 12}" y="{y + 20}" font-size="12.5" font-weight="700" fill="#fff">{name}</text>')
        o.append(f'<text x="{x0 + 12}" y="{y + 36}" font-size="10.5" fill="#fff">{escape(d[0])}</text>')
        o.append(f'<text x="{x0 + 12}" y="{y + 49}" font-size="10.5" fill="#fff">{escape(d[1])}</text>')
        cy = y + hh / 2
        if ann[0]:
            o.append(f'<line x1="{x0 + bw + 6}" x2="{x0 + bw + 20}" y1="{cy}" y2="{cy}" stroke="{MUTED}"/>')
            o.append(f'<text x="{x0 + bw + 26}" y="{cy - 2}" font-size="11" fill="{INK}">{escape(ann[0])}</text>')
            o.append(f'<text x="{x0 + bw + 26}" y="{cy + 12}" font-size="11" fill="{MUTED}">{escape(ann[1])}</text>')
        y += hh
    o.append(f'<text x="{x0}" y="{y + 20}" font-size="11" fill="{MUTED}">Every section is CRC32-checked; unknown section types are skipped via offset/length.</text>')
    o.append(f'<text x="{x0}" y="{y + 36}" font-size="11" fill="{MUTED}">Section heights are schematic, not to scale (see Figure 13 for measured proportions).</text>')
    o.append('</svg>')
    return "\n".join(o)


def fig_layers():
    w, h = 700, 300
    o = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']
    layers = [
        ("L3  Embeddings · captions", "EmbeddingBlock", "reserved (stretch goal, not built)", "#B8BCC5", 0),
        ("L2  Text", "TextBlock (OCR tracks)", "110 blocks on the real clip", C[3], 1),
        ("L1  Events · actions · relations · scenes · temporal", "EventBlock · ActionBlock · RelationBlock · SceneBlock · TemporalBlock", "124 events · 9 scenes · 4 temporal blocks", C[1], 2),
        ("L0  Entities · objects · attributes", "Entity · ObjectBlock · AttributeBlock", "3 entities · 6 object blocks", C[0], 3),
    ]
    for i, (name, blocks, meas, col, lvl) in enumerate(layers):
        y = 18 + i * 62
        wd = 440 + (3 - i) * 0
        o.append(f'<rect x="16" y="{y}" width="430" height="54" rx="6" fill="{col}"/>')
        o.append(f'<text x="30" y="{y + 22}" font-size="12.5" font-weight="700" fill="#fff">{escape(name[:58])}</text>')
        o.append(f'<text x="30" y="{y + 40}" font-size="10.5" fill="#fff" opacity="0.95">{escape(blocks[:74])}</text>')
        o.append(f'<text x="462" y="{y + 31}" font-size="11" fill="{INK}">{escape(meas)}</text>')
    o.append(f'<text x="16" y="{h - 6}" font-size="11" fill="{MUTED}">Every block carries <tspan font-weight="700">layer</tspan> (C3) and <tspan font-weight="700">pixel_ref</tspan> (C4). Decoding L0 alone never reads L1–L3.</text>')
    o.append('</svg>')
    return "\n".join(o)


def fig_rate_accuracy_schematic():
    """Explicitly a protocol schematic, no data."""
    ch = Chart(620, 300, "Semantic stream size (bytes, log)  →", "Answer accuracy  →", xlim=(1, 100), ylim=(0, 1),
               xlog=True, xticks=[], yticks=[], ml=44)
    pts = [(2, 0.18), (8, 0.52), (30, 0.76), (80, 0.86)]
    ch.line(pts, C[0], dash="6 5", markers=False)
    names = ["L0", "L0+L1", "L0+L1+L2", "all layers"]
    for (x, y), n in zip(pts, names):
        ch.add(f'<circle cx="{ch.tx(x):.1f}" cy="{ch.ty(y):.1f}" r="5.5" fill="#fff" stroke="{C[0]}" stroke-width="2"/>')
        ch.add(f'<text x="{ch.tx(x):.1f}" y="{ch.ty(y) + 20:.1f}" text-anchor="middle" font-size="11" fill="{INK}">{n}</text>')
    ch.add(f'<rect x="{ch.tx(60):.1f}" y="{ch.ty(0.97):.1f}" width="14" height="14" fill="{C[1]}" transform="rotate(45 {ch.tx(60) + 7:.1f} {ch.ty(0.97) + 7:.1f})"/>')
    ch.add(f'<text x="{ch.tx(60) - 14:.1f}" y="{ch.ty(0.97) + 12:.1f}" text-anchor="end" font-size="11" fill="{INK}">conventional pipeline (reference point)</text>')
    ch.add(f'<text x="{ch.tx(1.2):.1f}" y="{ch.ty(0.97):.1f}" font-size="11" fill="{C[4]}" font-weight="700">SCHEMATIC — no measured data. Protocol for experiment C3.</text>')
    return ch.render()


def fig_roadmap():
    w, h = 700, 250
    o = [f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" style="{FONT};width:100%;height:auto">']
    rows = [
        ("Phase 1  Foundation", "ingest · schema · container · CLI", 1.0, C[2], "complete · tested"),
        ("Phase 2  Semantic extraction", "gRPC · YOLO/OCR · tracker · rules", 0.85, C[2], "built · real run once · no ground truth"),
        ("Phase 3  Compression · indexes · API", "compact binary · layers · decoder", 0.04, C[5], "stubs only"),
        ("Phase 4  AI · workers · evaluation", "RAG · baseline · C1–C4 experiments", 0.0, C[5], "not started"),
    ]
    for i, (n, sub, frac, col, st) in enumerate(rows):
        y = 18 + i * 56
        o.append(f'<text x="8" y="{y + 14}" font-size="12.5" font-weight="700" fill="{INK}">{n}</text>')
        o.append(f'<text x="8" y="{y + 30}" font-size="10.5" fill="{MUTED}">{sub}</text>')
        o.append(f'<rect x="270" y="{y + 4}" width="260" height="22" rx="4" fill="{GRID}"/>')
        if frac > 0:
            o.append(f'<rect x="270" y="{y + 4}" width="{260 * frac:.0f}" height="22" rx="4" fill="{col}"/>')
        o.append(f'<text x="540" y="{y + 20}" font-size="11" fill="{INK}">{st}</text>')
    o.append('</svg>')
    return "\n".join(o)
