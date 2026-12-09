"""Builds paper/VIReX-whitepaper.html from measured project data.

Run:  python paper/build_paper.py
Then: msedge --headless --print-to-pdf=paper/VIReX-whitepaper.pdf paper/VIReX-whitepaper.html
"""
import os
import re
import sys

sys.path.insert(0, os.path.dirname(__file__))
from figs import *  # noqa

HERE = os.path.dirname(os.path.abspath(__file__))

# --------------------------------------------------------------------------
# Measured data (source in comments). Nothing below is invented.
# --------------------------------------------------------------------------
# docs/phase2-result.txt (real 9.5-minute clip, Apple-silicon laptop, CPU containers)
RUN = dict(duration=569.708, frames=13673, sampled=574, elapsed=82.18, src_mb=17.16, pix_mb=17.19,
           virex_mb=17.70, det_calls=574, ocr_calls=22, ocr_reused=552, sem_pass=81.93, acc_model=312.5,
           det_mean=460.18, det_med=271.93, det_p95=1344.11, ocr_mean=2906.81, ocr_med=2751.91, ocr_p95=3744.32,
           bytes=1647820800)
EVENTS = [("text_appeared", 107), ("scene_changed", 8), ("text_changed", 3), ("clock_appeared", 1),
          ("clock_disappeared", 1), ("frisbee_entered", 1), ("frisbee_left", 1), ("kite_entered", 1), ("kite_left", 1)]
SVIR = [("text blocks", 110), ("events", 124), ("scenes", 9), ("temporal blocks", 4), ("object blocks", 6),
        ("entities", 3), ("attributes", 3), ("actions", 0), ("relations", 0)]

# derived
idx_mb = RUN["frames"] * 32 / 1e6                     # temporal index, 32 B per frame
overhead_mb = RUN["virex_mb"] - RUN["pix_mb"]         # everything that is not pixels
sem_mb = overhead_mb - idx_mb                         # semantic + metadata + header/table (rounded inputs)
rtf = RUN["sem_pass"] / RUN["duration"]
ocr_with = RUN["ocr_calls"] * RUN["ocr_mean"] / 1000
ocr_without = RUN["sampled"] * RUN["ocr_mean"] / 1000
det_total = RUN["det_calls"] * RUN["det_mean"] / 1000
E = RUN["elapsed"]
QV = 0.05  # ASSUMED index-lookup cost per question, seconds (Phase 3 not built); see Section 10.6

FIG_ORDER = ["paradigm", "arch", "container", "layers", "frames", "vfr", "rd", "preset", "gop", "p1size", "p1time",
             "latency", "ocrreuse", "composition", "events", "svir", "breakeven", "costn", "rateacc", "roadmap"]
FIGNUM = {k: i + 1 for i, k in enumerate(FIG_ORDER)}
FIGS = {}


def fig(key, svg, caption, note=""):
    n = FIGNUM[key]
    nt = f'<div class="fnote">{note}</div>' if note else ""
    FIGS[key] = (f'<figure id="fig-{key}"><div class="figbox">{svg}</div>'
                 f'<figcaption>Figure {n}: {caption}</figcaption>{nt}</figure>')


# ---------------------------------------------------------------- figures
fig("paradigm", fig_paradigm(),
    "The paradigm shift. (a) A conventional pipeline pays the vision cost again for every question and discards what it learned. "
    "(b) VIReX pays once at encode time and answers later questions from an index inside the file.")
fig("arch", fig_architecture(),
    "Implemented encoder architecture (Phases 1–2). The Go core owns timing, sampling, tracking and the container; "
    "perception runs in swappable Python containers reached over gRPC. The pixel and semantic paths run concurrently and meet in the writer. "
    "The decoder and API (dashed grey) are specified but not yet built.")
fig("container", fig_container(RUN["virex_mb"], RUN["pix_mb"]),
    "The <code>.virex</code> v0.1 container. A fixed 72-byte header and a section table at the front let a reader reach any section "
    "with one small read; each section is independently CRC32-checked.")
fig("layers", fig_layers(),
    "Scalable semantic layers (contribution C3). Layers map one-to-one onto section-table layer ids, so a reader may open only the layers a question needs. "
    "Counts are from the real-clip run in Section 10.")

c = bar_chart(["360p (640×360)", "720p (1280×720)"], [("raw RGB24", [396, 98]), ("JPEG q:v 2", [162, 44]), ("PNG", [95, 17])],
              ylabel="Frames per second (higher is better)", w=620, h=310, colors=[C[0], C[1], C[4]])
fig("frames", c, "Throughput of frame transport formats from an FFmpeg pipe into Go (300 frames per clip, single run, Windows 10). "
    "Raw RGB24 is 2.4× faster than JPEG at 360p and 2.2× at 720p, and ≈6× faster than PNG at 720p. "
    "Pipe volume tells the other side: 829 MB (RGB) vs 41.6 MB (JPEG) for the 720p clip.",
    "Source: research note 2026-10-01-frames-pipe-and-pts. Single runs on a shared laptop; ratios matter more than absolute values.")

ch = Chart(620, 290, "Frame index", "Presentation time (s)", xlim=(0, 4), ylim=(0, 0.22), xticks=[0, 1, 2, 3, 4], yticks=[0, 0.05, 0.1, 0.15, 0.2],
           yfmt=lambda v: f"{v:.2f}")
real = [(0, 0), (1, 0.0333), (2, 0.0667), (3, 0.1333), (4, 0.2)]
naive = [(0, 0), (1, 0.0333), (2, 0.0667), (3, 0.1), (4, 0.1333)]
ch.line(real, C[0], "True PTS from container packets", labels=["", "33", "67", "133", "200 ms"], lab_dy=-10)
ch.line(naive, C[1], "frame / fps (incorrect for VFR)", dash="6 4", labels=["", "", "", "100", "133 ms"], lab_dy=18)
ch.text(1.0, 0.185, "At frame 4 the naive clock is 67 ms early:", size=11)
ch.text(1.0, 0.168, "every semantic timestamp would drift against the pixels.", size=11)
fig("vfr", ch.render(), "Why timestamps come from packet PTS, not frame number ÷ fps. On a variable-frame-rate clip (c05, gaps of 33–100 ms) the naive clock diverges after the first dropped frame.",
    "Source: research note 2026-10-01-frames-pipe-and-pts, §4.2 (c05: r_frame_rate reports 30/1 although avg_frame_rate is 540/23).")

# RD curves: size as % of source vs PSNR
srcs = {"c01 mandelbrot 720p": 19.77, "c03 life 360p": 11.39, "c02 testsrc2 360p": 2.14}
crf = {"c01 mandelbrot 720p": [(18, 12.14, .9941, 44.27), (20, 9.95, .9927, 42.50), (23, 7.21, .9896, 39.93), (28, 3.44, .9795, 35.62)],
       "c03 life 360p": [(18, 8.33, .9903, 40.75), (20, 7.21, .9861, 38.86), (23, 5.76, .9766, 36.13), (28, 3.49, .9447, 31.36)],
       "c02 testsrc2 360p": [(18, 1.49, .9981, 48.97), (20, 1.29, .9973, 47.14), (23, 1.01, .9951, 44.18), (28, 0.56, .9868, 39.41)]}
ch = Chart(620, 340, "Encoded size (% of source file)", "PSNR vs. source (dB)", xlim=(0, 70), ylim=(30, 50), xticks=[0, 10, 20, 30, 40, 50, 60, 70],
           yticks=[30, 35, 40, 45, 50])
for i, (name, rows) in enumerate(crf.items()):
    pts = [(r[1] / srcs[name] * 100, r[3]) for r in rows]
    ch.line(pts, C[i], name, labels=[f"CRF {r[0]}" for r in rows] if i == 0 else None, lab_dy=-9)
ch.hline(40, color=C[4], label="≈40 dB: hard to distinguish by eye", dash="4 4")
fig("rd", ch.render(), "Rate–distortion behaviour of the pixel stream under libx264 (preset medium, GOP 60). "
    "Each curve is one test clip at CRF 18, 20, 23, 28. CRF 18 was chosen because every clip held PSNR ≥ 40.7 dB and SSIM ≥ 0.990.",
    "Source: research note 2026-10-01-keyframes-and-x264-settings, §4.4. Reference clips are synthetic and already H.264 (CRF 12), so absolute sizes are not representative of camera footage.")

pre_t = {"ultrafast": [2.8, 1.7, 0.5], "veryfast": [5.6, 2.2, 0.9], "medium": [13.8, 7.0, 1.4], "slow": [21.8, 7.6, 2.0]}
pre_s = {"ultrafast": [17.55, 10.65, 2.43], "veryfast": [6.11, 5.11, 0.93], "medium": [7.21, 5.76, 1.01], "slow": [7.10, 5.74, 0.97]}
rel = {p: [pre_s[p][k] / pre_s["medium"][k] * 100 for k in range(3)] for p in pre_s}
a = bar_chart(["ultrafast", "veryfast", "medium", "slow"], [("c01 720p", [pre_t[p][0] for p in pre_t]), ("c03 360p", [pre_t[p][1] for p in pre_t]), ("c02 360p", [pre_t[p][2] for p in pre_t])],
              ylabel="Encode time (s)", w=620, h=250, colors=[C[0], C[1], C[2]], val_size=9)
b = bar_chart(["ultrafast", "veryfast", "medium", "slow"], [("c01 720p", [rel[p][0] for p in rel]), ("c03 360p", [rel[p][1] for p in rel]), ("c02 360p", [rel[p][2] for p in rel])],
              ylabel="File size (% of preset medium)", w=620, h=250, colors=[C[0], C[1], C[2]], hline=100, vfmt=lambda v: f"{v:.0f}", val_size=9)
fig("preset", f'<div>{a}</div><div style="height:6pt"></div><div>{b}</div>',
    "Encoder preset sweep at CRF 23. Top: time. Bottom: size relative to <code>medium</code>. <code>slow</code> buys only 1–4 % size for 1.4–1.6× the time; "
    "<code>ultrafast</code> inflates files up to 2.4× and <code>veryfast</code> shrinks them while lowering quality, so a default of <code>medium</code> keeps comparisons fair.",
    "Source: research note 2026-10-01-keyframes-and-x264-settings, preset sweep. Single runs on a busy laptop; timings are indicative.")

gop = {"c01 720p": [7.53, 7.21, 7.08], "c03 360p": [6.01, 5.76, 5.66], "c02 360p": [1.05, 1.01, 0.99]}
ch = Chart(620, 290, "GOP length (frames between key frames, log scale)", "Size relative to GOP 250 (%)", xlog=True, xlim=(20, 400), ylim=(98, 108),
           xticks=[30, 60, 250], yticks=[98, 100, 102, 104, 106, 108])
for i, (name, v) in enumerate(gop.items()):
    ch.line([(30, v[0] / v[2] * 100), (60, v[1] / v[2] * 100), (250, 100)], C[i], name)
fig("gop", ch.render(), "Key-frame spacing versus file size. Going from one key frame per ≈1 s (GOP 30) to one per ≈8 s (GOP 250) changes size by at most 6.4 %, "
    "so a 2-second GOP gives cheap random access.",
    "Source: research note 2026-10-01-keyframes-and-x264-settings, GOP sweep (CRF 23, preset medium, 10 s clips at 30 fps).")

