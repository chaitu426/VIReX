// Package compression turns an SVIR document into the compact binary semantic stream
// stored in a .virex file, and back.
//
// The stream is the "semantic codec" half of VIReX. For one document (in practice one
// layer of one time segment, see codec/pipeline) it applies, in this order:
//
//  1. a dictionary: every string (class, action, relation and event names, OCR text,
//     captions) is stored once and referred to by a small integer;
//  2. entity references: blocks hold the integer entity id, never a name;
//  3. temporal delta coding: timestamps are zigzag varint deltas from the previous
//     block of the same kind, boxes are deltas from the previous box of the same
//     entity, pixel_ref fields are deltas from the block they belong to (C4);
//  4. quantisation: confidences to 8 bits, boxes to 16 bits per coordinate;
//  5. optionally DEFLATE over the whole payload.
//
// Decode(Encode(d)) equals Quantize(d): the only loss is the quantisation in step 4
// (confidence within 1/508, box coordinates within 1/131070 of the frame). Block order
// is kept exactly. Everything else, including every timestamp and id, is exact.
//
// The format is described in docs/semantic-stream-v1.md.
package compression
