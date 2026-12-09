package decoder

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"os/exec"
	"sort"
	"strconv"

	"virex/codec/container"
)

// Frame is one decoded picture.
type Frame struct {
	JPEG []byte
	PTS  int64 // presentation time of the frame, ticks
	// DecodeIndex is the frame's position in the pixel stream (decode order).
	DecodeIndex int
}

// extractFrame decodes the frame being shown at pts. It reads from the nearest key frame
// at or before it up to the frame (plus the few frames after it that B-frame reordering
// needs) from the PIXEL section, and decodes only those with ffmpeg. The pixel stream's
// GOPs are closed (see codec/pixel), so no earlier data is needed.
func extractFrame(ctx context.Context, rd *container.Reader, fi *container.FrameIndex, px container.SectionEntry, pts int64) (*Frame, error) {
	target, err := fi.FrameAt(pts)
	if err != nil {
		return nil, err
	}
	key, err := fi.SeekKey(target)
	if err != nil {
		return nil, err
	}
	// Collect the frames from the key frame to the end of the target's reorder window,
	// but never past the next key frame (the next GOP).
	var recs []container.FrameRecord
	targetRec := container.FrameRecord{}
	for i := key; i < fi.Count && i <= target+container.MaxReorder; i++ {
		r, err := fi.At(i)
		if err != nil {
			return nil, err
		}
		if i > key && r.IsKey() {
			break
		}
		if i == target {
			targetRec = r
		}
		recs = append(recs, r)
	}
	// ffmpeg writes frames in display order, so the target is the one with this many
	// earlier presentation times in the fed set.
	rank := 0
	for _, r := range recs {
		if r.PTS < targetRec.PTS {
			rank++
		}
	}

	var in bytes.Buffer
	sr := rd.Open(px)
	for _, r := range recs {
		if r.Offset+uint64(r.Size) > px.Length {
			return nil, fmt.Errorf("decoder: frame lies outside the pixel section")
		}
		buf := make([]byte, r.Size)
		if _, err := sr.ReadAt(buf, int64(r.Offset)); err != nil {
			return nil, err
		}
		in.Write(buf)
	}

	cmd := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-nostdin", "-f", "h264", "-i", "pipe:0",
		"-vf", `select=eq(n\,`+strconv.Itoa(rank)+")", "-fps_mode", "passthrough", "-frames:v", "1",
		"-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "2", "pipe:1")
	cmd.Stdin = &in
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("decoder: ffmpeg could not decode the frame: %v: %s", err, errb.String())
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("decoder: ffmpeg produced no picture for t=%d", pts)
	}
	return &Frame{JPEG: out.Bytes(), PTS: targetRec.PTS, DecodeIndex: target}, nil
}

// displayOrder returns every frame's presentation time in display order.
func displayOrder(fi *container.FrameIndex) ([]int64, error) {
	recs, err := fi.All()
	if err != nil {
		return nil, err
	}
	out := make([]int64, len(recs))
	for i, r := range recs {
		out[i] = r.PTS
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// CropJPEG cuts the region box (normalised x, y, w, h) out of a JPEG and re-encodes it.
func CropJPEG(b []byte, x, y, w, h float64) ([]byte, error) {
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	bounds := img.Bounds()
	W, H := float64(bounds.Dx()), float64(bounds.Dy())
	r := image.Rect(
		bounds.Min.X+int(x*W), bounds.Min.Y+int(y*H),
		bounds.Min.X+int((x+w)*W+0.5), bounds.Min.Y+int((y+h)*H+0.5),
	).Intersect(bounds)
	if r.Empty() {
		return nil, fmt.Errorf("decoder: region is empty")
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, fmt.Errorf("decoder: cannot crop this image type")
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, sub.SubImage(r), &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