p1 = ["c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08"]
p1_pct = [61, 70, 73, 77, 73, 67, 67, 157]
fig("p1size", bar_chart(p1, [("re-encode (CRF 18) size as % of source", p1_pct)], ylabel="% of source file size", w=620, h=290, colors=[C[0]],
                        hline=100, vfmt=lambda v: f"{v:.0f}%"),
    "Phase 1 re-encode mode on eight synthetic clips (c01 mandelbrot … c08 static). The pixel stream is 61–77 % of the source on seven clips. "
    "The outlier c08 is an almost-empty 15 KB clip where fixed container cost dominates.",
    "These are <b>not</b> compression results: the sources are already H.264. Copy mode is bit-identical to the source (SSIM = 1) and adds ≈8 KB of container overhead.")

copy_t = [4.4, 1.4, 2.6, 1.9, 1.3, 1.5, 4.1, 1.3]
re_t = [18.9, 7.5, 7.8, 5.5, 3.2, 3.9, 19.2, 2.5]
fig("p1time", bar_chart(p1, [("copy", copy_t), ("re-encode", re_t)], ylabel="Encode wall time (s)", w=620, h=290, colors=[C[2], C[1]], val_size=9),
    "Encode time by pixel mode. Copy mode is 2–5× faster than re-encoding because it reuses the source's coded frames; "
    "its cost is dominated by the sampling pass that decodes the video once more (92 of 94 s on the real clip).",
    "Single runs per cell; Phase 1 summary warns that c02's 7.5 s re-encode is an outlier (the same encode took 1.4 s inside the experiment).")

# latency
ch = Chart(620, 330, "", "Per-request latency (ms, log scale)", ylog=True, xlim=(0, 2), ylim=(50, 8000), xticks=[], yticks=[100, 1000, 5000])
# draw two range glyphs
for k, (lab, med, mean, p95, col, n) in enumerate([("Object detector\n(YOLOv8n, n = 574)", RUN["det_med"], RUN["det_mean"], RUN["det_p95"], C[0], 574),
                                                     ("Text reader\n(EasyOCR, n = 22)", RUN["ocr_med"], RUN["ocr_mean"], RUN["ocr_p95"], C[1], 22)]):
    cx = ch.tx(0.5 + k)
    ch.add(f'<line x1="{cx:.1f}" x2="{cx:.1f}" y1="{ch.ty(med):.1f}" y2="{ch.ty(p95):.1f}" stroke="{col}" stroke-width="3"/>')
    ch.add(f'<rect x="{cx - 36:.1f}" y="{ch.ty(med) - 0.5:.1f}" width="72" height="3" fill="{col}"/>')
    ch.add(f'<rect x="{cx - 36:.1f}" y="{ch.ty(p95) - 1.5:.1f}" width="72" height="3" fill="{col}"/>')
    ch.add(f'<circle cx="{cx:.1f}" cy="{ch.ty(mean):.1f}" r="6" fill="#fff" stroke="{col}" stroke-width="2.5"/>')
    ch.add(f'<text x="{cx + 46:.1f}" y="{ch.ty(p95) + 4:.1f}" font-size="11" fill="{INK}">p95  {p95:,.0f}</text>')
    ch.add(f'<text x="{cx + 46:.1f}" y="{ch.ty(mean) + 4:.1f}" font-size="11" fill="{INK}">mean {mean:,.0f}</text>')
    ch.add(f'<text x="{cx + 46:.1f}" y="{ch.ty(med) + 14:.1f}" font-size="11" fill="{INK}">median {med:,.0f}</text>')
    l1, l2 = lab.split("\n")
    ch.add(f'<text x="{cx:.1f}" y="{ch.h - ch.mb + 18}" text-anchor="middle" font-size="12" fill="{INK}" font-weight="600">{l1}</text>')
    ch.add(f'<text x="{cx:.1f}" y="{ch.h - ch.mb + 33}" text-anchor="middle" font-size="11" fill="{MUTED}">{l2}</text>')
ch.hline(95.28, color=C[0], label="", dash="2 4")
ch.add(f'<text x="{ch.ml + 8}" y="{ch.ty(95.28) - 5:.1f}" font-size="10.5" fill="{C[0]}">single-image inference on the service: 95 ms</text>')
ch.hline(721.32, color=C[1], label="", dash="2 4")
ch.add(f'<text x="{ch.ml + 8}" y="{ch.ty(721.32) - 5:.1f}" font-size="10.5" fill="{C[1]}">single-image OCR inference: 721 ms (no text returned)</text>')
fig("latency", ch.render(), "Request latency of the two ML containers on the real clip (median–p95 bar, mean as open circle). "
    "The detector's mean (460 ms) is 4.8× its isolated inference time (95 ms) and its p95 is 14× larger, which points to queueing: "
    "each model is serialised inside its container while four client workers submit concurrently.",
    "Source: docs/phase2-result.txt. The queueing explanation is a hypothesis consistent with the numbers; it was not isolated experimentally. OCR n = 22 is small.")

fig("ocrreuse", bar_chart(["With static-frame reuse\n(measured: 22 OCR calls)", "Without reuse\n(extrapolated: 574 calls)"], [("detector", [det_total, det_total]), ("OCR", [ocr_with, ocr_without])],
                          ylabel="Accumulated model time (s)", w=620, h=320, colors=[C[0], C[1]], vfmt=lambda v: f"{v:,.0f}").replace("\n", " "),
    f"Effect of the static-frame OCR reuse rule. Only 22 of 574 sampled frames (3.8 %) needed OCR; 552 reused the previous reading. "
    f"OCR work falls from ≈{ocr_without:,.0f} s to ≈{ocr_with:,.0f} s (26×) and total model work from ≈{det_total + ocr_without:,.0f} s to ≈{det_total + ocr_with:,.0f} s (5.9×).",
    "The “without reuse” bar is computed as 574 × the measured mean OCR latency (2.91 s); it was <b>not run</b>. Computed totals (≈328 s) differ from the reported accumulated model time (312.5 s) by 5 % because mean latencies are rounded and OCR frames were 22 of 574.")

# composition
parts = [("pixel stream 17.19 MB (97.1 %)", RUN["pix_mb"], C[2]), ("temporal index ≈ 0.44 MB (2.5 %)", idx_mb, C[3]),
         ("semantic + metadata + header ≈ 0.07 MB (0.4 %)", max(sem_mb, 0.03), C[1])]
fig("composition", stacked_hbar(parts, total_label=f"Composition of the 17.70 MB .virex produced from the real 9.5-minute clip", min_label_px=60),
    "Where the bytes go. The semantic stream (3 entities, 110 text blocks, 124 events, 9 scenes) is under half a percent of the file; "
    "the per-frame temporal index, which enables frame-accurate seeking and exact timestamp reconstruction, costs five times more.",
    "Pixel size is the measured 17.19 MB; index = 13,673 frames × 32 B; semantic ≈ remainder of the rounded 17.70 MB total (±0.01 MB). This is Protobuf, not yet the Phase 3 compact encoding.")

fig("events", hbar_chart(sorted(EVENTS, key=lambda x: -x[1]), xlabel="Events (log scale)", xlog=True, xlim=(0.7, 400), colors=[C[3]] + [C[1]] * 1 + [C[3]] + [C[0]] * 6),
    "Event types emitted on the real clip (124 total). Text events (107 appeared, 3 changed) and 8 scene cuts dominate; "
    "six object events come from three detections on slide imagery.",
    "Object events (frisbee, clock, kite) require visual verification: they are likely false positives of a COCO-80 detector applied to slide graphics (Section 11).")

fig("svir", hbar_chart(sorted([s for s in SVIR], key=lambda x: -x[1]), xlabel="Records in the SVIR document", color=C[0], xlim=(0, 140), vfmt=lambda v: f"{v:.0f}"),
    "Contents of the SVIR document generated from the real clip. No actions, relations or person tracks were emitted because no person was detected.",
    "Source: docs/phase2-result.txt. A JSON-level check confirmed every box lies inside the normalised [0,1] frame.")

# break-even
fs = [0.02, 0.05, 0.10, 0.25, 0.5, 1.0]
ns = [E / (f * RUN["sem_pass"] - QV) for f in fs]
ch = Chart(620, 320, "Fraction f of the video the baseline must re-analyse per question (log)", "Break-even N* (questions, log)", xlog=True, ylog=True,
           xlim=(0.015, 1.3), ylim=(0.8, 100), xticks=[0.02, 0.05, 0.1, 0.25, 0.5, 1.0], yticks=[1, 2, 5, 10, 20, 50, 100],
           xfmt=lambda v: f"{v:g}")
ch.line(list(zip(fs, ns)), C[0], labels=[f"{n:.1f}" for n in ns], lab_dy=-10)
ch.hline(1, color=C[4], label="N* = 1: encode-once always wins", dash="4 4")
fig("breakeven", ch.render(), "Amortised-cost model (C1): the number of questions N* after which encode-once beats per-question re-analysis, "
    "as a function of how much of the video the baseline must analyse for each question. "
    f"With the measured encode cost E = {E:.1f} s and an assumed index-lookup cost of {QV:.2f} s, N* = E / (f·{RUN['sem_pass']:.1f} s − {QV:.2f} s).",
    "<b>Model, not measurement.</b> E and the 81.9 s full-pass time are measured; the baseline’s per-question analysis fraction f and the lookup cost are parameters. "
    "LLM time and tokens are excluded. Validation against a real baseline is Phase 4 work.")

ch = Chart(620, 320, "Number of questions N", "Cumulative cost (s)", xlim=(0, 30), ylim=(0, 650), xticks=[0, 5, 10, 15, 20, 25, 30], yticks=[0, 100, 200, 300, 400, 500, 600])
xs_ = list(range(0, 31))
ch.line([(n, E + QV * n) for n in (0, 30)], C[0], "VIReX: E + N·q_v", markers=False)
ch.line([(n, 0.25 * RUN["sem_pass"] * n) for n in (0, 30)], C[1], "baseline, f = 0.25", markers=False)
ch.line([(n, 0.05 * RUN["sem_pass"] * n) for n in (0, 30)], C[2], "baseline, f = 0.05", markers=False)
for f_, col in ((0.25, C[1]), (0.05, C[2])):
    nstar = E / (f_ * RUN["sem_pass"] - QV)
    ch.add(f'<circle cx="{ch.tx(nstar):.1f}" cy="{ch.ty(E + QV * nstar):.1f}" r="5.5" fill="#fff" stroke="{col}" stroke-width="2.5"/>')
    ch.add(f'<text x="{ch.tx(nstar) + 9:.1f}" y="{ch.ty(E + QV * nstar) + 16:.1f}" font-size="11" fill="{INK}">N* ≈ {nstar:.1f}</text>')
fig("costn", ch.render(), "Cumulative cost versus number of questions. The encode-once line starts higher (the one-time encode) but is almost flat; "
    "break-even occurs after ≈4 questions when the baseline re-analyses a quarter of the video and ≈20 questions when it re-analyses 5 %.",
    "Same model and caveats as Figure 17. This is the figure C1 will replace with measured N = 1, 5, 10, 25, 50 query sequences.")

fig("rateacc", fig_rate_accuracy_schematic(), "Protocol for the headline experiment (C3): answer accuracy as a function of the bytes of semantic layers decoded, with the conventional pipeline as a reference point. "
    "No accuracy data exist yet; this figure fixes the axes and the layer sets that Phase 4 will measure.",
    "Schematic only. Curve shape is illustrative and carries no information.")
fig("roadmap", fig_roadmap(), "Implementation status as of this report. The foundation and extraction stages are implemented; compression, indexing, the decoder API and the end-to-end evaluation are specified but not yet built.")

