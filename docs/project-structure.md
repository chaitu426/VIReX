# Project Structure — VIReX

The code is a **Go module** named `virex` (Go core) plus a **Python ML service**. Each folder has one job. The "Phase" column says when you first write code there.

```text
clproject/
├── go.mod                     Go module "virex" (Go 1.22)
├── cmd/                       Command-line programs (one folder each)
│   ├── virex-encode/            video -> .virex
│   ├── virex-decode/            .virex -> video
│   ├── virex-query/             ask questions of a .virex from the terminal
│   └── virex-server/            HTTP API and upload server
├── codec/                     The codec itself
│   ├── encoder/                 ingestion with FFmpeg, drives the pipelines
│   ├── decoder/                 rebuilds frames and the semantic graph
│   ├── container/               .virex reader and writer
│   ├── scheduler/               frame flow with bounded channels
│   ├── pipeline/                wires ingest, pixel, sampler and container into one encode
│   ├── sampler/                 which frames get semantic analysis
│   └── pixel/                   H.264 pixel stream and key frames
├── semantic/                  Go clients for the ML service
│   ├── objects/  ocr/  scene/  embedding/
├── temporal/                  Turning detections into meaning over time
│   ├── tracker/  engine/  graph/  compression/
├── svir/schema/               SVIR Protobuf definitions (svir.proto) and generated code
├── index/                     Indexes stored in the file
│   ├── temporal/  entity/  text/  vector/
├── api/                       Semantic Video API
├── workers/                   Background jobs, queue, retries
├── storage/                   Files on disk
├── cost/                      Cost logger (C1)
├── proto/                     Other Protobuf files, for example ml.proto (Go <-> Python)
├── ml-service/                Python ML service (FastAPI, later gRPC)
│   ├── app/main.py              /health endpoint to start
│   └── requirements.txt
├── configs/                   Config files (sampling rate, CRF, model names)
├── scripts/                   make-testclips.ps1, framebench, printframes
├── tests/
│   ├── integration/             end-to-end Go tests
│   └── testdata/
│       ├── clips/               test videos (not committed, see .gitignore)
│       └── ground-truth/        hand-made labels and benchmark questions (C2)
├── benchmark/                 Benchmark package for release (C2)
├── docs/                      Phase plans, tech stack, why-virex, this file
├── research/                  Team research notes, one folder per person
├── arch-digrams/              Architecture diagrams (HTML)
└── .archify/                  Diagram build output
```

## Who calls whom

```text
cmd/virex-encode
   └─ codec/pipeline ── codec/encoder ─┬─ codec/scheduler ─ codec/sampler ─ semantic/* ──(gRPC)──> ml-service
                     │                                        │
                     │                                   temporal/tracker, engine, graph
                     │                                        │
                     │                                   temporal/compression ── svir/schema
                     └─ codec/pixel (FFmpeg H.264)                 │
                                          └──────────> codec/container  ──> .virex file

cmd/virex-decode / virex-query / virex-server
   └─ codec/decoder ── codec/container ── index/*
   └─ api, workers (server only)
```

Rules to keep it clean:
- `svir/schema` and `codec/container` depend on nothing else in the project.
- `semantic/*` only talks to the ML service. It never touches the container.
- `cmd/*` only wires things together. Put real logic in packages.
- The `codec` packages must not import `api` or `workers`.

## What each phase touches

| Phase | Folders you start filling in |
|---|---|
| 1 | `codec/encoder`, `codec/scheduler`, `codec/sampler`, `codec/pixel`, `codec/container`, `svir/schema`, `cost`, `cmd/virex-encode`, `cmd/virex-decode`, `tests` |
| 2 | `ml-service`, `proto`, `semantic/*`, `temporal/tracker`, `temporal/engine`, `temporal/graph`, `tests/testdata/ground-truth` |
| 3 | `temporal/compression`, `index/*`, `codec/decoder`, `api`, `cmd/virex-query` |
| 4 | `workers`, `cmd/virex-server`, `storage`, `benchmark` |

## Conventions
- **Names:** Go packages are lowercase, one word. Commands are `virex-<verb>`.
- **Each Go folder has a `doc.go`** that states the package's job. Delete or extend it when you add real code.
- **Tests** sit next to the code as `*_test.go`. Only end-to-end tests go in `tests/integration`.
- **Test videos** are not committed. Keep the list of clips and where to get them in `tests/testdata/clips/README.md`.
- **Generated code** (Protobuf) goes next to its `.proto` file and is committed.
- **Module path:** `virex` is a local name. If the code moves to GitHub, change it once in `go.mod` and update the imports.

## Setup checklist

```text
[ ] Install Go 1.22+          then run:  go build ./...
[ ] Install FFmpeg + ffprobe  (with libx264), add to PATH
[ ] Install protoc, protoc-gen-go, protoc-gen-go-grpc
[ ] Python 3.10+:  cd ml-service && python -m venv .venv && .venv\Scripts\activate && pip install -r requirements.txt
[ ] Run the ML service:  uvicorn app.main:app --reload   (check http://localhost:8000/health)
```

Go, FFmpeg and protoc are installed on the Phase 1 machine and `go build ./...` passes. Regenerate the schema with:
`protoc -I svir/schema --go_out=svir/schema --go_opt=paths=source_relative svir/schema/svir.proto`

## Phase 2 additions

```text
proto/ml/v1/ml.proto       Go <-> Python contract (ObjectDetector, TextReader); Go stubs committed
ml-service/                Python service + Dockerfile (build context is the repo root)
docker-compose.yml         detector (:50051) and ocr (:50052); .gpu.yml and .fake.yml overrides
semantic/mlclient          gRPC transport: retries, timeouts, image encoding
semantic/objects, ocr      typed clients (Detector / Reader interfaces)
semantic/analyze           parallel, ordered analysis of sampled frames; OCR reuse for unchanged frames
semantic/mltest            in-process fake ML server for tests
temporal/tracker           object tracker (IoU + Hungarian) and text tracker
temporal/engine            events, actions, relations (rules: docs/phase-2-rules.md)
temporal/graph             semantic graph, timelines, SVIR generation
configs/phase2.json        full config for virex-encode -semantic ml
```

Run the ML containers: `docker compose up -d`; see `docs/phase-2-summary.md` section 4.

## Phase 3 additions

```text
internal/wire              varints, strings and an error-remembering reader, shared by the stream and the indexes
temporal/compression       SVIR -> compact binary stream and back (dictionary, deltas, quantisation, DEFLATE)
codec/semstream            write side: split by layer, cut into time segments, compress, build the AI index
index/                     BlockRef and Source (shared); temporal (time -> segments), entity, text, vector, bundle (AI_INDEX section)
codec/decoder              semantic.go: lazy segment reader; frame.go: frame at time t via ffmpeg from the nearest key frame;
                           unified.go: UnifiedVideo (frames + semantics at a time, search, evidence); view.go: API types; rates.go: rate table
api/                       HTTP handlers, directory library, openapi.yaml
cmd/virex-query            terminal front end to UnifiedVideo
cmd/virex-server           HTTP server for a directory of .virex files
tests/fixture              builds a real .virex (clip + fake ML server) for decoder, API and CLI tests
```

Dependencies still point one way: `api` and `cmd/*` use `codec/decoder`; `codec/decoder` uses `codec/container`, `index/*` and `temporal/compression`; the indexes and the compressor use only `svir/schema` and `internal/wire`. `codec/pipeline` uses `codec/semstream` to write what `codec/decoder` reads.
