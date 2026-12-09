# VIReX: test it end to end (Phase 1 to 3)

Real models only (YOLO for objects, EasyOCR for text). Run everything from the repo root in Git Bash, Linux or macOS. Stop at the first failing step.

## 1. Install
| Tool | Check |
|---|---|
| Go 1.24+ | `go version` |
| FFmpeg + ffprobe with libx264 | `ffmpeg -version` |
| Docker with Compose v2 | `docker compose version` |
| About 6 GB disk, internet (first build) | |

```bash
git clone <repo-url> clproject && cd clproject
git checkout phase3-compression-api
```

## 2. Build and unit-test
```bash
go build -o bin/ ./cmd/...
go test -count=1 ./api ./codec/... ./index/... ./temporal/... ./cmd/... ./cost/...
```
Pass: every package says `ok`.

## 3. Start the ML service (real models)
```bash
docker compose up -d --build
docker compose ps
```
Pass: `detector` and `ocr` are `healthy` (1 to 3 minutes, the first build downloads about 2 GB).

Quick check on any photo with a person and some text, saved as `frame.jpg`:
```bash
curl -s -X POST --data-binary @frame.jpg -H "Content-Type: image/jpeg" localhost:8001/detect
curl -s -X POST --data-binary @frame.jpg -H "Content-Type: image/jpeg" localhost:8002/ocr
```
Pass: `/detect` lists `"class":"person"`, `/ocr` returns the text in the image.

## 4. Encode a video
Use a real clip of 1 to 3 minutes, ideally a person walking in or a lecture slide, saved as `clip.mp4`.
```bash
bin/virex-encode clip.mp4 -o clip.virex -semantic ml -cost-log cost.jsonl
```
Pass: it prints sampled frames, models, entities, events, text blocks and `ml calls`, and writes `clip.virex`. The default format is the compact Phase 3 stream.

Check the file and that it still plays:
```bash
bin/virex-decode clip.virex -info
bin/virex-decode clip.virex -o clip.out.mp4
```

## 5. Query it (Phase 3)
```bash
bin/virex-query clip.virex info
bin/virex-query clip.virex timeline
bin/virex-query clip.virex at -t 10.5
bin/virex-query clip.virex objects -t 10.5
bin/virex-query clip.virex text -t 10.5
bin/virex-query clip.virex events -start 0 -end 30
bin/virex-query clip.virex search person
bin/virex-query clip.virex frame -t 10.5 -o frame.jpg
bin/virex-query clip.virex rates
```
Pass:
- `at` and `objects` show the right entities for that time. `frame` writes a picture.
- `search` finds blocks. Take a `block` id from the output and run `bin/virex-query clip.virex evidence BLOCK -frame f.jpg -crop c.jpg`. The crop should show the thing the block describes.
- `rates` prints bytes per layer. Semantic bytes should be small next to the pixel bytes.

Only some layers, and how much was read:
```bash
bin/virex-query clip.virex at -t 10.5 -layers L0,L1 -stats
```
Pass: the stats line shows fewer segments and bytes than reading all layers.

## 6. HTTP API
```bash
bin/virex-server -dir . -addr 127.0.0.1:8080
```
In a second terminal (the video id is the file name without `.virex`):
```bash
curl localhost:8080/healthz
curl localhost:8080/videos
curl "localhost:8080/video/clip/at?t=10.5"
curl "localhost:8080/video/clip/events?start=0&end=30"
curl "localhost:8080/video/clip/search?q=person"
curl "localhost:8080/video/clip/timeline?layers=L0,L1"
curl -o f.jpg "localhost:8080/video/clip/frame?t=10.5"
```
Pass: JSON answers that match the CLI output. The full list of routes is at `localhost:8080/openapi.yaml`.

## 7. Stop
```bash
docker compose down
```

## If something fails
| Symptom | Fix |
|---|---|
| `ffmpeg` or `ffprobe` not found | Install FFmpeg and put it on PATH |
| Encoder says the ML service is unreachable | `docker compose ps`; wait until both are healthy; check ports 50051 and 50052 are free |
| Docker build fails | Send `docker compose build` output |
| A command fails | Send the command and its full output |

`virex-query` only reads Phase 3 (compact) files fully. Re-encode older `.virex` files with step 4.