# --------------------------------------------------------------------------
# Body
# --------------------------------------------------------------------------
BODY = r"""
<h2 class="abs">Abstract</h2>
<section class="abstract">
<p>Video is stored as pixels, yet a growing share of its consumers are machines. Every question an AI system asks about a video typically re-decodes frames, re-runs vision models and then discards what it learned, so cost grows linearly with the number of questions. This report presents <b>VIReX</b>, a codec-style container that follows an <i>encode once, ask many times</i> principle. At encode time VIReX runs perception once and stores the result as a compact, layered, timestamp-aligned <b>semantic stream</b> (entities, text, events, relations and scenes) inside the same file as an ordinary H.264 pixel stream, together with a per-frame temporal index and CRC-checked sections. Every semantic fact carries a pointer to the pixels that support it, so an answer can always be verified against the source frames.</p>
<p>We describe the container format, the SVIR semantic schema, the ingestion and timing pipeline, a Go&nbsp;⇄&nbsp;Python gRPC contract for containerised detectors and OCR, and a rule-based temporal engine that turns noisy, irregularly sampled detections into persistent entities and events. We evaluate the implemented foundation and extraction stages on eight synthetic clips and one real 9.5-minute presentation video. On the real clip the semantic pass runs at <b>0.14× real time</b> on a CPU laptop; a static-frame rule removes <b>96 % of OCR calls</b> (≈26× less OCR work); and the entire semantic stream occupies <b>≈0.4 % of the file</b> while the per-frame index that enables exact seeking costs 2.5 %. We formalise an amortised-cost model for break-even analysis, a scalable-layer rate–accuracy protocol and a grounded-fallback policy.</p>
<p><b>Scope of the evidence.</b> Detection accuracy, tracking quality, question-answering accuracy and the comparison with a conventional pipeline have <i>not</i> yet been measured; the semantic compression, index, decoder and API stages are specified but unbuilt. We state these limits explicitly throughout and mark every figure as measured, derived, or schematic.</p>
<p class="kw"><b>Keywords:</b> semantic video compression · queryable video · video containers · scene graphs · video retrieval · amortised inference cost · grounded retrieval · multimodal systems</p>
</section>

<section class="keypoints">
<h3>Key results at a glance</h3>
<div class="kpis">
<div class="kpi"><div class="v">0.14×</div><div class="l">real-time factor of the semantic pass<br>(82 s for 9.5 min of video, CPU)</div></div>
<div class="kpi"><div class="v">96 %</div><div class="l">OCR calls avoided by the static-frame rule<br>(552 of 574 sampled frames reused)</div></div>
<div class="kpi"><div class="v">≈0.4 %</div><div class="l">of the file is semantic data<br>(index adds 2.5 %, pixels 97 %)</div></div>
<div class="kpi"><div class="v">1 : 1</div><div class="l">pixel fidelity in copy mode<br>(per-frame hash identical to source)</div></div>
<div class="kpi"><div class="v">≈4 – 20</div><div class="l">questions to break even in the cost model<br>(re-analysing 25 % – 5 % of the video)</div></div>
</div>
</section>

<h2>1&nbsp;&nbsp;Introduction</h2>
<h3>1.1&nbsp;&nbsp;The problem</h3>
<p>When an LLM or analytics agent is asked about a video, the usual recipe is to decode the file, sample frames, run a vision model (or a multimodal LLM) on them, answer, and throw the intermediate understanding away. A second question repeats the entire procedure. The consequences are structural, not incidental:</p>
<table class="t">
<tr><th>Pain point</th><th>Why it hurts</th></tr>
<tr><td><b>Repeated cost</b></td><td>Every question re-pays decoding and inference. A 30-minute video sampled at 2 fps is ≈3,600 frames; the project notes cite published comparisons in which dense methods consume millions of visual tokens per video [<a href="#r8">8</a>].</td></tr>
<tr><td><b>Latency</b></td><td>Answers wait on frame decoding and model inference at query time.</td></tr>
<tr><td><b>Lossy sampling</b></td><td>Uniform sampling can miss short events, small text and fast actions, and the loss differs per question.</td></tr>
<tr><td><b>No random access to meaning</b></td><td>A player can seek to 12:40, but the file cannot answer “when did the slide title change?”.</td></tr>
<tr><td><b>Non-portable understanding</b></td><td>Extracted metadata lives in a vendor database, outside any format, and is orphaned if the file moves.</td></tr>
</table>
[[F:paradigm]]
<h3>1.2&nbsp;&nbsp;Thesis</h3>
<p>Perception should be treated as an <i>encoding</i> step. Just as a conventional codec spends computation once to make pixels cheap to store and play, a semantic codec should spend computation once to make <i>meaning</i> cheap to store and query. The result is a file that is still a normal playable video but additionally <i>knows what is in it</i>, answers questions through indexes rather than frame re-analysis, and cites the timestamps and pixel regions behind every answer.</p>
<h3>1.3&nbsp;&nbsp;Contributions</h3>
<p>The work is organised around a <b>semantic rate–distortion</b> view: <i>rate</i> is the number of bytes in the semantic stream plus index, and <i>distortion</i> is the accuracy lost relative to analysing the full-resolution pixels. Four contributions carry the framework; the third column states what this report supplies.</p>
<table class="t">
<tr><th style="width:5%">ID</th><th style="width:36%">Contribution</th><th>Status in this report</th></tr>
<tr><td><b>C1</b></td><td><b>Amortised-cost model.</b> The number of questions N* at which encode-once beats re-analysis per question.</td><td>Model formalised; encode cost and per-call logging measured; baseline and validation <i>pending</i> (Section 10.6).</td></tr>
<tr><td><b>C2</b></td><td><b>Multi-query benchmark.</b> Many questions per video with full cost accounting (tokens, latency, bytes).</td><td>Question and ground-truth formats fixed; clips, labels and scoring <i>pending</i>.</td></tr>
<tr><td><b>C3</b></td><td><b>Scalable semantic layers.</b> L0 entities, L1 events/relations, L2 text, L3 embeddings, each independently decodable.</td><td>Schema, per-layer section ids and validation <i>built</i>; layer-wise rate table and accuracy curve <i>pending</i> (Phase 3–4).</td></tr>
<tr><td><b>C4</b></td><td><b>Grounded fallback.</b> Every fact points at its pixels so an agent can verify it or fetch the real frame.</td><td><code>PixelRef</code> on every block, enforced by validation, preserved through track merging; fallback policy designed, <i>not yet measured</i>.</td></tr>
</table>
<p>Beyond C1–C4, the report contributes (i) a concrete, versioned container format with a frame-accurate index; (ii) a swappable, containerised perception contract with explicit failure semantics; (iii) a deterministic, reproducible rule-based temporal engine designed for the irregular sampling that semantic pipelines produce; and (iv) an honest account of what the first end-to-end run did and did not show.</p>
<h3>1.4&nbsp;&nbsp;Organisation</h3>
<p>Section 2 positions the work. Sections 3–5 present design principles, the architecture and the container. Section 6 defines SVIR. Sections 7–9 cover the pixel pipeline, perception services and temporal engine. Section 10 reports experiments. Sections 11–13 discuss limitations, the roadmap and conclusions. Appendices give reproduction commands, the configuration and a glossary.</p>

<h2>2&nbsp;&nbsp;Background and Related Work</h2>
<p>The individual ingredients of VIReX exist in the literature; the contribution lies in their integration as a persistent, indexed, random-access container with a decoder interface and a cost-aware evaluation. The review below is a first pass compiled for this project and should be extended with a systematic search before novelty claims are made in a submission (search keywords are listed in Appendix D).</p>
<table class="t">
<tr><th style="width:21%">Area</th><th style="width:43%">Representative work</th><th>Relation to VIReX</th></tr>
<tr><td><b>Compressed scene graphs for video LLMs</b></td><td>CSGCoT represents a video with <i>Key-SG</i> and <i>Delta-SG</i> scene graphs modelled on key and delta frames, reporting comparable accuracy with &gt;62 % lower latency on hour-long videos [<a href="#r1">1</a>].</td><td>The nearest idea. It is an answering <i>method</i>; VIReX makes the representation a persistent container with sections, indexes and a decoder. VIReX’s <code>TemporalBlock</code> KEY/DELTA design follows it and adds relation-id lists.</td></tr>
<tr><td><b>Semantic event graphs</b></td><td>Video → symbols → graphs → language for long-form QA [<a href="#r2">2</a>].</td><td>Same philosophy as a research pipeline; no container, random access or API.</td></tr>
<tr><td><b>Structured memory for long video</b></td><td>Mind Palace [<a href="#r3">3</a>], VideoAgent [<a href="#r4">4</a>], VideoARM [<a href="#r5">5</a>].</td><td>Memory is built at analysis time inside a model pipeline; VIReX bakes it into the file at encode time.</td></tr>
<tr><td><b>Video coding for machines</b></td><td>MPEG VCM / FCM compress intermediate neural features for machine tasks [<a href="#r6">6</a>].</td><td>Optimises feature bitrate for a downstream task; does not store human-readable, queryable semantics with an index.</td></tr>
<tr><td><b>Content description standards</b></td><td>MPEG-7 descriptors and description schemes [<a href="#r12">12</a>].</td><td>Informs time ranges and hierarchy; XML weight and a large descriptor library were rejected for a compact binary design.</td></tr>
<tr><td><b>Video databases and indexing</b></td><td>Object/OCR/face indexing and metadata databases [<a href="#r7">7</a>].</td><td>Metadata lives in an <i>external</i> database; VIReX stores it <i>in the container</i> with CRC-checked sections.</td></tr>
<tr><td><b>Long-video token efficiency</b></td><td>Learnable retrieval [<a href="#r8">8</a>]; adaptive key-frame selection [<a href="#r9">9</a>].</td><td>Select frames <i>per query</i>; VIReX precomputes meaning once. These are the natural baselines for Phase 4.</td></tr>
<tr><td><b>Annotation schemas</b></td><td>Visual Genome [<a href="#r13">13</a>], AVA [<a href="#r14">14</a>], COCO [<a href="#r15">15</a>].</td><td>Source of attributes, subject–predicate–object relations, persistent person ids and normalised boxes in SVIR (Section 6).</td></tr>
</table>
<h3>2.1&nbsp;&nbsp;Where the gap lies</h3>
<p>No surveyed work combines all of: (1) a <i>file format</i> holding pixels and semantics; (2) a compact binary semantic encoding with reported sizes; (3) built-in temporal, entity and text indexes; (4) a decoder and API that serve citable answers; and (5) an end-to-end comparison with a frame-sampling pipeline on storage, latency, tokens and accuracy. Each exists somewhere; the integrated, open, codec-style treatment is the intended contribution. We deliberately do <b>not</b> claim to be first to use scene graphs or structured memory for video LLMs, nor the first video indexing system.</p>

<h2>3&nbsp;&nbsp;Design Principles</h2>
<ol class="tight">
<li><b>Encode once, ask many times.</b> Move cost from query time to encode time and report the break-even honestly rather than assuming a win.</li>
<li><b>Time is exact.</b> Semantic times are integer ticks of the container’s <code>timescale</code>, equal to the pixel stream’s own ticks. Floating-point seconds cannot represent every frame time (1/30000 s = 33.3667 ms is not a whole number of microseconds) and are never stored.</li>
<li><b>Pixels stay.</b> The pixel stream is kept intact, so semantics are a <i>cache of understanding</i>, not a replacement for evidence. A wrong detector can always be checked against the frames.</li>
<li><b>Ground every claim.</b> Every block carries a <code>PixelRef</code> (time span, optional frame id, optional box). A block without one is invalid.</li>
<li><b>Layers are first-class.</b> Semantics are split into layers that are stored, indexed and decoded independently, so rate can be traded against accuracy per question type.</li>
<li><b>Fail loudly.</b> A silently incomplete semantic stream is worse than a failed encode; by default one failed frame aborts the run.</li>
<li><b>Evolve additively.</b> Containers and schemas grow only by adding fields and sections; readers skip what they do not know. A freeze test enforces this.</li>
<li><b>Models are replaceable.</b> Perception is reached through a typed contract; swapping a model is an environment change, not a code change.</li>
</ol>

<h2>4&nbsp;&nbsp;System Architecture</h2>
<p>The encoder has two concurrent halves that meet in the container writer (Figure [[R:arch]]). The <b>pixel half</b> turns the source into a playable H.264 stream with exact timestamps. The <b>semantic half</b> samples frames, sends them to containerised models, and converts detections into a time-aligned graph. They run in parallel and share a bounded-memory scheduler, so memory is set by buffer sizes and not by video length.</p>
[[F:arch]]
<table class="t">
<tr><th style="width:21%">Component</th><th style="width:36%">Responsibility</th><th>Notable behaviour</th></tr>
<tr><td><code>codec/encoder</code></td><td>FFmpeg ingestion; frames as raw RGB24 plus true PTS/DTS/key flags from <code>ffprobe</code> packets.</td><td>Never derives time from <code>frame ÷ fps</code>; handles variable frame rate and negative first DTS.</td></tr>
<tr><td><code>codec/scheduler</code></td><td>Bounded channels and back-pressure.</td><td>Memory is constant in video length (8 frames of 720p ≈ 22 MB).</td></tr>
<tr><td><code>codec/sampler</code></td><td>Chooses frames for semantic analysis: every N frames, every T seconds, or on scene change.</td><td>Histogram + mean-absolute-difference cut detector with minimum and maximum gap.</td></tr>
<tr><td><code>codec/pixel</code></td><td>Pixel stream: stream copy or libx264 re-encode.</td><td><code>auto</code> picks copy for 8-bit yuv420p H.264, which is lossless relative to the source.</td></tr>
<tr><td><code>semantic/*</code></td><td>gRPC clients, parallel ordered analysis, OCR reuse.</td><td>Retries only transient errors; per-attempt timeouts; fail-fast when a container is down.</td></tr>
<tr><td><code>temporal/*</code></td><td>Tracker, text tracker, rule engine, graph/SVIR builder.</td><td>Deterministic: identical input produces a byte-identical SVIR.</td></tr>
<tr><td><code>codec/container</code></td><td>Writer, reader, index, CRC.</td><td>Reader reaches the semantic section by reading &lt;10 % of the pixel section’s size (tested).</td></tr>
<tr><td><code>cost</code></td><td>JSONL cost log.</td><td>One record per stage and per ML call, with model name and version (C1).</td></tr>
</table>
<p>The implementation is ≈13.7 k lines of Go and a small Python service, with 122 Go test functions and 14 Python tests; the proto contracts are versioned in <code>proto/ml/v1</code> and <code>svir/schema</code>.</p>

<h2>5&nbsp;&nbsp;The VIReX Container</h2>
<h3>5.1&nbsp;&nbsp;Design decision: custom container versus MP4 extension</h3>
<p>ISO BMFF (MP4) and Matroska both separate a media-data region from an index that locates it [<a href="#r16">16</a>, <a href="#r17">17</a>], and a BMFF file may carry application data in <code>uuid</code> boxes (as C2PA does [<a href="#r18">18</a>]). However, the C2PA experience also shows that “the specification allows an extension” does not mean every player tolerates it: some browsers fail on unknown top-level boxes. VIReX needs first-class sections for semantics, indexes and per-section integrity with a <code>layer</code> field, which would have to be forced into MP4’s track and metadata model. We therefore chose a <b>custom <code>.virex</code> container</b> that carries a normal H.264 stream, and plan a separate <code>virex-export</code> to produce an MP4 for ordinary players.</p>
<table class="t">
<tr><th>Requirement</th><th>MP4 (ISO BMFF)</th><th>Matroska</th><th>VIReX</th></tr>
<tr><td>Identification</td><td><code>ftyp</code></td><td>EBML header</td><td><code>VIRX</code> magic</td></tr>
<tr><td>Structure</td><td>Nested boxes</td><td>EBML elements</td><td>Fixed header + section table</td></tr>
<tr><td>Seek index</td><td><code>stts</code>/<code>stss</code> sample tables</td><td><code>Cues</code></td><td>Required per-frame TEMPORAL_INDEX</td></tr>
<tr><td>Custom semantic stream</td><td>Possible (box fitting, player-compat risk)</td><td>Possible</td><td>Native</td></tr>
<tr><td>Per-section CRC32 and layer id</td><td>Not core</td><td>Partial</td><td>Explicit</td></tr>
</table>
[[F:container]]
<h3>5.2&nbsp;&nbsp;Layout</h3>
<p>All integers are little-endian; all offsets are absolute. The 72-byte header (Figure [[R:container]]) carries the format version, <code>min_reader</code> version, geometry, <code>timescale</code>, duration, pixel-codec id (H.264, H.265 or AV1 ids are reserved), schema version, and CRCs of the header and section table. Each 40-byte section entry holds <code>type</code>, <code>layer</code>, flags (bit 0: zstd), <code>offset</code>, <code>length</code>, <code>crc32</code> and a <code>[start,end]</code> tick range. Several sections may share a type and layer, which lets semantic data be stored as <b>time segments</b>: a query for minute 30 reads one small segment with its own CRC instead of the whole stream.</p>
<table class="t">
<tr><th style="width:20%">Section type</th><th>Content (v0.1)</th></tr>
<tr><td>PIXEL (1)</td><td>H.264 Annex B elementary stream with an access-unit delimiter at every frame, so frame boundaries are findable without a decoder.</td></tr>
<tr><td>SEMANTIC (2)</td><td>Protobuf SVIR document; may be empty (valid). One section with layer <code>ALL</code>, or one per layer / time segment.</td></tr>
<tr><td>TEMPORAL_INDEX (3)</td><td>Required, per-frame, decode order, 32-byte records <code>(pts, dts, offset, size, flags)</code>.</td></tr>
<tr><td>METADATA (4)</td><td>JSON: tool version, configuration, models used, pass statistics.</td></tr>
<tr><td>AUDIO (5)</td><td>Reserved. Rules fixed (ADTS AAC, start tick); not yet written, audio is dropped with a warning.</td></tr>
</table>
<h3>5.3&nbsp;&nbsp;Why the per-frame temporal index is required</h3>
<p>An Annex B stream has no timestamps and no index: seeking means scanning from the start, and a variable-frame-rate stream cannot be rebuilt from a nominal fps. An early review of the draft container found that its temporal index was optional and undefined, semantic data was a single blob, and only H.264 had an id. Four changes followed: a required 32-byte-per-frame index in decode order (≈3.5 MB per hour at 30 fps); a time range on every table entry; codec ids for H.265 and AV1; and tick-based timestamps with DTS so the original timing can be rebuilt exactly. <code>FrameAt(pts)</code> performs a binary search on DTS followed by a bounded scan of at most 32 frames (the reorder limit). Because FFmpeg cannot accept per-frame timestamps for a raw Annex B pipe, the decoder writes the MP4 itself in Go from the PIXEL section and the index; for every test clip <code>ffprobe</code> reports identical <code>pts</code>, <code>dts</code> and key flags for source and decoded file, and per-frame pixel hashes match.</p>
<h3>5.4&nbsp;&nbsp;Integrity and versioning</h3>
<p>Every section has a CRC32 (IEEE); the table and header each have one too. CRC32 detects accidental corruption only; tamper protection would be a separate hash or signature section. The Go standard library uses hardware CRC paths (CLMUL/SSE4.2), so checksum cost is not a concern. Readers must: (1) skip unknown section types; (2) accept compatible changes (new sections, header flags or Protobuf fields) under a minor-version bump; (3) refuse a file when their version is below <code>min_reader</code>; and (4) use <code>header_size</code> and <code>section_entry_size</code> rather than constants, so headers and entries may grow.</p>

<h2>6&nbsp;&nbsp;SVIR: the Semantic Video Intermediate Representation</h2>
<p>SVIR is a Protobuf schema (v0.1) whose blocks are aligned to the container’s timescale and organised in four layers (Figure [[R:layers]]).</p>
[[F:layers]]
<table class="t">
<tr><th style="width:17%">Message</th><th style="width:7%">Layer</th><th>Fields (besides <code>layer</code> and <code>pixel_ref</code>)</th></tr>
<tr><td><code>Entity</code></td><td>L0</td><td>id, type, first_seen, last_seen</td></tr>
<tr><td><code>ObjectBlock</code></td><td>L0</td><td>entity_id, class, bbox, confidence, timestamp</td></tr>
<tr><td><code>AttributeBlock</code></td><td>L0</td><td>entity_id, key, value, interval, confidence</td></tr>
<tr><td><code>EventBlock</code></td><td>L1</td><td>type, start, end, entity_ids, region, confidence</td></tr>
<tr><td><code>ActionBlock</code></td><td>L1</td><td>subject_id, action, start, end, confidence</td></tr>
<tr><td><code>RelationBlock</code></td><td>L1</td><td>id, subject_id, relation, object_id, start, end, confidence</td></tr>
<tr><td><code>SceneBlock</code></td><td>L1</td><td>label, context, start, end</td></tr>
<tr><td><code>TemporalBlock</code></td><td>L1</td><td>kind (KEY|DELTA), t_start, t_end, base_t, active/added/removed entity ids and relation ids</td></tr>
<tr><td><code>TextBlock</code></td><td>L2</td><td>content, bbox, confidence, timestamp</td></tr>
<tr><td><code>EmbeddingBlock</code></td><td>L3</td><td>model, vector, caption, timestamp (reserved)</td></tr>
</table>
<h3>6.1&nbsp;&nbsp;Conventions</h3>
<ul class="tight">
<li><b>Common field numbers.</b> <code>layer = 14</code> and <code>pixel_ref = 15</code> in every block; block-specific fields use 1–13, so later additions never collide.</li>
<li><b>Normalised boxes</b> in [0,1] with a top-left origin make blocks resolution-independent.</li>
<li><b>Optional presence</b> on <code>confidence</code> and <code>frame_id</code> distinguishes “unknown” from 0.</li>
<li><b>Validation</b> (<code>schema.Validate</code>) rejects a block without layer or pixel_ref, <code>t_start &gt; t_end</code>, out-of-range boxes or confidences, and dangling entity or relation ids.</li>
</ul>
<h3>6.2&nbsp;&nbsp;Influences</h3>
<p>A comparison with MPEG-7, Visual Genome, COCO, AVA and Key-SG/Delta-SG shaped the schema. Visual Genome contributed attributes and subject–predicate–object relations with ids; AVA contributed one action per person per time with a persistent person id and normalised boxes; CSGCoT contributed key/delta states, which VIReX extends with relation id lists. Three gaps in the first draft were closed because of the survey: <code>AttributeBlock</code>, <code>RelationBlock.id</code> and relation lists in <code>TemporalBlock</code>. Deliberately not copied: XML and the MPEG-7 descriptor library (too heavy), segmentation masks (large, not needed yet), WordNet synsets (a Phase 3 dictionary concern) and floating-point seconds.</p>
<h3>6.3&nbsp;&nbsp;Safe evolution</h3>
<p>Schema changes follow Protobuf wire rules, enforced by a freeze test (<code>TestSchemaOnlyGrows</code>) that records every field number, type and enum value and fails if any line changes or disappears. Adding fields, messages and enum values is safe (old readers keep unknown fields; tested). Changing a field number or type, reusing a removed number, or changing the meaning of a value is never allowed.</p>

<h2>7&nbsp;&nbsp;Pixel Pipeline and Ingestion</h2>
<p>The pixel pipeline is deliberately conventional: the contribution is the semantic layer, and writing a pixel codec is out of scope. Three experiments fixed its defaults.</p>
<h3>7.1&nbsp;&nbsp;Frame transport: raw RGB wins inside the process</h3>
<p>Raw RGB24 over an FFmpeg pipe was the fastest and simplest format (Figure [[R:frames]]). JPEG needs frame framing and is lossy; the first benchmark failed at frame 26 of the 720p clip with <code>missing SOI marker</code> when decoding straight from the pipe, and was fixed by scanning for the end-of-image marker <code>FF D9</code> (safe because <code>FF</code> inside entropy-coded data is stuffed as <code>FF 00</code>). PNG was ≈6× slower than RGB at 720p. The policy is therefore RGB24 inside the process and JPEG (or PNG when small text must stay exact) only for sampled frames sent over a network. A second pitfall: a program must never stop reading the pipe on error, or FFmpeg blocks on a full pipe — the pipeline drains stdout before waiting.</p>
[[F:frames]]
<h3>7.2&nbsp;&nbsp;Exact timestamps</h3>
<p>Frame times come from packet <code>pts</code>, <code>dts</code> and key flags obtained with <code>ffprobe -show_entries packet=pts,dts,size,pos,flags</code>, mapped to frames by sorted order. On the variable-frame-rate test clip, <code>r_frame_rate</code> reports 30/1 and is wrong, <code>avg_frame_rate</code> is 540/23, and the true gaps range from 33 to 100 ms (Figure [[R:vfr]]). A re-encode also moved a 3-second start offset to zero until the pipeline added the source’s first-PTS back; Matroska stores no or partial DTS, which is synthesised from PTS order.</p>
[[F:vfr]]
<h3>7.3&nbsp;&nbsp;Encoder defaults</h3>
<p>The defaults were chosen by sweeping CRF, preset and GOP on three clips with SSIM [<a href="#r19">19</a>] and PSNR measured against the source (Figures [[R:rd]]–[[R:gop]]). <b>CRF 18</b> kept SSIM ≥ 0.990 and PSNR ≥ 40.7 dB on every clip at 60–75 % of the already-compressed source’s size; CRF 23 dropped SSIM to 0.977 on the crisp-pattern clip. <b>Preset medium</b> was kept because <code>slow</code> gains only 1–4 % size for 1.4–1.6× time and the fast presets change the size/quality balance so that comparisons at one CRF become unfair. A <b>2-second GOP</b> costs ≈6 % size against a 250-frame GOP and gives frequent random-access points; the encoder adds scene-cut key frames on top.</p>
[[F:rd]]
[[F:preset]]
[[F:gop]]
<p>When the source is already 8-bit yuv420p H.264, <b>copy mode</b> keeps the source’s coded frames: pixels and timestamps are identical, SSIM is exactly 1, and the cost is the ≈8 KB container overhead. This is the default for such sources. It also means that the Phase 1 size figures (Figures [[R:p1size]], [[R:p1time]]) are not compression results and should not be quoted as such.</p>

<h2>8&nbsp;&nbsp;Semantic Extraction Services</h2>
<h3>8.1&nbsp;&nbsp;Containerised perception behind a typed contract</h3>
<p>Perception runs in Python containers reached over gRPC [<a href="#r20">20</a>]. Two services are defined in <code>proto/ml/v1/ml.proto</code>: <code>ObjectDetector</code> (<code>Detect</code>, <code>Info</code>) and <code>TextReader</code> (<code>Read</code>, <code>Info</code>). One image is started twice with a different <code>VIREX_ROLE</code> (detector on :50051, OCR on :50052); a third role serves both. Which model runs is configuration (<code>VIREX_DETECTOR_BACKEND</code>, <code>VIREX_DETECTOR_MODEL</code>, <code>VIREX_OCR_BACKEND</code>); the Go side sees only the proto. The default models are YOLOv8n [<a href="#r21">21</a>] trained on COCO-80 [<a href="#r15">15</a>] and EasyOCR [<a href="#r22">22</a>]; PaddleOCR is available behind a build argument. EasyOCR was preferred as default because it shares PyTorch with the detector, keeping one framework in the image.</p>
<p>Two services rather than one combined <code>Analyze</code> call were chosen because the cost profiles differ by an order of magnitude (Figure [[R:latency]]): OCR can be scaled, disabled or moved to a GPU independently, at the price of sending a frame twice, which is cheap on a loopback or bridge network. Boxes return normalised to [0,1], the SVIR convention. Frames travel as raw RGB24 by default (2.76 MB at 720p; no loss, which matters for small text), with JPEG optional for remote containers; message limits are raised to 64 MB so a 25 MB 4K frame fits.</p>
<h3>8.2&nbsp;&nbsp;Reliability semantics</h3>
<table class="t">
<tr><th style="width:36%">Situation</th><th>Behaviour</th></tr>
<tr><td><code>UNAVAILABLE</code>, <code>DEADLINE_EXCEEDED</code>, <code>ABORTED</code>, <code>RESOURCE_EXHAUSTED</code></td><td>Retried with exponential backoff and jitter (default 2 retries, 200 ms first delay).</td></tr>
<tr><td><code>INVALID_ARGUMENT</code>, <code>INTERNAL</code></td><td>Not retried: it would fail identically.</td></tr>
<tr><td>One attempt too slow</td><td>Per-attempt timeout (30 s), then retry.</td></tr>
<tr><td>Container down at start</td><td>Encode fails within 20 s with an actionable message before any video work.</td></tr>
<tr><td>Model still loading</td><td>Waits up to 300 s; the service loads models before opening its port and <code>Info.ready</code> says so.</td></tr>
<tr><td>A frame fails after retries</td><td>Encode fails by default (a silently incomplete SVIR is worse); <code>ml.max_frame_errors</code> permits skipping a few, and the tracker bridges the gap.</td></tr>
</table>
<h3>8.3&nbsp;&nbsp;Parallel, ordered analysis and static-frame OCR reuse</h3>
<p>The <code>analyze</code> worker pool processes sampled frames in parallel but delivers results in frame order, with bounded queues so memory stays constant. Detection and OCR of one frame run side by side. Because a lecture slide may stay on screen for minutes while the sampler keeps picking frames, and OCR is the slowest call, a frame is <b>not</b> sent for OCR if every cell of a 48×27 luma grid changed by less than 6 levels since the last OCR’d frame; it reuses that frame’s text. The test is on the <i>worst</i> cell rather than the average, so a new bullet point — whose cells change by tens of levels — always triggers OCR. The threshold 6 was a reasoned guess; its effect is measured in Section 10.4.</p>
<h3>8.4&nbsp;&nbsp;Licensing</h3>
<p>Ultralytics YOLO is AGPL-3.0 (enterprise licence available). This is acceptable inside a research deployment; the licence must be reviewed before the container image is distributed.</p>

<h2>9&nbsp;&nbsp;Temporal Semantic Engine</h2>
<p>The engine converts noisy, irregularly sampled detections into persistent entities with lifetimes, and derives events, actions and relations from deterministic rules. Determinism is a design goal: the same frames always yield the same, byte-identical SVIR, which makes experiments reproducible.</p>
<h3>9.1&nbsp;&nbsp;Why not plain SORT</h3>
<p>SORT [<a href="#r23">23</a>] assumes a frame every ≈33 ms. A semantic pipeline samples about once per second, so a walking person moves further than their own width between samples and box overlap alone is zero. The tracker therefore adds: (i) a <b>centre-distance gate</b> (0.6 mean diagonals) with a size-similarity check; (ii) <b>half-speed constant-velocity prediction</b> capped at 1 s, which stops crossing people swapping ids without letting a stopped object’s prediction run away; and (iii) <b>gaps measured in seconds</b> (3 s), not frames. Assignment is per-class Hungarian [<a href="#r24">24</a>] over a cost of IoU plus distance, implemented in-house and verified against brute force on 300 random matrices. <code>min_hits = 2</code> drops one-frame flicker. Classes never mix, so a <code>tv</code>↔<code>laptop</code> flip makes two tracks — a known weakness.</p>
<p>The sampler and tracker must agree: with scene-change sampling and a 10-second maximum gap, tracks fragment. The encoder warns when the sampler’s longest gap exceeds the tracker’s and tightens the sampler’s <code>max_gap_seconds</code> to 1 s by default.</p>
<h3>9.2&nbsp;&nbsp;Text merging</h3>
<p>OCR boxes of static text jitter by a few pixels, so two readings join a text track when box IoU ≥ 0.3 <i>and</i> text similarity (one minus normalised edit distance over lower-cased, punctuation-free text) ≥ 0.7. The track’s text is a confidence-weighted vote over readings, so flicker such as <i>lntro</i> loses to <i>Intro</i>. <code>text_changed</code> fires when a new track starts within 3 s and with ≥ 30 % box overlap after a different text ended there; otherwise <code>text_appeared</code>.</p>
<h3>9.3&nbsp;&nbsp;Rules with hysteresis</h3>
<table class="t">
<tr><th style="width:21%">Output</th><th style="width:47%">Rule</th><th>Defaults</th></tr>
<tr><td><code>walking</code> / <code>standing</code></td><td>Smoothed net centre speed in body-heights per second (independent of camera distance); two thresholds; short stretches absorbed.</td><td>start ≥ 0.30, stop &lt; 0.15, min 1 s</td></tr>
<tr><td><code>&lt;class&gt;_entered/_left</code></td><td>First/last sighting touches left or right frame edge, more than 2 s from the start/end of the video.</td><td>edge margin 0.05</td></tr>
<tr><td><code>near</code></td><td>Centre distance relative to the summed half-diagonals; hysteresis.</td><td>1.0 enter / 1.4 keep</td></tr>
<tr><td><code>holding</code></td><td>≥ 50 % (kept to 30 %) of a hand-sized object’s box inside a person’s; object area ≤ 35 % of the person’s.</td><td>subjects: person only</td></tr>
<tr><td><code>object_moved</code></td><td>Non-person object moves ≥ 0.03 of frame width during a moving stretch.</td><td>—</td></tr>
<tr><td><code>scene_changed</code></td><td>Sampler picked the frame because of a cut.</td><td>—</td></tr>
</table>
<p>Hysteresis (a looser threshold to switch off than on) prevents a value that hovers at a limit from flickering; minimum durations and gap tolerance absorb missed samples. Only person-subject pairs are compared for relations, avoiding a quadratic explosion of “chair near table”. Two-dimensional overlap cannot distinguish <i>holding</i> from standing in front of or behind an object, so <code>holding</code> is expected to produce false positives; <code>pointing_to</code> requires pose and is not implemented. <b>All thresholds are reasoned, not tuned on real footage.</b></p>
<h3>9.4&nbsp;&nbsp;From tracks to SVIR</h3>
<ul class="tight">
<li><b>Lifetimes</b> in <code>Entity.first_seen/last_seen</code>, with <code>pixel_ref</code> spanning the lifetime and pointing to the most confident sighting (C4).</li>
<li><b>Delta-coded boxes:</b> <code>ObjectBlock</code>s are kept for the first and last sighting and any box that moved or resized more than 0.02 of the frame since the last kept one. In an end-to-end test this produced 6 blocks for a person visible for 7.2 s instead of one per sample.</li>
<li><b>Readable names</b> (<code>person_01</code>) as <code>AttributeBlock key=name</code>, to avoid changing the unsigned schema.</li>
<li><b>Graph state:</b> <code>TemporalBlock</code> KEY snapshots every 30 s with DELTA blocks against the last KEY; a test rebuilds the active entity set from KEY+DELTA and compares it with ground truth.</li>
</ul>

<h2>10&nbsp;&nbsp;Experiments and Results</h2>
<h3>10.1&nbsp;&nbsp;Setup and honesty statement</h3>
<table class="t">
<tr><th style="width:23%">Item</th><th>Phase 1 experiments</th><th>Phase 2 real-clip run</th></tr>
<tr><td>Machine</td><td>Windows 10 shared laptop; FFmpeg 9.0.2, Go 1.26</td><td>Apple-silicon MacBook Air (arm64), macOS; Go build passed; Python 3.11.9; FFmpeg 9.0.2</td></tr>
<tr><td>Models</td><td>none</td><td>Ultralytics YOLOv8n 8.4.186; EasyOCR 1.7.2 — Docker containers on CPU</td></tr>
<tr><td>Inputs</td><td>8 synthetic clips (mandelbrot, testsrc2, life, hard cuts, VFR, audio, noise, static); 1 real clip</td><td>1 real clip: 1280×720, 24 fps, 13,673 frames, 569.7 s, H.264 presentation video</td></tr>
<tr><td>Repetition</td><td>Single runs</td><td>Single run (run id <code>real_clip_full-roundtrip.mp4-1792846772</code>)</td></tr>
</table>
<div class="callout"><b>Read this before the numbers.</b> All timings are single runs on non-dedicated laptops of two different kinds, so ratios are more reliable than absolutes and Phase 1 and Phase 2 times are not comparable. The real clip is a screen-recorded slide presentation, not a street, indoor or lecture-hall camera. No ground-truth labels exist yet, so <b>no accuracy, precision, recall, tracking or question-answering figure is reported</b>. Where a number is computed rather than measured, the caption says so.</div>

<h3>10.2&nbsp;&nbsp;Container and pixel fidelity (Phase 1)</h3>
<p>All Phase 1 exit criteria were met by tests: <code>TestRoundTripAllClips</code> encodes and decodes all eight clips; <code>TestSemanticSectionWithoutReadingPixels</code> shows the reader reaches the semantic section after reading under 10 % of the pixel section; the decoded video’s per-frame MD5 equals the stored stream’s for every re-encoded clip and equals the <i>source</i> in copy mode (SSIM exactly 1). On the real clip, copy mode preserved <i>pts</i>, <i>dts</i> and key flags for all 13,673 frames; re-encode at CRF 18 gave SSIM 0.9996 and PSNR 58.2 dB relative to its (already compressed) source.</p>
<p>Container overhead is small but fixed: ≈8 KB for a 10-second clip, of which the temporal index is 32 B per frame (9.6 KB for 300 frames). On the almost-empty c08 clip this exceeds the video itself, which is why Phase 3 plans to compress the index. Average stage times over all runs were 389 ms for the ingest probe, 5,609 ms for x264 (re-encode runs only), 235 ms for Annex B conversion, 1,417 ms for sampling and 62 ms for the container write.</p>
[[F:p1size]]
[[F:p1time]]
<p>Two engineering findings are worth recording. First, <code>h264_mp4toannexb</code> does not insert access-unit delimiters, so frame splitting needed <code>h264_metadata=aud=insert</code> in the filter chain. Second, in copy mode 92 of the 94 encode seconds on the real clip are the sampling pass that decodes every frame once more; scaling frames down in FFmpeg before the sampler would cut this and has not been done.</p>

<h3>10.3&nbsp;&nbsp;End-to-end run on the real clip</h3>
<table class="t">
<tr><th style="width:36%">Measurement</th><th style="width:21%">Value</th><th>Note</th></tr>
<tr><td>Video duration / frames</td><td>569.7 s / 13,673</td><td>1280×720, nominal 24 fps</td></tr>
<tr><td>Frames sampled for analysis</td><td>574 (4.2 %)</td><td>≈ one per second: consistent with <code>max_gap_seconds = 1</code> on top of 63 scene-change picks in Phase 1</td></tr>
<tr><td>Encode elapsed / semantic pass</td><td>82.18 s / 81.93 s</td><td>Semantic pass is the critical path; pixel work runs concurrently</td></tr>
<tr><td>Real-time factor</td><td><b>0.14×</b> (6.95× faster than real time)</td><td>CPU only, 4 client workers</td></tr>
<tr><td>Accumulated model time</td><td>312.5 s</td><td>Sum of call times; exceeds elapsed because calls overlap (≈3.8× overlap)</td></tr>
<tr><td>Detector calls / OCR calls / failures</td><td>574 / 22 / 0</td><td>No failed model calls</td></tr>
<tr><td>Bytes sent to models</td><td>1.65 GB</td><td>= 596 frames × 2.76 MB raw RGB; repeated transport, not source size</td></tr>
<tr><td>Source / pixel / <code>.virex</code> size</td><td>17.16 / 17.19 / 17.70 MB</td><td>Copy mode; audio dropped</td></tr>
</table>
<p>The byte count is a useful consistency check on the cost log: 574 detector frames plus 22 OCR frames, each 1280 × 720 × 3 = 2,764,800 bytes, equals 1,647,820,800 bytes exactly — the log accounts for every transfer.</p>

<h3>10.4&nbsp;&nbsp;Model latency and the effect of OCR reuse</h3>
<p>Figure [[R:latency]] shows that the two services differ by an order of magnitude, as the two-service design anticipated. The detector’s heavy tail (median 272 ms, mean 460 ms, p95 1.34 s, against 95 ms for a single isolated image) suggests contention because each model is serialised inside its container while four client workers submit concurrently; this implies that more client workers overlap network time only, and that throughput should be scaled with more containers or a GPU. This is an interpretation, not an isolated result.</p>
[[F:latency]]
<p>The static-frame rule is by far the largest single saving observed. Only 22 of 574 frames (3.8 %) required OCR. Extrapolating at the measured 2.91 s mean OCR latency, OCR work falls from ≈1,669 s to ≈64 s and total model work by ≈5.9× (Figure [[R:ocrreuse]]). The same rule is the risk: the threshold 6 was untuned, and a slide change smaller than the threshold would be missed. A test with synthetic frames confirms new bullet points always trigger OCR; on real lectures this remains to be checked.</p>
[[F:ocrreuse]]

<h3>10.5&nbsp;&nbsp;What the file contains</h3>
<p>Figure [[R:composition]] shows where the 17.70 MB go. Semantic data is ≈0.07 MB; the temporal index costs ≈0.44 MB. Put differently, the semantic stream averages ≈7 KB per minute of video in uncompressed Protobuf. The comparison with the pixel stream is favourable but must be read with the right caveat: this clip is a slide deck with very little visual activity, so the semantic stream is small precisely because little happens. Busier footage will produce much more.</p>
[[F:composition]]
<p>The SVIR contains 3 entities, 6 object blocks, 110 text blocks, 124 events, 9 scenes, 4 temporal blocks and 3 attributes (Figures [[R:events]], [[R:svir]]). OCR recovered recognisable presentation text, including “Semantic Video Codec”, with errors (for example “AI” read as “Al”). All object and text boxes lay within the normalised frame.</p>
[[F:events]]
[[F:svir]]
<p><b>Observed failure of the perception stack.</b> The detector labelled three entities as <i>frisbee</i>, <i>clock</i> and <i>kite</i> on slide imagery. These are very likely false positives from applying a closed-vocabulary COCO-80 detector to graphics it was not trained for; they have not yet been checked frame by frame. No person was detected, so the run demonstrates neither person tracking, actions nor relations, and scene labels are generic (<code>shot_01</code> … <code>shot_09</code>). Of the 124 events, 110 are text events and only 6 are object events; the engine is better at the text modality than the object modality on this kind of footage.</p>

<h3>10.6&nbsp;&nbsp;Amortised cost model (C1)</h3>
<p>Let <i>E</i> be the one-time encode cost, <i>q<sub>v</sub></i> the cost of answering one question from a VIReX file and <i>q<sub>b</sub></i> the cost of answering it with a conventional pipeline. Total cost after <i>N</i> questions is</p>
<p class="eq"><i>T</i><sub>VIReX</sub>(N) = E + N · q<sub>v</sub> &nbsp;&nbsp;&nbsp; <i>T</i><sub>base</sub>(N) = N · q<sub>b</sub> &nbsp;&nbsp;&nbsp; ⇒ &nbsp;&nbsp; N* = E / (q<sub>b</sub> − q<sub>v</sub>)</p>
<p>The cost may be measured in seconds, tokens or money; the cost logger already records wall time, bytes and model calls per stage, with tokens reserved for a VLM. To make the model concrete with <i>measured</i> inputs, we set <i>E</i> = 82.18 s (the real-clip encode) and take the baseline to re-run the same detector and OCR over a fraction <i>f</i> of the 81.93 s full analysis per question, so <i>q<sub>b</sub></i> = f · 81.93 s. We assume an index lookup of <i>q<sub>v</sub></i> = 0.05 s, because the index and API are not built. Under these assumptions the break-even is <b>N* ≈ 1 when the baseline must re-analyse the whole video, ≈4 questions at f = 0.25, ≈10 at f = 0.10 and ≈20 at f = 0.05</b> (Figures [[R:breakeven]], [[R:costn]]).</p>
[[F:breakeven]]
[[F:costn]]
<div class="callout"><b>What this does and does not show.</b> It shows that encode-once cannot lose by much: the encode costs about as much as <i>one</i> full analysis, so even a baseline that is clever enough to inspect only 5 % of the video per question is overtaken after about twenty questions. It does <b>not</b> show a measured speed-up. f is a parameter that depends on question type (needle-in-a-haystack queries have small f; summarisation has f near 1), baseline LLM and VLM time is excluded, and <i>q<sub>v</sub></i> is an assumption. Phase 4 will replace the lines with measured sequences N = 1, 5, 10, 25, 50 against an equivalent baseline (same models, same sampling).</div>

<h2>11&nbsp;&nbsp;Limitations and Threats to Validity</h2>
<table class="t">
<tr><th style="width:24%">Limitation</th><th>Consequence and mitigation</th></tr>
<tr><td><b>No ground truth or accuracy data</b></td><td>Detection, OCR, tracking, event and QA accuracy are unmeasured. The ground-truth and question formats are fixed; two to three hand-labelled clips and 8–15 questions per clip across 5–8 clips are planned.</td></tr>
<tr><td><b>Narrow footage</b></td><td>One real clip (a slide presentation) and eight synthetic clips. No lecture-hall, street, indoor or screen-recording-with-cursor footage. Sampler, CRF and OCR-reuse defaults should be re-checked on them.</td></tr>
<tr><td><b>Closed-vocabulary detector</b></td><td>COCO-80 labels do not cover slides, diagrams or UI. Observed false positives (Section 10.5) motivate an open-vocabulary detector or a VLM captioning layer (L3) and a confidence filter.</td></tr>
<tr><td><b>Untuned rules</b></td><td>Every threshold in Section 9 is reasoned, not tuned. ID switches, fragmentation and false-event rates are unreported. Class flips split tracks; there is no re-identification after long absences or cuts; <code>holding</code> cannot separate “in hand” from “in front of”.</td></tr>
<tr><td><b>Semantic stream is uncompressed Protobuf</b></td><td>Reported semantic sizes are an upper bound for the planned compact encoding; no compression ratio is claimed.</td></tr>
<tr><td><b>Missing stages</b></td><td>No compact binary encoding, per-layer streams, entity/event/text indexes, decoder API, <code>GetEvidence</code>, RAG, workers or baseline pipeline yet.</td></tr>
<tr><td><b>Pixel and platform limits</b></td><td>H.264 8-bit 4:2:0, one video track, one SPS/PPS per stream; audio dropped; open-GOP leading pictures not special-cased in <code>SeekKey</code>; only Windows and one macOS run tested; peak memory on long videos not measured.</td></tr>
<tr><td><b>Single runs</b></td><td>Timings on shared laptops, one run each. The ML service port has no authentication or TLS (bound to 127.0.0.1).</td></tr>
<tr><td><b>Provenance of notes</b></td><td>Several research notes were drafted by an AI assistant from summaries; the CSGCoT paper itself was read only at abstract level and the COCO schema row is from memory. They require human review before a novelty claim is published.</td></tr>
</table>

<h2>12&nbsp;&nbsp;Roadmap</h2>
[[F:roadmap]]
<h3>12.1&nbsp;&nbsp;Phase 3: compression, indexes, decoder and API</h3>
<p>Planned stages for the semantic stream: duplicate removal; entity references as integers; dictionary encoding of class, action, relation and event names; 8-bit confidence quantisation; varint timestamp deltas and bbox deltas per entity; compact <code>pixel_ref</code>; optional zstd. The Protobuf encoding stays as a reference so that <code>decode(encode(x)) == x</code> can be proved on every clip. Each layer becomes its own stream with its own dictionary and delta state, producing the <b>rate table</b> (cumulative bytes for L0, L0+L1, L0+L1+L2, all). Indexes — temporal (sorted pairs with sparse checkpoints), entity, inverted event/text, and optional brute-force vector — enable semantic random access that never reads the whole stream. The decoder rebuilds the graph, offers <code>Open(file, layers=[L0,L1])</code> and a synchroniser so that <code>GetFrame(t)</code> returns pixels plus the active semantics. The Go HTTP API exposes <code>GetFrame</code>, <code>GetObjects</code>, <code>GetText</code>, <code>GetEvents</code>, <code>GetTimeline</code>, <code>GetEntity</code>, <code>SearchSemantic</code>, <code>GetEvidence</code> and a <code>?layers=</code> selector.</p>
<h3>12.2&nbsp;&nbsp;Phase 4: AI integration and evaluation</h3>
<p>The query path takes a question, parses time hints, searches the indexes, formats a compact timeline context (not raw JSON), and calls a provider-agnostic LLM interface; an agent loop adds <code>getEvents</code>, <code>getText</code>, <code>getEntity</code>, <code>searchSemantic</code> and <code>getFrame</code> tools. The grounded fallback (C4) is evaluated as three policies — <i>semantic-only</i>, <i>semantic + verify-on-low-confidence</i>, <i>semantic + verify-always</i> — logging every fallback and measuring <b>grounding precision</b> (does the cited block really contain the fact?). Layer selection (C3) starts at L0+L1 and adds L2 or L3 only when the question type needs them, compared with always decoding all layers. In-process background workers provide job states, retries with backoff, partial resume and metrics (frames/s, queue depth, stage latency).</p>
[[F:rateacc]]
<h3>12.3&nbsp;&nbsp;Evaluation protocol</h3>
<table class="t">
<tr><th style="width:18%">Axis</th><th>Metrics</th></tr>
<tr><td>Processing</td><td>Encode, decode and extraction time; query latency; random semantic access latency.</td></tr>
<tr><td>Storage</td><td>Source, <code>.virex</code>, pixel, semantic and index sizes; semantic compression ratio; bytes per layer; byte cost of <code>pixel_ref</code>.</td></tr>
<tr><td>Semantic quality</td><td>Object precision/recall; OCR accuracy; event time error; tracking (ID switches, fragmentation); retrieval precision/recall.</td></tr>
<tr><td>AI</td><td>Tokens and vision-model calls per question; time to answer; answer accuracy on the fixed benchmark.</td></tr>
<tr><td>Controls</td><td>Hold-out test clips never tuned on; equivalent baseline (same models, same sampling); per-question-type reporting; repeated runs with variance.</td></tr>
</table>
<p>Future work beyond the project scope includes a learned pixel codec, audio and speech recognition as an additional text layer, streaming and fragmented layouts, hardware acceleration, and an MP4 export.</p>

<h2>13&nbsp;&nbsp;Conclusion</h2>
<p>VIReX reframes video understanding as an encoding problem: spend perception once, store the result as a compact, layered, indexed and grounded semantic stream beside an unmodified pixel stream, and answer later questions from the file. We have built and tested the foundation (exact-timestamp ingestion, a versioned container with a frame-accurate index and per-section integrity, a validated additive schema) and the extraction stage (a swappable containerised perception contract with explicit failure semantics, and a deterministic temporal engine for irregular sampling). A first end-to-end run on a 9.5-minute video shows the architecture working: the semantic pass runs well faster than real time on a CPU, a static-frame rule removes 96 % of the most expensive calls, and the semantic data adds well under one percent to the file.</p>
<p>It also shows what remains unproven. Accuracy is unmeasured, the object detector produced probable false positives on slide content, the rules are untuned, and the central claim — that questions get cheaper and no less accurate — rests on a model awaiting its baseline. The next steps are therefore clear and ordered: label ground truth on varied footage, build the compact encoding and indexes, implement the decoder and API, and run the multi-question benchmark against an equivalent baseline. The foundation is built so that those experiments can produce honest answers, whichever way they come out.</p>

<h2 class="nonum">References</h2>
<ol class="refs">
<li id="r1">“Accelerating Long Video Understanding via Compressed Scene Graph (CSGCoT).” ACM Multimedia, 2025. doi:10.1145/3746027.3754765. <i>(Read at abstract level only.)</i></li>
<li id="r2">“Semantic Event Graphs for Long-Form Video Question Answering.” arXiv:2601.06097.</li>
<li id="r3">“Building a Mind Palace: Structuring Environment-Grounded Semantic Graphs for Effective Long Video Analysis with LLMs.” arXiv:2501.04336.</li>
<li id="r4">“VideoAgent: Long-form Video Understanding with Large Language Model as Agent.” arXiv:2403.11481.</li>
<li id="r5">“VideoARM: Hierarchical memory for long video understanding.” arXiv:2512.12360.</li>
<li id="r6">L.-Y. Duan et al., “Video Coding for Machines: A Paradigm of Collaborative Compression and Intelligent Analytics.” arXiv:2001.03569; and MPEG Feature Coding for Machines (FCM) overview.</li>
<li id="r7">“Indexes for User Access to Large Video Databases.” ResearchGate publication 2304226.</li>
<li id="r8">“Long Video Understanding with Learnable Retrieval in Video-Language Models.” arXiv:2312.04931.</li>
<li id="r9">“GOPAgen: key-frame efficient long-video agent.” arXiv:2606.06532. <i>(As recorded in project notes; verify.)</i></li>
<li id="r10">ITU-T Rec. H.264 | ISO/IEC 14496-10, “Advanced Video Coding.”</li>
<li id="r11">Google Protocol Buffers: language guide and encoding. protobuf.dev.</li>
<li id="r12">ISO/IEC 15938, “MPEG-7: Multimedia Content Description Interface”; H. Kosch, “MPEG-7 and Multimedia Database Systems,” SIGMOD Record 31(2), 2002.</li>
<li id="r13">R. Krishna et al., “Visual Genome: Connecting Language and Vision Using Crowdsourced Dense Image Annotations,” IJCV 2017. arXiv:1602.07332.</li>
<li id="r14">C. Gu et al., “AVA: A Video Dataset of Spatio-temporally Localized Atomic Visual Actions,” CVPR 2018.</li>
<li id="r15">T.-Y. Lin et al., “Microsoft COCO: Common Objects in Context,” ECCV 2014.</li>
<li id="r16">ISO/IEC 14496-12, “ISO Base Media File Format”; Apple QuickTime File Format, “Atoms.”</li>
<li id="r17">Matroska specification: data layout, cues, element ordering. matroska.org/technical.</li>
<li id="r18">C2PA Technical Specification 2.0 (BMFF <code>uuid</code> box embedding). spec.c2pa.org.</li>
<li id="r19">Z. Wang, A. Bovik, H. Sheikh, E. Simoncelli, “Image quality assessment: from error visibility to structural similarity,” IEEE TIP 13(4), 2004.</li>
<li id="r20">gRPC Authors, “gRPC: a high-performance, open source universal RPC framework.” grpc.io.</li>
<li id="r21">G. Jocher et al., “Ultralytics YOLO (v8).” github.com/ultralytics/ultralytics. AGPL-3.0.</li>
<li id="r22">JaidedAI, “EasyOCR.” github.com/JaidedAI/EasyOCR.</li>
<li id="r23">A. Bewley et al., “Simple Online and Realtime Tracking,” ICIP 2016. arXiv:1602.00763.</li>
<li id="r24">H. W. Kuhn, “The Hungarian method for the assignment problem,” Naval Research Logistics Quarterly 2(1–2), 1955.</li>
<li id="r25">P. Deutsch, “GZIP file format specification version 4.3,” RFC 1952, 1996 (CRC-32).</li>
</ol>
<p class="small">Entries r1–r9 and r13–r15 are carried over from the project’s own survey notes, several of which were compiled from search summaries rather than full reading; verify every bibliographic detail before submission.</p>

<h2 class="nonum">Appendix A&nbsp;&nbsp;Reproducing the results</h2>
<pre>go build -o bin/ ./cmd/...
pwsh scripts/make-testclips.ps1                      # regenerate the 8 synthetic clips
bin/virex-encode clip.mp4 -o clip.virex -cost-log cost.jsonl
bin/virex-decode clip.virex -info                    # header and sections
bin/virex-decode clip.virex -o clip.out.mp4          # exact-timestamp mp4
bin/virex-decode clip.virex -svir-json -             # semantic data as JSON
go test ./...                                        # ~2 minutes
go run ./scripts/framebench clip.mp4                 # RGB vs JPEG vs PNG

# Phase 2 (containers)
pip install -r ml-service/requirements-dev.txt &amp;&amp; pytest ml-service/tests
docker compose -f docker-compose.yml -f docker-compose.fake.yml up -d --build   # plumbing
docker compose build &amp;&amp; docker compose up -d                                 # real models
bin/virex-encode clip.mp4 -config configs/phase2.json -cost-log cost.jsonl

# Regenerate this report (figures are drawn from the recorded numbers)
python paper/build_paper.py</pre>
<h2 class="nonum">Appendix B&nbsp;&nbsp;Phase 2 configuration (<code>configs/phase2.json</code>)</h2>
<pre>pixel:    mode=auto  crf=18  preset=medium  gop_seconds=2
sampler:  mode=scene_change  hist_threshold=0.35  mad_threshold=0.12
          min_gap_seconds=0.25  max_gap_seconds=1
ml:       detect=127.0.0.1:50051  ocr=127.0.0.1:50052  timeout=30 s  retries=2
          backoff=200 ms  max_message=64 MB  format=rgb24  workers=4  static_levels=6
engine:   tracker{match_iou=0.3 dist_gate=0.6 max_gap=3 s min_hits=2}
          text{min_similarity=0.7 min_iou=0.3 max_gap=2 s min_hits=2}
          events{edge_margin=0.05 boundary=2 s text_change=3 s}
          motion{walk_enter=0.30 walk_exit=0.15 min_segment=1 s}
          relations{near 1.0/1.4  hold 0.5/0.3  min_hits=2  gap=3 s}
          svir{bbox_delta=0.02  key_interval=30 s}</pre>
<h2 class="nonum">Appendix C&nbsp;&nbsp;Glossary</h2>
<table class="t small">
<tr><td><b>SVIR</b></td><td>Semantic Video Intermediate Representation (the Protobuf schema)</td><td><b>PTS / DTS</b></td><td>Presentation / decode timestamp</td></tr>
<tr><td><b>GOP</b></td><td>Group of pictures (key frame and dependants)</td><td><b>CRF</b></td><td>Constant rate factor (x264 quality target)</td></tr>
<tr><td><b>SSIM / PSNR</b></td><td>Structural similarity / peak signal-to-noise ratio</td><td><b>VFR</b></td><td>Variable frame rate</td></tr>
<tr><td><b>IoU</b></td><td>Intersection over union (box overlap)</td><td><b>OCR</b></td><td>Optical character recognition</td></tr>
<tr><td><b>KEY / DELTA</b></td><td>Full snapshot / changes against last snapshot</td><td><b>VLM</b></td><td>Vision-language model</td></tr>
<tr><td><b>CSGCoT</b></td><td>Compressed scene-graph chain-of-thought</td><td><b>VCM / FCM</b></td><td>Video / feature coding for machines (MPEG)</td></tr>
<tr><td><b>RTF</b></td><td>Real-time factor: processing time ÷ video duration</td><td><b>N*</b></td><td>Break-even number of questions</td></tr>
</table>
<h2 class="nonum">Appendix D&nbsp;&nbsp;Literature-search keywords</h2>
<p class="small">semantic video compression · video coding for machines · feature coding for machines · compressed scene graph video · semantic event graph video QA · video knowledge graph indexing · video database management system · queryable video representation · structured memory long video LLM · video token compression · MPEG-7 semantic description · MPEG CDVA</p>
"""

