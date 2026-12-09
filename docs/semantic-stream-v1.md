# Compact semantic stream and AI index, v1 (Phase 3)

The Phase 1 and 2 files store the SVIR as one Protobuf document. Phase 3 replaces that with a compact binary stream cut into time segments per layer, plus an index. Files in the old format stay readable. Implementation: `temporal/compression` (stream), `codec/semstream` (writer), `index/*` (indexes), `codec/decoder` (reader).

## 1. How a file is laid out

```text
PIXEL | TEMPORAL_INDEX | SEMANTIC L0 seg 0 | L0 seg 1 | ... | SEMANTIC L1 seg 0 | ... | AI_INDEX | METADATA
```

- Every SEMANTIC section has the flag `FlagCompact` (bit 1) set in its section-table `flags`. Without it the section is plain Protobuf (Phase 1 and 2).
- **One stream per layer (C3).** Each layer has its own sections, its own dictionary and its own delta state. A file opened with `layers=[L0,L1]` never reads L2 or L3.
- **Segments.** A layer is cut into windows of `segment_seconds` (default 60; config `segment_seconds`). A block goes into the window its start time falls in. The section's `start`/`end` in the section table run from the earliest block start to the latest block end in the window (a pixel_ref's range counts too), so a long event keeps its window matching later queries. Ranges of neighbouring segments can overlap.
- **Segment number.** The position of a segment among the SEMANTIC sections of its layer, in table order. The writer writes each layer's segments in time order. Every index entry uses this number.
- **Empty document.** One compact `LayerAll` section with no blocks.
- `AI_INDEX` (type 6) has layer 0 and no time range.

## 2. The stream (`SVC` v1)

```text
"SVC" | version=1 | flags (bit0 = DEFLATE) | payload (DEFLATE-compressed if flag set)
```

Payload, using unsigned varints (`uv`), zigzag varints (`sv`) and length-prefixed strings:

```text
uv schema_major, uv schema_minor, uv layer, sv t_start, sv t_end
byte per_block_layer            1 = every block stores its layer (document mixes layers)
uv n_strings, n_strings x string   dictionary (index 0 is always "" and is not stored)
then the block lists, in this fixed order, each as: uv count, count x record
  entities, objects, texts, actions, events, relations, scenes, temporals, embeddings, attributes
```

DEFLATE is kept only when it makes the stream smaller.

### What each step does

| Step | Rule |
|---|---|
| Dictionary | Every string (class, action, relation and event names, OCR text, labels, captions) is stored once; records hold the index |
| Entity references | Blocks hold the integer entity id |
| Time deltas | Each timestamp / start is a delta from the previous block *of the same kind*; each end is a delta from its start |
| Box deltas | A box is four deltas from the previous box of the same entity (objects), or of the same source (texts, event regions) |
| `pixel_ref` (C4) | One flag byte, then only what differs from the block itself: `t_start` vs the block's time, `t_end` vs `t_start`, frame id as a delta from the previous frame id, box either "same as the block's box" (one bit) or deltas from it |
| Id lists | Deltas from the previous id in the list |
| Embedding vectors | Raw little-endian float32 |

Record layouts are in `temporal/compression/coder.go` (one walk serves encoder and decoder, so they cannot drift).

### Precision (the only loss)

| Value | Stored as | Error |
|---|---|---|
| confidence | 8 bits: 0 = absent, 1..255 = round(c × 254) + 1 | at most 1/508 |
| box coordinates (`bbox`, `region`, `pixel_ref.bbox`) | 16 bits per coordinate (fraction × 65535) | at most 1/131070 of the frame |

Everything else, including every timestamp, id, string and the order of blocks, is exact. The tested guarantee is `Decode(Encode(d))` is `proto.Equal` to `Quantize(d)`.

Not done: removing blocks that repeat exactly ("dedup" in the phase plan). Blocks that repeat their content already cost a few bytes after delta coding, and the temporal engine already collapses an entity's frames into one block per box change.

## 3. AI index (`AI_INDEX` section)

```text
"VIDX" | version=1 | blob entity | blob text | blob vector (empty = no embeddings)
```

All three refer to blocks by a **block reference**: layer, segment number, kind, ordinal inside the segment's document. Its text form is the public block id used by the API and `GetEvidence`: `L1.3.event.12`.

| Index | Maps | Used for |
|---|---|---|
| entity (`index/entity`) | entity id → type, lifetime, Entity block, segments that mention it | `GetEntity`, `GetObjects(t)` (reads only the segments with the entity's objects, newest first) |
| text (`index/text`) | stem → blocks with their start times, sorted by time | `SearchSemantic`. Covers OCR text, event / action / relation names, entity types, scene labels and context, attribute keys and values, captions. Object blocks are covered by their entity |
| vector (`index/vector`) | block → unit vector; brute-force cosine search | Phase 4 (search by meaning). Present only when the file has embeddings |

Time lookup needs no stored index: the section table holds each segment's range, and `index/temporal` answers "which segments overlap [a, b]" by binary search in O(log n + k).

Text search: lower-case, split on non-letters/digits, drop stopwords, crude stem (`writing`, `writes`, `write` meet). Rarer stems weigh more and a block matching several query stems scores above the sum of its parts.

## 4. Reading

`decoder.OpenSemantic(rd, layers...)` opens lazily. A query decodes only the segments it needs and caches them; `Stats()` reports segments decoded and bytes read. Files without an `AI_INDEX` (Phase 1/2) get the same index built in memory on first use, which reads all their segments once.

## 5. Config and tools

| What | How |
|---|---|
| Choose the format | `semantic_format`: `compact` (default) or `protobuf`; `virex-encode -semantic-format` |
| Window | `segment_seconds`; `-segment-seconds` |
| DEFLATE off | `no_deflate`; `-no-deflate` |
| See segments | `virex-decode f.virex -info` |
| Rate table (C3) and grounding cost (C4) | `virex-query f.virex rates` |
| Cost log (C1) | stages `semantic_compress` and `index_build` |

## 6. Status (Phase 3 close-out)

- Build and unit tests pass for `api`, `codec`, `index/*`, `temporal/*`, `cost`.
- `index_build` is logged in the cost log; it can finish in under 1 ms, so the integration test no longer requires a non-zero wall time for it.
- Rate table: run `virex-query <file>.virex rates` on a file encoded with the compact format. `benchmark/real_clip_full.virex` is a Phase 1 file with no semantic layers, so its table is empty.
- Not yet measured: per-stage compression ratios, random-access latency and decode time across all clips. These need a full-clip encode with the ML service running.
