"""Builds paper/VIReX-review.html: the review-paper edition of the white paper (no experimental results).

Reuses build_paper.py (figures, CSS, body text) and strips/rewrites everything that reports measurements.
Run:  python paper/build_review.py
Then: msedge --headless --print-to-pdf=paper/VIReX-review.pdf paper/VIReX-review.html
"""
import os, re, sys

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(os.path.join(HERE, "build_paper.py"), encoding="utf-8").read()

# keep only conceptual / design figures; renumber automatically
KEEP = '["paradigm", "arch", "container", "layers", "rateacc", "roadmap"]'
src = re.sub(r"FIG_ORDER = \[.*?\]\n", "FIG_ORDER = " + KEEP + "\n", src, count=1, flags=re.S)
src = src.replace("def fig(key, svg, caption, note=\"\"):\n", "def fig(key, svg, caption, note=\"\"):\n    if key not in FIGNUM:\n        return\n", 1)
src = src.replace("__file__", f"r'{os.path.join(HERE, 'build_paper.py')}'")
ns = {"__name__": "build_paper_lib"}
exec(compile(src, "build_paper.py", "exec"), ns)
BODY, CSS, FIG_ORDER, FIGNUM, FIGS = ns["BODY"], ns["CSS"], ns["FIG_ORDER"], ns["FIGNUM"], ns["FIGS"]


def sub(text, old, new):
    assert text.count(old) == 1, (text.count(old), old[:70])
    return text.replace(old, new)


def cut(text, start, end, new=""):
    i = text.index(start); j = text.index(end, i)
    return text[:i] + new + text[j:]


# ---- abstract / key points ------------------------------------------------
BODY = cut(BODY, '<h2 class="abs">Abstract</h2>', '<h2>1&nbsp;&nbsp;Introduction</h2>', r'''<h2 class="abs">Abstract</h2>
<section class="abstract">
<p>Video is stored as pixels, yet a growing share of its consumers are machines. Every question an AI system asks about a video typically re-decodes frames, re-runs vision models and then discards what it learned, so cost grows linearly with the number of questions. This review presents <b>VIReX</b>, a codec-style approach that follows an <i>encode once, ask many times</i> principle. At encode time perception is run once and its result is stored as a compact, layered, timestamp-aligned <b>semantic stream</b> (entities, text, events, relations and scenes) inside the same file as an ordinary H.264 pixel stream, together with a per-frame temporal index and CRC-checked sections. Every semantic fact carries a pointer to the pixels that support it, so an answer can always be verified against the source frames.</p>
<p>We survey the related work on semantic video compression, video-coding-for-machines, scene-graph and event-graph representations and queryable video, and position VIReX against it. We then review the design: the container format, the SVIR semantic schema, the ingestion and timing pipeline, a Go&nbsp;⇄&nbsp;Python gRPC contract for containerised detectors and OCR, and a rule-based temporal engine that turns noisy, irregularly sampled detections into persistent entities and events. We formalise an amortised-cost model, a scalable-layer rate–accuracy protocol and a grounded-fallback policy, and close with open challenges and a research roadmap.</p>
<p><b>Scope.</b> This is a review and design paper: it reports <i>no experimental results</i>. Quantitative evaluation is described only as a protocol.</p>
<p class="kw"><b>Keywords:</b> semantic video compression · queryable video · video containers · scene graphs · video retrieval · amortised inference cost · grounded retrieval · multimodal systems</p>
</section>

''')

# ---- 1. introduction ------------------------------------------------------
BODY = sub(BODY, "Four contributions carry the framework; the third column states what this report supplies.", "Four contributions carry the framework; the third column states the scope each takes in this review.")
BODY = sub(BODY, "<th>Status in this report</th>", "<th>Treatment in this review</th>")
BODY = sub(BODY, "Model formalised; encode cost and per-call logging measured; baseline and validation <i>pending</i> (Section 10.6).", "Model formalised (Section 10.1); validation against a baseline is future work.")
BODY = sub(BODY, "Question and ground-truth formats fixed; clips, labels and scoring <i>pending</i>.", "Question and ground-truth formats described (Section 10.2); benchmark construction is future work.")
BODY = sub(BODY, "Schema, per-layer section ids and validation <i>built</i>; layer-wise rate table and accuracy curve <i>pending</i> (Phase 3–4).", "Schema, per-layer section ids and validation described; layer-wise rate table and accuracy curve are future work.")
BODY = sub(BODY, "fallback policy designed, <i>not yet measured</i>.", "fallback policy described, not evaluated here.")
BODY = sub(BODY, "and (iv) an honest account of what the first end-to-end run did and did not show.", "and (iv) a protocol and an explicit list of open challenges for evaluating the approach.")
BODY = sub(BODY, "Sections 7–9 cover the pixel pipeline, perception services and temporal engine. Section 10 reports experiments. Sections 11–13 discuss limitations, the roadmap and conclusions. Appendices give reproduction commands, the configuration and a glossary.",
           "Sections 7–9 cover the pixel pipeline, perception services and temporal engine. Section 10 describes the evaluation framework without reporting results. Sections 11–13 discuss open challenges, the roadmap and conclusions. Appendices give the reference configuration, a glossary and literature-search keywords.")