# --------------------------------------------------------------------------
# Assemble
# --------------------------------------------------------------------------
CSS = """
@page { size: 8.5in 11in; margin: 1in 1.5in 1.1in 1.5in; @bottom-center { content: counter(page); font-family: 'Times New Roman', Times, serif; font-size: 10pt; } }
* { box-sizing: border-box; }
html { -webkit-print-color-adjust: exact; print-color-adjust: exact; }
body { font-family: 'Times New Roman', 'Nimbus Roman No9 L', Times, serif; font-size: 10pt; line-height: 11pt; color: #000; margin: 0; background:#fff; }
.page { max-width: 5.5in; margin: 0 auto; }
h1 { font-size: 17.2pt; line-height: 20pt; font-weight: 700; text-align: center; margin: 0 0 22pt; }
h2 { font-size: 12pt; line-height: 14pt; font-weight: 700; margin: 17pt 0 8pt; break-after: avoid; }
h2.nonum { margin-top: 17pt; }
h2.abs { text-align: center; margin: 14pt 0 6pt; }
h3 { font-size: 10pt; font-weight: 700; margin: 12pt 0 5pt; break-after: avoid; }
p { margin: 0 0 6pt; text-align: justify; hyphens: auto; }
.authors { text-align: center; font-weight: 700; margin: 0 0 4pt; }
.authors sup { font-weight: 400; font-size: 7pt; }
.abstract { margin: 0 0.5in; }
.abstract p { margin-bottom: 5pt; }
code { font-family: 'Courier New', Consolas, monospace; font-size: 8.8pt; }
pre { font-family: 'Courier New', Consolas, monospace; font-size: 8pt; line-height: 9.6pt; white-space: pre-wrap; margin: 4pt 0 8pt; break-inside: avoid; }
ul.tight, ol.tight { margin: 2pt 0 7pt; padding-left: 20pt; } ul.tight li, ol.tight li { margin-bottom: 3pt; text-align: justify; }
a { color: #000; text-decoration: none; }
table.t { width: 100%; border-collapse: collapse; margin: 6pt 0 10pt; font-size: 8.6pt; line-height: 10pt; border-top: 1.2pt solid #000; border-bottom: 1.2pt solid #000; }
table.t th { text-align: left; padding: 3pt 5pt; font-weight: 700; border-bottom: 0.7pt solid #000; }
table.t td { padding: 2.5pt 5pt; vertical-align: top; }
table.t th code { color: #000; }
tr { break-inside: avoid; }
figure { margin: 10pt 0 12pt; break-inside: avoid; }
.figbox { padding: 0; }
figcaption { font-size: 9pt; line-height: 10.5pt; margin-top: 5pt; text-align: justify; }
.fnote { font-size: 8.2pt; line-height: 9.6pt; margin-top: 2pt; text-align: justify; }
.callout { border-top: 0.7pt solid #000; border-bottom: 0.7pt solid #000; padding: 5pt 0; margin: 8pt 0 10pt; font-size: 9.4pt; line-height: 10.8pt; text-align: justify; break-inside: avoid; }
.eq { text-align: center; margin: 8pt 0; }
.small, p.small { font-size: 8.6pt; line-height: 10pt; }
.kw { font-size: 9.4pt; }
ol.refs { font-size: 8.8pt; line-height: 10pt; padding-left: 22pt; } ol.refs li { margin-bottom: 2.5pt; text-align: left; }
.footnote { font-size: 8pt; line-height: 9.5pt; border-top: 0.6pt solid #000; width: 1.6in; padding-top: 3pt; margin-top: 18pt; }
.keypoints { display: none; }
@media screen { body { background: #EEF0F4; } .page { background:#fff; padding: 1in 1.5in; max-width: 8.5in; margin: 14px auto; box-shadow: 0 2px 18px rgba(0,0,0,.12); } }
"""


