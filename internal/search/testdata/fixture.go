// Package testdata builds synthetic v6 ink without a device or private notes.
package testdata

import (
	"encoding/binary"
	"math"
)

// Notebook uses two author IDs, five lines and one erased line. Changing the
// last counter simulates an edit while leaving the recognition input stable.
func Notebook(last uint64) []byte {
	le := binary.LittleEndian
	page := []byte("reMarkable .lines file, version=6          ")
	block := func(kind byte, body []byte) {
		page = le.AppendUint32(page, uint32(len(body)))
		page = append(page, 0, 1, 2, kind)
		page = append(page, body...)
	}
	authors := []byte{2}
	for i := byte(1); i <= 2; i++ {
		authors = append(authors, 0x0c, 19, 0, 0, 0, 16,
			0x44, 0x33, 0x22, 0x11, 0x66, 0x55, 0x88, 0x77,
			0x99, 0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, i, i, 0)
	}
	block(9, authors)
	left := []byte{0, 0}
	line := func(author byte, counter uint64, x float32, tool byte) {
		id := binary.AppendUvarint([]byte{author}, counter)
		header := append([]byte{0x1f, 0, 1, 0x2f}, id...)
		header = append(header, 0x3f)
		header = append(header, left...)
		header = append(header, 0x4f, 0, 0, 0x54, 0, 0, 0, 0, 0x6c)
		left = id
		body := []byte{3, 0x14, tool, 0, 0, 0, 0x24, 0, 0, 0, 0, 0x38}
		body = le.AppendUint64(body, math.Float64bits(1))
		body = append(body, 0x44, 0, 0, 0, 0, 0x5c, 28, 0, 0, 0)
		for _, y := range []float32{113, 226} {
			body = le.AppendUint32(body, math.Float32bits(x-702))
			body = le.AppendUint32(body, math.Float32bits(y))
			body = append(body, 1, 0, 1, 0, 1, 1)
		}
		body = append(body, 0x6f, 0, 0)
		block(5, append(le.AppendUint32(header, uint32(len(body))), body...))
	}
	line(1, 1123, 113, 2)
	line(1, 1124, 226, 2)
	line(1, 1130, 339, 2)
	line(1, 1140, 452, 2)
	line(2, last, 565, 2)
	line(2, 1200, 678, 6)
	return page
}

// Batch coordinates are returned in millimeters at 226 dpi. Provider IDs
// deliberately have no relation to the original line IDs.
const JIIX = `{
 "type":"Text","label":"echo echo-end!",
 "words":[
  {"label":"echo","items":[
    {"type":"stroke","id":"B","X":[25.4,25.4],"Y":[12.7,25.4]},
    {"type":"stroke","id":"A","X":[12.7,12.7],"Y":[12.7,25.4]}]},
  {"label":" "},
  {"label":"echo","items":[{"type":"stroke","id":"C","X":[38.1,38.1],"Y":[12.7,25.4]}]},
  {"label":"-"},
  {"label":"end","items":[{"type":"stroke","id":"D","X":[50.8,50.8],"Y":[12.7,25.4]}]},
  {"label":"!","items":[{"type":"stroke","id":"E","X":[63.5,63.5],"Y":[12.7,25.4]}]}
 ]}`