BODY = sub(BODY, "(5) an end-to-end comparison", "(5) an end-to-end comparison")

# ---- 2-4: drop test-count / reader measurements ---------------------------
BODY = sub(BODY, "Reader reaches the semantic section by reading &lt;10 % of the pixel section’s size (tested).", "Reader reaches the semantic section without reading the pixel section.")
BODY = re.sub(r"<p>The implementation is ≈13\.7 k lines of Go.*?</p>", "<p>The proto contracts are versioned in <code>proto/ml/v1</code> and <code>svir/schema</code>.</p>", BODY, count=1, flags=re.S)

# ---- 7. pixel pipeline: design rationale only -----------------------------
BODY = cut(BODY, "<h2>7&nbsp;&nbsp;Pixel Pipeline and Ingestion</h2>", "<h2>8&nbsp;&nbsp;Semantic Extraction Services</h2>", r'''<h2>7&nbsp;&nbsp;Pixel Pipeline and Ingestion</h2>
<p>The pixel pipeline is deliberately conventional: the contribution is the semantic layer, and writing a pixel codec is out of scope. Three design decisions define it.</p>
<h3>7.1&nbsp;&nbsp;Frame transport</h3>
<p>Raw RGB24 over an FFmpeg pipe is the simplest and lowest-overhead format inside a process. JPEG needs frame framing (scanning for the end-of-image marker <code>FF D9</code>, safe because <code>FF</code> inside entropy-coded data is stuffed as <code>FF 00</code>) and is lossy; PNG is lossless but costs substantially more CPU. The policy is therefore RGB24 inside the process and JPEG (or PNG when small text must stay exact) only for sampled frames sent over a network. A program must also never stop reading the pipe on error, or FFmpeg blocks on a full pipe — the pipeline drains stdout before waiting.</p>
<h3>7.2&nbsp;&nbsp;Exact timestamps</h3>
<p>Frame times come from packet <code>pts</code>, <code>dts</code> and key flags obtained with <code>ffprobe -show_entries packet=pts,dts,size,pos,flags</code>, mapped to frames by sorted order. Nominal rates such as <code>r_frame_rate</code> are unreliable for variable-frame-rate sources, so the container stores a required per-frame index instead of deriving times from a frame rate. A re-encode can shift a non-zero start offset to zero unless the source’s first PTS is added back, and Matroska stores no or partial DTS, which must be synthesised from PTS order.</p>
<h3>7.3&nbsp;&nbsp;Encoder defaults and copy mode</h3>
<p>Defaults are chosen by sweeping CRF, preset and GOP and judging them with SSIM [<a href="#r19">19</a>] and PSNR against the source. The design settles on a moderate CRF (18), preset <code>medium</code> (slower presets gain little size for much more time, and faster presets change the size/quality balance so that comparisons at one CRF become unfair) and a 2-second GOP, which trades a small size cost for frequent random-access points; the encoder adds scene-cut key frames on top.</p>
<p>When the source is already 8-bit yuv420p H.264, <b>copy mode</b> keeps the source’s coded frames: pixels and timestamps are identical and the only cost is the fixed container overhead. This is the default for such sources, and it means the pixel stream is not a compression contribution of this work.</p>

''')

# ---- 8: remove references to measurements ---------------------------------
BODY = sub(BODY, "because the cost profiles differ by an order of magnitude (Figure [[R:latency]]):", "because the cost profiles of detection and text reading differ substantially:")
BODY = sub(BODY, " The threshold 6 was a reasoned guess; its effect is measured in Section 10.4.", " The threshold is a tunable parameter whose effect must be validated on varied footage (Section 10.2).")

# ---- 9: drop measured sentence --------------------------------------------
BODY = sub(BODY, " In an end-to-end test this produced 6 blocks for a person visible for 7.2 s instead of one per sample.", " This keeps the block count proportional to motion rather than to the number of samples.")