def cover_art():
    # abstract "pixels -> meaning" artwork: grid of pixels resolving to a labelled graph
    s = ['<svg viewBox="0 0 700 150" xmlns="http://www.w3.org/2000/svg" style="width:100%;height:auto">']
    import random
    random.seed(7)
    for r in range(8):
        for c_ in range(16):
            v = random.random()
            col = ["#DDE6F6", "#B9CCEC", "#8FAEDD", "#5F86C8", "#2B5FB4"][int(v * 5)]
            s.append(f'<rect x="{10 + c_ * 17}" y="{10 + r * 17}" width="15" height="15" rx="2" fill="{col}"/>')
    s.append(f'<path d="M300 76 L380 76" stroke="#8A8F98" stroke-width="2" stroke-dasharray="5 4"/><polygon points="392,76 380,70 380,82" fill="#8A8F98"/>')
    nodes = [(450, 40, "person", "#2B5FB4"), (560, 30, "slide text", "#7B5EA7"), (520, 100, "scene cut", "#E0822B"), (650, 85, "event", "#2A9D8F")]
    edges = [(0, 1), (0, 2), (1, 3), (2, 3), (1, 2)]
    for a_, b_ in edges:
        s.append(f'<line x1="{nodes[a_][0]}" y1="{nodes[a_][1]}" x2="{nodes[b_][0]}" y2="{nodes[b_][1]}" stroke="#B8BCC5" stroke-width="1.8"/>')
    for x, y, t, col in nodes:
        s.append(f'<circle cx="{x}" cy="{y}" r="15" fill="{col}"/><text x="{x}" y="{y + 31}" text-anchor="middle" font-size="11" fill="#3b4660" font-family="Segoe UI,Arial">{t}</text>')
    s.append('</svg>')
    return "".join(s)


