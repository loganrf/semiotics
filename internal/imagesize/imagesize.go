// Package imagesize reads the pixel size of a raster image from its header
// (spec EMB-3). It reads only the bytes that it needs, not the full image.
//
// The size is the size that a browser shows: for a JPEG file with an EXIF
// orientation of 5 to 8, and for an AVIF file with a rotation of 90 or 270
// degrees, the width and the height change places.
package imagesize

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif" // GIF headers
	_ "image/png" // PNG headers
	"io"
	"os"
	"path"
	"strings"
)

// Size is the size of an image in pixels.
type Size struct {
	Width, Height int
}

// maxDim refuses sizes that are not real. The value agrees with the maximum
// of most browsers.
const maxDim = 1 << 16

// Formats are the file extensions that Read supports, without the dot.
var Formats = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true,
	"webp": true, "avif": true, "bmp": true,
}

// Supported tells if Read can read the size of a file with this name.
func Supported(name string) bool {
	return Formats[strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")]
}

// File reads the size of the image in a file.
func File(name string) (Size, bool) {
	f, err := os.Open(name)
	if err != nil {
		return Size{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Size{}, false
	}
	return Read(f, st.Size())
}

// Read reads the size of an image. It finds the format from the content,
// not from the file name. ok is false for an unknown format or a header
// that is not valid.
func Read(r io.ReaderAt, size int64) (s Size, ok bool) {
	head := make([]byte, 32)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte{0xff, 0xd8}):
		s, ok = readJPEG(r, size)
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")), bytes.HasPrefix(head, []byte("GIF8")):
		c, _, err := image.DecodeConfig(io.NewSectionReader(r, 0, size))
		s, ok = Size{c.Width, c.Height}, err == nil
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		s, ok = readWebP(r)
	case bytes.HasPrefix(head, []byte("BM")):
		s, ok = readBMP(head)
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		s, ok = readAVIF(r, size)
	}
	if !ok || s.Width <= 0 || s.Height <= 0 || s.Width > maxDim || s.Height > maxDim {
		return Size{}, false
	}
	return s, true
}

// ---- JPEG ----

// maxJPEGScan limits the bytes that readJPEG reads before the frame header.
const maxJPEGScan = 16 << 20

func readJPEG(r io.ReaderAt, size int64) (Size, bool) {
	var s Size
	orientation := 1
	off := int64(2)
	buf := make([]byte, 4)
	for off < size && off < maxJPEGScan {
		if _, err := r.ReadAt(buf[:2], off); err != nil {
			return s, false
		}
		if buf[0] != 0xff {
			return s, false
		}
		marker := buf[1]
		if marker == 0xff { // fill byte
			off++
			continue
		}
		off += 2
		// Markers without a length.
		if marker == 0x01 || marker >= 0xd0 && marker <= 0xd8 {
			continue
		}
		if marker == 0xd9 || marker == 0xda { // end of image, start of scan
			return s, false
		}
		if _, err := r.ReadAt(buf[:2], off); err != nil {
			return s, false
		}
		length := int64(binary.BigEndian.Uint16(buf[:2]))
		if length < 2 {
			return s, false
		}
		switch {
		case isSOF(marker):
			seg := make([]byte, 5)
			if _, err := r.ReadAt(seg, off+2); err != nil {
				return s, false
			}
			s.Height = int(binary.BigEndian.Uint16(seg[1:3]))
			s.Width = int(binary.BigEndian.Uint16(seg[3:5]))
			if orientation >= 5 && orientation <= 8 {
				s.Width, s.Height = s.Height, s.Width
			}
			return s, true
		case marker == 0xe1 && length > 8:
			seg := make([]byte, length-2)
			if _, err := r.ReadAt(seg, off+2); err != nil {
				return s, false
			}
			if o, ok := exifOrientation(seg); ok {
				orientation = o
			}
		}
		off += length
	}
	return s, false
}

func isSOF(m byte) bool {
	return m >= 0xc0 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc
}