# ---- 10-13 + appendices ---------------------------------------------------
tail_start = BODY.index("<h2>10&nbsp;&nbsp;Experiments and Results</h2>")
refs_start = BODY.index('<h2 class="nonum">References</h2>')
app_start = BODY.index('<h2 class="nonum">Appendix A')
refs = BODY[refs_start:app_start]
appB = BODY[BODY.index('<h2 class="nonum">Appendix B'):]
appB = appB.replace("Appendix B", "Appendix A").replace("Appendix C", "Appendix B").replace("Appendix D", "Appendix C")
appB = appB.replace("Phase 2 configuration (<code>configs/phase2.json</code>)", "Reference encoder configuration (<code>configs/phase2.json</code>)")

NEW_TAIL = r'''<h2>10&nbsp;&nbsp;Evaluation Framework</h2>
<p>This review reports no measurements. This section specifies how the approach should be evaluated so that results from different implementations are comparable.</p>
<h3>10.1&nbsp;&nbsp;Amortised cost model (C1)</h3>
<p>Let <i>E</i> be the one-time encode cost, <i>q<sub>v</sub></i> the cost of answering one question from a VIReX file and <i>q<sub>b</sub></i> the cost of answering it with a conventional pipeline. Total cost after <i>N</i> questions is</p>
<p class="eq"><i>T</i><sub>VIReX</sub>(N) = E + N · q<sub>v</sub> &nbsp;&nbsp;&nbsp; <i>T</i><sub>base</sub>(N) = N · q<sub>b</sub> &nbsp;&nbsp;&nbsp; ⇒ &nbsp;&nbsp; N* = E / (q<sub>b</sub> − q<sub>v</sub>)</p>
<p>Cost may be measured in seconds, tokens or money. If the baseline re-analyses a fraction <i>f</i> of a full analysis pass of cost <i>A</i> per question, then <i>q<sub>b</sub></i> = f · A, and when the encode cost is comparable to one full pass, encode-once is overtaken by the baseline only for very small <i>f</i>. The fraction depends on question type: needle-in-a-haystack queries have small <i>f</i>, summarisation has <i>f</i> near 1. The model is a framework for analysis, not an empirical claim.</p>
<h3>10.2&nbsp;&nbsp;Protocol</h3>
<table class="t">
<tr><th style="width:18%">Axis</th><th>Metrics</th></tr>
<tr><td>Processing</td><td>Encode, decode and extraction time; query latency; random semantic access latency.</td></tr>
<tr><td>Storage</td><td>Source, <code>.virex</code>, pixel, semantic and index sizes; semantic compression ratio; bytes per layer; byte cost of <code>pixel_ref</code>.</td></tr>
<tr><td>Semantic quality</td><td>Object precision/recall; OCR accuracy; event time error; tracking (ID switches, fragmentation); retrieval precision/recall.</td></tr>
<tr><td>AI</td><td>Tokens and vision-model calls per question; time to answer; answer accuracy on a fixed benchmark.</td></tr>
<tr><td>Controls</td><td>Hold-out test clips never tuned on; an equivalent baseline (same models, same sampling); per-question-type reporting; repeated runs with variance.</td></tr>
</table>
<p>The headline experiment (C3) measures answer accuracy as a function of the bytes of semantic layers decoded, with the conventional pipeline as a reference point (Figure [[R:rateacc]]). The grounded fallback (C4) is evaluated as three policies — <i>semantic-only</i>, <i>semantic + verify-on-low-confidence</i>, <i>semantic + verify-always</i> — measuring <b>grounding precision</b>: does the cited block really contain the fact?</p>
[[F:rateacc]]

<h2>11&nbsp;&nbsp;Open Challenges and Limitations</h2>
<table class="t">
<tr><th style="width:24%">Challenge</th><th>Discussion</th></tr>
<tr><td><b>Ground truth</b></td><td>Detection, OCR, tracking, event and question-answering accuracy require hand-labelled clips and question sets across varied footage (lectures, street, indoor, screen recordings).</td></tr>
<tr><td><b>Closed-vocabulary detectors</b></td><td>COCO-80 labels do not cover slides, diagrams or UI; false positives on graphics are expected. Open-vocabulary detectors, VLM captioning (L3) and confidence filtering are candidate remedies.</td></tr>
<tr><td><b>Untuned rules</b></td><td>Thresholds in the temporal engine are reasoned, not tuned. ID switches, fragmentation and false-event rates are open questions; there is no re-identification after long absences or cuts, and <code>holding</code> cannot separate “in hand” from “in front of”.</td></tr>
<tr><td><b>Semantic compression</b></td><td>The semantic stream is specified as uncompressed Protobuf with a planned compact encoding; the achievable compression ratio is unknown.</td></tr>
<tr><td><b>Pixel and platform limits</b></td><td>H.264 8-bit 4:2:0, one video track, one SPS/PPS per stream; audio dropped; open-GOP leading pictures not special-cased in seeking.</td></tr>
<tr><td><b>Sampling trade-off</b></td><td>Static-frame OCR reuse and sparse sampling save work but can miss small changes; the savings–recall trade-off needs study.</td></tr>
<tr><td><b>Provenance of notes</b></td><td>Several research notes were drafted by an AI assistant from summaries; the CSGCoT paper was read only at abstract level. They require human review before any novelty claim is published.</td></tr>
</table>

<h2>12&nbsp;&nbsp;Roadmap</h2>
[[F:roadmap]]
<h3>12.1&nbsp;&nbsp;Compression, indexes, decoder and API</h3>
<p>Planned stages for the semantic stream: duplicate removal; entity references as integers; dictionary encoding of class, action, relation and event names; 8-bit confidence quantisation; varint timestamp deltas and bbox deltas per entity; compact <code>pixel_ref</code>; optional zstd. The Protobuf encoding stays as a reference so that <code>decode(encode(x)) == x</code> can be proved on every clip. Each layer becomes its own stream with its own dictionary and delta state, producing a <b>rate table</b> (cumulative bytes for L0, L0+L1, L0+L1+L2, all). Indexes — temporal (sorted pairs with sparse checkpoints), entity, inverted event/text, and optional brute-force vector — enable semantic random access that never reads the whole stream. The decoder rebuilds the graph, offers <code>Open(file, layers=[L0,L1])</code> and a synchroniser so that <code>GetFrame(t)</code> returns pixels plus the active semantics. The Go HTTP API exposes <code>GetFrame</code>, <code>GetObjects</code>, <code>GetText</code>, <code>GetEvents</code>, <code>GetTimeline</code>, <code>GetEntity</code>, <code>SearchSemantic</code>, <code>GetEvidence</code> and a <code>?layers=</code> selector.</p>
<h3>12.2&nbsp;&nbsp;AI integration and evaluation</h3>
<p>The query path takes a question, parses time hints, searches the indexes, formats a compact timeline context (not raw JSON), and calls a provider-agnostic LLM interface; an agent loop adds <code>getEvents</code>, <code>getText</code>, <code>getEntity</code>, <code>searchSemantic</code> and <code>getFrame</code> tools. Layer selection (C3) starts at L0+L1 and adds L2 or L3 only when the question type needs them. In-process background workers provide job states, retries with backoff, partial resume and metrics.</p>
<p>Future work beyond the project scope includes a learned pixel codec, audio and speech recognition as an additional text layer, streaming and fragmented layouts, hardware acceleration, and an MP4 export.</p>

<h2>13&nbsp;&nbsp;Conclusion</h2>
<p>VIReX reframes video understanding as an encoding problem: spend perception once, store the result as a compact, layered, indexed and grounded semantic stream beside an unmodified pixel stream, and answer later questions from the file. This review has positioned the idea against semantic video compression, coding for machines, scene-graph video representations and queryable video; described a versioned container with a frame-accurate index and per-section integrity, an additive semantic schema, a swappable containerised perception contract, and a deterministic temporal engine for irregular sampling; and specified a cost model and evaluation protocol.</p>
<p>The central claim — that questions get cheaper and no less accurate — remains to be tested. The next steps are ordered: label ground truth on varied footage, build the compact encoding and indexes, implement the decoder and API, and run a multi-question benchmark against an equivalent baseline.</p>

'''
BODY = BODY[:tail_start] + NEW_TAIL + refs + appB

# ---- assemble -------------------------------------------------------------
for k in FIG_ORDER:
    BODY = BODY.replace(f"[[F:{k}]]", FIGS[k])
    BODY = BODY.replace(f"[[R:{k}]]", f'<a href="#fig-{k}">{FIGNUM[k]}</a>')
BODY = BODY.replace("see Figure 13 for", "see the container figure for") if "see Figure 13 for" in BODY else BODY
left = re.findall(r"\[\[[FR]:\w+\]\]", BODY)
assert not left, left
cover = """
<h1>VIReX: Encode Once, Ask Many Times —<br>A Review of Codec-Style Containers for Queryable Semantic Video</h1>
<p class="authors">VIReX Project Team<sup>&#8727;</sup></p>
"""
html = f"""<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<title>VIReX: Encode Once, Ask Many Times — Review Paper</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>{CSS}</style></head>
<body><div class="page">
{cover}
{BODY}
<div class="footnote"><sup>&#8727;</sup>Review paper, version 1.0, December 2026. Author list to be completed.</div>
</div></body></html>"""
out = os.path.join(HERE, "VIReX-review.html")
open(out, "w", encoding="utf-8").write(html)
print("wrote", out, f"{len(html)/1024:.0f} KB")