def toc():
    items = [("1", "Introduction"), ("2", "Background and Related Work"), ("3", "Design Principles"), ("4", "System Architecture"),
             ("5", "The VIReX Container"), ("6", "SVIR: the Semantic Video Intermediate Representation"), ("7", "Pixel Pipeline and Ingestion"),
             ("8", "Semantic Extraction Services"), ("9", "Temporal Semantic Engine"), ("10", "Experiments and Results"),
             ("11", "Limitations and Threats to Validity"), ("12", "Roadmap"), ("13", "Conclusion"), ("", "References"),
             ("A–D", "Appendices: reproduction, configuration, glossary, search keywords")]
    li = "".join(f"<li><div>{n}&nbsp;&nbsp;{t}</div></li>" for n, t in items)
    caps = {"paradigm": "The paradigm shift", "arch": "Encoder architecture", "container": "The .virex container", "layers": "Scalable semantic layers",
            "frames": "Frame transport throughput", "vfr": "Variable-frame-rate timestamps", "rd": "Rate–distortion of the pixel stream",
            "preset": "Encoder preset sweep", "gop": "GOP length versus size", "p1size": "Re-encode size on eight clips",
            "p1time": "Encode time by pixel mode", "latency": "ML request latency", "ocrreuse": "Effect of OCR reuse",
            "composition": "Composition of the .virex file", "events": "Event types on the real clip", "svir": "SVIR contents",
            "breakeven": "Break-even model (C1)", "costn": "Cumulative cost versus questions", "rateacc": "Rate–accuracy protocol (C3)",
            "roadmap": "Implementation status"}
    figs = "".join(f"<div>Figure {FIGNUM[k]}&nbsp;&nbsp;{caps[k]}</div>" for k in FIG_ORDER)
    return f'<div class="toc"><h2 class="nonum">Contents</h2><ol>{li}</ol><h3 style="margin-top:16pt">List of figures</h3><div class="figs">{figs}</div></div>'