// exifOrientation reads the Orientation tag (0x0112) of IFD0 in an APP1
// segment.
func exifOrientation(seg []byte) (int, bool) {
	if !bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
		return 0, false
	}
	t := seg[6:]
	if len(t) < 8 {
		return 0, false
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0, false
	}
	if bo.Uint16(t[2:4]) != 42 {
		return 0, false
	}
	ifd := int(bo.Uint32(t[4:8]))
	if ifd < 8 || ifd+2 > len(t) {
		return 0, false
	}
	count := int(bo.Uint16(t[ifd : ifd+2]))
	for i := 0; i < count; i++ {
		e := ifd + 2 + 12*i
		if e+12 > len(t) {
			return 0, false
		}
		if bo.Uint16(t[e:e+2]) != 0x0112 {
			continue
		}
		if bo.Uint16(t[e+2:e+4]) != 3 { // SHORT
			return 0, false
		}
		v := int(bo.Uint16(t[e+8 : e+10]))
		return v, v >= 1 && v <= 8
	}
	return 0, false
}

// ---- WebP ----

func readWebP(r io.ReaderAt) (Size, bool) {
	b := make([]byte, 30)
	if n, _ := r.ReadAt(b, 0); n < 30 {
		return Size{}, false
	}
	d := b[20:]
	switch string(b[12:16]) {
	case "VP8 ":
		// Frame tag (3 bytes), start code 9d 01 2a, then 14-bit sizes.
		if d[3] != 0x9d || d[4] != 0x01 || d[5] != 0x2a {
			return Size{}, false
		}
		w := int(binary.LittleEndian.Uint16(d[6:8]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(d[8:10]) & 0x3fff)
		return Size{w, h}, true
	case "VP8L":
		if d[0] != 0x2f {
			return Size{}, false
		}
		v := binary.LittleEndian.Uint32(d[1:5])
		return Size{int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1}, true
	case "VP8X":
		w := int(d[4]) | int(d[5])<<8 | int(d[6])<<16
		h := int(d[7]) | int(d[8])<<8 | int(d[9])<<16
		return Size{w + 1, h + 1}, true
	}
	return Size{}, false
}

// ---- BMP ----

func readBMP(head []byte) (Size, bool) {
	if len(head) < 26 {
		return Size{}, false
	}
	switch hdr := binary.LittleEndian.Uint32(head[14:18]); {
	case hdr == 12: // BITMAPCOREHEADER
		return Size{int(binary.LittleEndian.Uint16(head[18:20])), int(binary.LittleEndian.Uint16(head[20:22]))}, true
	case hdr >= 40:
		w := int(int32(binary.LittleEndian.Uint32(head[18:22])))
		h := int(int32(binary.LittleEndian.Uint32(head[22:26])))
		if h < 0 { // top-down rows
			h = -h
		}
		return Size{w, h}, true
	}
	return Size{}, false
}

// ---- AVIF (ISO base media file format) ----

// maxMeta limits the size of the AVIF meta box that readAVIF reads.
const maxMeta = 1 << 20

type box struct {
	typ  string
	data []byte // content after the header
}

// boxes splits a byte slice into boxes. It stops at a box that is not valid.
func boxes(b []byte) []box {
	var out []box
	for len(b) >= 8 {
		size := uint64(binary.BigEndian.Uint32(b[:4]))
		typ := string(b[4:8])
		hdr := uint64(8)
		switch size {
		case 0:
			size = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return out
			}
			size, hdr = binary.BigEndian.Uint64(b[8:16]), 16
		}
		if size < hdr || size > uint64(len(b)) {
			return out
		}
		out = append(out, box{typ, b[hdr:size]})
		b = b[size:]
	}
	return out
}

func find(bs []box, typ string) (box, bool) {
	for _, b := range bs {
		if b.typ == typ {
			return b, true
		}
	}
	return box{}, false
}

func readAVIF(r io.ReaderAt, size int64) (Size, bool) {
	// Find the meta box at the top level. Read only the box headers of the
	// other boxes, for example a large mdat box.
	var meta []byte
	hdr := make([]byte, 16)
	brandOK := false
	for off := int64(0); off+8 <= size; {
		if _, err := r.ReadAt(hdr[:8], off); err != nil {
			return Size{}, false
		}
		bsize := int64(binary.BigEndian.Uint32(hdr[:4]))
		typ := string(hdr[4:8])
		hlen := int64(8)
		switch bsize {
		case 0:
			bsize = size - off
		case 1:
			if _, err := r.ReadAt(hdr[8:16], off+8); err != nil {
				return Size{}, false
			}
			bsize, hlen = int64(binary.BigEndian.Uint64(hdr[8:16])), 16
		}
		if bsize < hlen || off+bsize > size || bsize < 0 {
			return Size{}, false
		}
		if typ == "ftyp" || typ == "meta" {
			if bsize-hlen > maxMeta {
				return Size{}, false
			}
			data := make([]byte, bsize-hlen)
			if _, err := r.ReadAt(data, off+hlen); err != nil {
				return Size{}, false
			}
			if typ == "ftyp" {
				brandOK = avifBrand(data)
			} else {
				meta = data
				break
			}
		}
		off += bsize
	}
	if !brandOK || len(meta) < 4 {
		return Size{}, false
	}
	return avifSize(boxes(meta[4:])) // meta is a full box: skip version and flags
}

