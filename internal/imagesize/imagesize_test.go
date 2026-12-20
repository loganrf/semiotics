package imagesize

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func img(w, h int) image.Image {
	m := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
	return m
}

func encPNG(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, img(w, h)); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encGIF(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := gif.Encode(&b, img(w, h), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encJPEG(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withExif puts an APP1 segment with an orientation after the SOI marker.
func withExif(jpg []byte, order string, orientation uint16) []byte {
	var bo binary.ByteOrder = binary.LittleEndian
	if order == "MM" {
		bo = binary.BigEndian
	}
	tiff := make([]byte, 8+2+12*2+4)
	copy(tiff, order)
	bo.PutUint16(tiff[2:], 42)
	bo.PutUint32(tiff[4:], 8)
	bo.PutUint16(tiff[8:], 2)
	// An unrelated tag first (ImageWidth, LONG).
	e := tiff[10:]
	bo.PutUint16(e[0:], 0x0100)
	bo.PutUint16(e[2:], 4)
	bo.PutUint32(e[4:], 1)
	bo.PutUint32(e[8:], 999)
	e = tiff[22:]
	bo.PutUint16(e[0:], 0x0112)
	bo.PutUint16(e[2:], 3)
	bo.PutUint32(e[4:], 1)
	bo.PutUint16(e[8:], orientation)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	seg = append(seg, payload...)
	out := append([]byte{}, jpg[:2]...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func riff(chunk string, data []byte) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WEBP" + chunk)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, data...)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func webpVP8(w, h int) []byte {
	d := []byte{0x10, 0x02, 0x00, 0x9d, 0x01, 0x2a}
	d = binary.LittleEndian.AppendUint16(d, uint16(w))
	d = binary.LittleEndian.AppendUint16(d, uint16(h))
	return riff("VP8 ", append(d, 0, 0))
}

func webpVP8L(w, h int) []byte {
	v := uint32(w-1) | uint32(h-1)<<14
	d := binary.LittleEndian.AppendUint32([]byte{0x2f}, v)
	return riff("VP8L", append(d, 0, 0, 0, 0, 0))
}

func webpVP8X(w, h int) []byte {
	d := []byte{0x10, 0, 0, 0,
		byte(w - 1), byte((w - 1) >> 8), byte((w - 1) >> 16),
		byte(h - 1), byte((h - 1) >> 8), byte((h - 1) >> 16)}
	return riff("VP8X", d)
}

func bmp(w, h int32, hdr uint32) []byte {
	b := []byte("BM")
	b = append(b, make([]byte, 12)...)
	b = binary.LittleEndian.AppendUint32(b, hdr)
	if hdr == 12 {
		b = binary.LittleEndian.AppendUint16(b, uint16(w))
		b = binary.LittleEndian.AppendUint16(b, uint16(h))
		return append(b, make([]byte, 8)...)
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(w))
	b = binary.LittleEndian.AppendUint32(b, uint32(h))
	return append(b, make([]byte, 40)...)
}

func mkbox(typ string, data ...[]byte) []byte {
	body := bytes.Join(data, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

func full(version byte, flags uint32, rest ...[]byte) []byte {
	b := []byte{version, byte(flags >> 16), byte(flags >> 8), byte(flags)}
	return append(b, bytes.Join(rest, nil)...)
}

func u16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

func ispe(w, h uint32) []byte { return mkbox("ispe", full(0, 0, u32(w), u32(h))) }

// avif makes a file with two items. The primary item (ID 2) has the
// properties 2 and 3 (an ispe and, if rot >= 0, an irot). Item 1 is a
// thumbnail with property 1.
func avif(w, h uint32, rot int) []byte {
	props := [][]byte{ispe(16, 16), ispe(w, h)}
	if rot >= 0 {
		props = append(props, mkbox("irot", []byte{byte(rot)}))
	}
	assocPrimary := []byte{1, 0x82} // one association: property 2, essential
	if rot >= 0 {
		assocPrimary = []byte{2, 0x82, 0x03} // and property 3
	}
	ipma := mkbox("ipma", full(0, 0, u32(2), u16(1), []byte{1, 0x01}, u16(2), assocPrimary))
	meta := mkbox("meta", full(0, 0,
		mkbox("hdlr", full(0, 0, u32(0), []byte("pict"), make([]byte, 13))),
		mkbox("pitm", full(0, 0, u16(2))),
		mkbox("iprp", mkbox("ipco", props...), ipma),
	))
	ftyp := mkbox("ftyp", []byte("avif"), u32(0), []byte("mif1miaf"))
	mdat := mkbox("mdat", make([]byte, 100))
	return bytes.Join([][]byte{ftyp, meta, mdat}, nil)
}

func TestRead(t *testing.T) {
	jpg := encJPEG(t, 40, 30)
	tests := []struct {
		name string
		data []byte
		want Size
		ok   bool
	}{
		{"png", encPNG(t, 300, 200), Size{300, 200}, true},
		{"gif", encGIF(t, 17, 9), Size{17, 9}, true},
		{"jpeg", jpg, Size{40, 30}, true},
		{"jpeg orientation 1", withExif(jpg, "II", 1), Size{40, 30}, true},
		{"jpeg orientation 3", withExif(jpg, "MM", 3), Size{40, 30}, true},
		{"jpeg orientation 6", withExif(jpg, "II", 6), Size{30, 40}, true},
		{"jpeg orientation 8", withExif(jpg, "MM", 8), Size{30, 40}, true},
		{"jpeg orientation not valid", withExif(jpg, "II", 9), Size{40, 30}, true},
		{"webp lossy", webpVP8(640, 480), Size{640, 480}, true},
		{"webp lossless", webpVP8L(1000, 3), Size{1000, 3}, true},
		{"webp extended", webpVP8X(5000, 70), Size{5000, 70}, true},
		{"bmp", bmp(120, 80, 40), Size{120, 80}, true},
		{"bmp top-down", bmp(120, -80, 124), Size{120, 80}, true},
		{"bmp core", bmp(12, 34, 12), Size{12, 34}, true},
		{"avif", avif(1920, 1080, -1), Size{1920, 1080}, true},
		{"avif rotate 90", avif(1920, 1080, 1), Size{1080, 1920}, true},
		{"avif rotate 180", avif(1920, 1080, 2), Size{1920, 1080}, true},
		{"empty", nil, Size{}, false},
		{"text", []byte("hello, this is not an image at all"), Size{}, false},
		{"truncated png", encPNG(t, 3, 3)[:20], Size{}, false},
		{"truncated jpeg", jpg[:10], Size{}, false},
		{"truncated webp", webpVP8X(5, 5)[:24], Size{}, false},
		{"zero width", webpVP8(0, 10), Size{}, false},
		{"mp4 is not avif", mkbox("ftyp", []byte("isom"), u32(0), []byte("isomiso2")), Size{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Read(bytes.NewReader(tt.data), int64(len(tt.data)))
			if ok != tt.ok || got != tt.want {
				t.Fatalf("Read = %v, %v; want %v, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestSupported(t *testing.T) {
	for name, want := range map[string]bool{
		"a.PNG": true, "b.jpeg": true, "c.webp": true, "d.avif": true, "e.bmp": true,
		"f.svg": false, "g.pdf": false, "png": false,
	} {
		if got := Supported(name); got != want {
			t.Errorf("Supported(%q) = %v", name, got)
		}
	}
}

// FuzzRead makes sure that Read does not panic and does not read for a long
// time on input that is not valid.
func FuzzRead(f *testing.F) {
	for _, seed := range [][]byte{
		withExif([]byte{0xff, 0xd8, 0xff, 0xc0, 0, 11, 8, 0, 10, 0, 20, 1, 1, 0x11, 0}, "II", 6),
		webpVP8(4, 4), webpVP8L(4, 4), webpVP8X(4, 4), bmp(4, 4, 40), avif(4, 4, 1),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		s, ok := Read(bytes.NewReader(b), int64(len(b)))
		if ok && (s.Width <= 0 || s.Height <= 0) {
			t.Fatalf("ok with size %v", s)
		}
	})
}