def main():
    body = BODY
    for k in FIG_ORDER:
        body = body.replace(f"[[F:{k}]]", FIGS[k])
        body = body.replace(f"[[R:{k}]]", f'<a href="#fig-{k}">{FIGNUM[k]}</a>')
    # container figure refers to the composition figure by number
    body = body.replace("see Figure 13 for", f"see Figure {FIGNUM['composition']} for")
    left = re.findall(r"\[\[[FR]:\w+\]\]", body)
    assert not left, left
    # auto-number h2 sections (skip .nonum)
    cover = """
<h1>VIReX: Encode Once, Ask Many Times —<br>A Codec-Style Container for Queryable Semantic Video</h1>
<p class="authors">VIReX Project Team<sup>&#8727;</sup></p>
"""
    html = f"""<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<title>VIReX: Encode Once, Ask Many Times — Technical White Paper</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>{CSS}</style></head>
<body><div class="page">
{cover}
{body}
<div class="footnote"><sup>&#8727;</sup>Technical report, version 1.0, December 2026. Author list to be completed.</div>
</div></body></html>"""
    out = os.path.join(HERE, "VIReX-whitepaper.html")
    with open(out, "w", encoding="utf-8") as f:
        f.write(html)
    print("wrote", out, f"{len(html) / 1024:.0f} KB")
    print(f"derived: idx_mb={idx_mb:.3f} overhead_mb={overhead_mb:.3f} sem_mb={sem_mb:.3f} rtf={rtf:.3f} ocr_with={ocr_with:.1f} ocr_without={ocr_without:.1f} det_total={det_total:.1f}")
    print("N*:", [round(n, 2) for n in ns])


if __name__ == "__main__":
    main()