func avifBrand(ftyp []byte) bool {
	if len(ftyp) < 8 {
		return false
	}
	brands := [][]byte{ftyp[0:4]}
	for i := 8; i+4 <= len(ftyp); i += 4 {
		brands = append(brands, ftyp[i:i+4])
	}
	for _, b := range brands {
		if s := string(b); s == "avif" || s == "avis" || s == "mif1" {
			return true
		}
	}
	return false
}

// avifSize finds the ispe and irot properties of the primary item.
func avifSize(meta []box) (Size, bool) {
	iprp, ok := find(meta, "iprp")
	if !ok {
		return Size{}, false
	}
	inner := boxes(iprp.data)
	ipco, ok := find(inner, "ipco")
	if !ok {
		return Size{}, false
	}
	props := boxes(ipco.data)

	// The property indexes of the primary item, from pitm and ipma.
	var assoc []int
	if pitm, ok := find(meta, "pitm"); ok && len(pitm.data) >= 6 {
		var item uint32
		if pitm.data[0] == 0 {
			item = uint32(binary.BigEndian.Uint16(pitm.data[4:6]))
		} else if len(pitm.data) >= 8 {
			item = binary.BigEndian.Uint32(pitm.data[4:8])
		}
		if ipma, ok := find(inner, "ipma"); ok {
			assoc = ipmaProps(ipma.data, item)
		}
	}
	var s Size
	found, rot := false, 0
	use := func(p box) {
		switch p.typ {
		case "ispe":
			if len(p.data) >= 12 && !found {
				s.Width = int(binary.BigEndian.Uint32(p.data[4:8]))
				s.Height = int(binary.BigEndian.Uint32(p.data[8:12]))
				found = true
			}
		case "irot":
			if len(p.data) >= 1 {
				rot = int(p.data[0] & 3)
			}
		}
	}
	if assoc != nil {
		for _, i := range assoc {
			if i >= 1 && i <= len(props) {
				use(props[i-1])
			}
		}
	} else {
		// No association: use the first ispe property.
		for _, p := range props {
			if p.typ == "ispe" {
				use(p)
				break
			}
		}
	}
	if !found {
		return Size{}, false
	}
	if rot == 1 || rot == 3 { // 90 or 270 degrees
		s.Width, s.Height = s.Height, s.Width
	}
	return s, true
}

// ipmaProps returns the 1-based property indexes of one item.
func ipmaProps(b []byte, item uint32) []int {
	if len(b) < 8 {
		return nil
	}
	version, flags := b[0], b[3]
	count := binary.BigEndian.Uint32(b[4:8])
	p := 8
	for i := uint32(0); i < count; i++ {
		var id uint32
		if version < 1 {
			if p+2 > len(b) {
				return nil
			}
			id = uint32(binary.BigEndian.Uint16(b[p:]))
			p += 2
		} else {
			if p+4 > len(b) {
				return nil
			}
			id = binary.BigEndian.Uint32(b[p:])
			p += 4
		}
		if p+1 > len(b) {
			return nil
		}
		n := int(b[p])
		p++
		var out []int
		for j := 0; j < n; j++ {
			var idx int
			if flags&1 != 0 {
				if p+2 > len(b) {
					return nil
				}
				idx = int(binary.BigEndian.Uint16(b[p:]) & 0x7fff)
				p += 2
			} else {
				if p+1 > len(b) {
					return nil
				}
				idx = int(b[p] & 0x7f)
				p++
			}
			out = append(out, idx)
		}
		if id == item {
			if out == nil {
				out = []int{}
			}
			return out
		}
	}
	return nil
}
