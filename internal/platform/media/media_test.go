package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"testing"
)

func picture() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 40, 24))
	for x := range 40 {
		for y := range 24 {
			img.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 10), uint8(x * y), 255})
		}
	}
	return img
}

func jpegBytes(t testing.TB) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, picture(), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngBytes(t testing.TB) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, picture()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func segment(marker byte, payload string) []byte {
	b := []byte{0xFF, marker}
	b = binary.BigEndian.AppendUint16(b, uint16(len(payload)+2))
	return append(b, payload...)
}

func chunk(kind, payload string) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
	b = append(b, kind+payload...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// exif is an Exif block with an orientation, in either byte order, followed by
// something that must not survive.
func exif(order binary.AppendByteOrder, o uint16) string {
	mark := "MM"
	if order == binary.AppendByteOrder(binary.LittleEndian) {
		mark = "II"
	}
	b := order.AppendUint16([]byte("Exif\x00\x00"+mark), 42)
	b = order.AppendUint32(b, 8)
	b = order.AppendUint16(b, 2)
	b = append(b, make([]byte, 12)...) // some other tag
	b = order.AppendUint16(b, tagOrientation)
	b = order.AppendUint16(b, 3)
	b = order.AppendUint32(b, 1)
	b = order.AppendUint16(b, o)
	b = append(b, 0, 0, 0, 0, 0, 0)
	return string(b) + "GPS 9.0108N 38.7613E"
}

func samePixels(t *testing.T, a, b []byte) {
	t.Helper()
	x, _, err := image.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	y, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("cleaned file does not decode: %v", err)
	}
	for px := range 40 {
		for py := range 24 {
			if x.At(px, py) != y.At(px, py) {
				t.Fatalf("pixel %d,%d changed", px, py)
			}
		}
	}
}

func TestClean_JPEGKeepsThePictureAndDropsTheRest(t *testing.T) {
	plain := jpegBytes(t)
	for name, order := range map[string]binary.AppendByteOrder{"big endian": binary.BigEndian, "little endian": binary.LittleEndian} {
		dirty := slices.Concat(plain[:2],
			segment(0xE0, "JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"),
			segment(0xE1, exif(order, 6)),
			segment(0xE1, "http://ns.adobe.com/xap/1.0/\x00GPS in XMP"),
			segment(0xE2, "ICC_PROFILE\x00profile"), segment(0xE2, "MPF\x00GPS"),
			segment(0xED, "Photoshop GPS"), segment(0xFE, "a comment with GPS"),
			plain[2:], []byte("GPS after the end"))
		kind, clean, err := Clean(dirty)
		if err != nil || kind != JPEG {
			t.Fatalf("%s: Clean = %s, %v", name, kind, err)
		}
		if bytes.Contains(clean, []byte("GPS")) {
			t.Errorf("%s: metadata survived", name)
		}
		if !bytes.Contains(clean, []byte("ICC_PROFILE")) {
			t.Errorf("%s: colour profile lost", name)
		}
		i := bytes.Index(clean, []byte("Exif"))
		if i < 0 || exifOrientation(clean[i:]) != 6 {
			t.Errorf("%s: orientation lost", name)
		}
		if !bytes.HasPrefix(clean[2:], []byte{0xFF, 0xE0}) {
			t.Errorf("%s: JFIF is no longer first", name)
		}
		samePixels(t, plain, clean)
		if _, again, err := Clean(clean); err != nil || !bytes.Equal(again, clean) {
			t.Errorf("%s: cleaning twice changes the file (%v)", name, err)
		}
	}
	if _, clean, err := Clean(plain); err != nil || !bytes.Equal(clean, plain) {
		t.Errorf("a picture without metadata changed (%v)", err)
	}
	if len(orientationSegment(3)) != orientationSize {
		t.Error("orientationSize is wrong")
	}
}

func TestClean_PNGDropsExifAndText(t *testing.T) {
	plain := pngBytes(t)
	afterHeader := len(pngMagic) + 25
	dirty := slices.Concat(plain[:afterHeader],
		chunk("gAMA", "\x00\x00\xb1\x8f"), chunk("eXIf", "MM\x00\x2A GPS"), chunk("tEXt", "Comment\x00GPS"), chunk("zzZz", "GPS"),
		plain[afterHeader:], []byte("GPS after the end"))
	kind, clean, err := Clean(dirty)
	if err != nil || kind != PNG {
		t.Fatalf("Clean = %s, %v", kind, err)
	}
	if bytes.Contains(clean, []byte("GPS")) || bytes.Contains(clean, []byte("eXIf")) {
		t.Error("metadata survived")
	}
	if !bytes.Contains(clean, []byte("gAMA")) {
		t.Error("gamma lost")
	}
	samePixels(t, plain, clean)
}

func TestClean_RefusesWhatIsNotAnImageOrPDF(t *testing.T) {
	jpg, pngFile := jpegBytes(t), pngBytes(t)
	broken := bytes.Clone(pngFile)
	broken[len(broken)-20] ^= 0xFF
	for name, data := range map[string][]byte{
		"nothing":               nil,
		"a renamed executable":  []byte("MZ\x90\x00\x03 This program cannot be run in DOS mode."),
		"html":                  []byte("<html><script>alert(1)</script>"),
		"svg":                   []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		"gif":                   []byte("GIF89a\x01\x00\x01\x00"),
		"only a JPEG marker":    {0xFF, 0xD8, 0xFF},
		"a JPEG without a scan": jpg[:bytes.Index(jpg, []byte{0xFF, 0xDA})],
		"half a JPEG":           jpg[:len(jpg)/2],
		"half a PNG":            pngFile[:len(pngFile)/2],
		"a damaged PNG":         broken,
	} {
		if kind, _, err := Clean(data); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: accepted as %q (%v)", name, kind, err)
		}
	}
	pdf := []byte("%PDF-1.7\n1 0 obj")
	if kind, out, err := Clean(pdf); err != nil || kind != PDF || !bytes.Equal(out, pdf) {
		t.Errorf("PDF = %q, %v", kind, err)
	}
}

func FuzzClean(f *testing.F) {
	f.Add(jpegBytes(f))
	f.Add(pngBytes(f))
	f.Add(slices.Concat([]byte{0xFF, 0xD8}, segment(0xE1, exif(binary.LittleEndian, 8)), jpegBytes(f)[2:]))
	f.Fuzz(func(t *testing.T, data []byte) {
		kind, out, err := Clean(data)
		if err != nil {
			return
		}
		// A shorter file, or one with the orientation written back.
		if len(out) > len(data)+orientationSize {
			t.Fatalf("grew from %d to %d", len(data), len(out))
		}
		if again, _, err := Clean(out); err != nil || again != kind {
			t.Fatalf("result is not accepted: %s, %v", again, err)
		}
	})
}
