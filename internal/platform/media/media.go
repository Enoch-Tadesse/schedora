// Package media checks uploaded files by their content and removes metadata
// such as GPS positions from images (TSP §4.9), using only the standard
// library. Pixels are never decoded, so nothing is recompressed and a small
// file cannot expand in memory.
package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image/jpeg"
	"image/png"
	"slices"
)

// Accepted content types.
const (
	JPEG = "image/jpeg"
	PNG  = "image/png"
	PDF  = "application/pdf"
)

// ErrUnsupported means the file is not a well-formed JPEG, PNG or PDF.
var ErrUnsupported = errors.New("media: not a JPEG, PNG or PDF file")

var (
	pngMagic = []byte("\x89PNG\r\n\x1a\n")
	pdfMagic = []byte("%PDF-")
)

// Clean identifies data by its magic bytes and returns the file to store.
// Images keep their pixels, colour profile and orientation and lose all other
// metadata, as well as anything appended after the image.
func Clean(data []byte) (contentType string, out []byte, err error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
			return "", nil, ErrUnsupported
		}
		out, err = cleanJPEG(data)
		return JPEG, out, err
	case bytes.HasPrefix(data, pngMagic):
		if _, err := png.DecodeConfig(bytes.NewReader(data)); err != nil {
			return "", nil, ErrUnsupported
		}
		out, err = cleanPNG(data)
		return PNG, out, err
	case bytes.HasPrefix(data, pdfMagic):
		return PDF, data, nil
	}
	return "", nil, ErrUnsupported
}

// JPEG markers.
const (
	mSOI   = 0xD8
	mEOI   = 0xD9
	mSOS   = 0xDA
	mRST0  = 0xD0
	mRST7  = 0xD7
	mTEM   = 0x01
	mAPP0  = 0xE0
	mAPP1  = 0xE1
	mAPP2  = 0xE2
	mAPP14 = 0xEE
	mAPP15 = 0xEF
	mCOM   = 0xFE
)

// cleanJPEG copies the segments that make up the image. Of the application
// segments only JFIF, the ICC profile and Adobe's colour transform are image
// data; the orientation is written back on its own.
func cleanJPEG(data []byte) ([]byte, error) {
	out := make([]byte, 0, len(data)+orientationSize)
	out = append(out, 0xFF, mSOI)
	orientation := uint16(1)
	at := len(out) // where the orientation goes: after JFIF, which must be first
	scanned := false
	for i := 2; ; {
		if i >= len(data) || data[i] != 0xFF {
			return nil, ErrUnsupported
		}
		for i < len(data) && data[i] == 0xFF { // fill bytes
			i++
		}
		if i >= len(data) {
			return nil, ErrUnsupported
		}
		marker := data[i]
		i++
		switch {
		case marker == mEOI:
			if !scanned {
				return nil, ErrUnsupported
			}
			out = append(out, 0xFF, mEOI)
			if orientation > 1 {
				out = slices.Insert(out, at, orientationSegment(orientation)...)
			}
			return out, nil
		case marker >= mRST0 && marker <= mRST7, marker == mTEM:
			continue // these have no length
		case marker == 0 || marker == mSOI:
			return nil, ErrUnsupported
		}
		if i+2 > len(data) {
			return nil, ErrUnsupported
		}
		size := int(binary.BigEndian.Uint16(data[i:]))
		if size < 2 || i+size > len(data) {
			return nil, ErrUnsupported
		}
		payload := data[i+2 : i+size]
		if marker == mAPP1 {
			if o := exifOrientation(payload); o != 0 {
				orientation = o
			}
		}
		if keepSegment(marker, payload) {
			out = append(out, 0xFF, marker)
			out = append(out, data[i:i+size]...)
			if marker == mAPP0 {
				at = len(out)
			}
		}
		i += size
		if marker == mSOS {
			scanned = true
			end := scanEnd(data, i)
			out = append(out, data[i:end]...)
			i = end
		}
	}
}

func keepSegment(marker byte, payload []byte) bool {
	switch {
	case marker == mAPP0:
		return bytes.HasPrefix(payload, []byte("JFIF\x00"))
	case marker == mAPP2:
		return bytes.HasPrefix(payload, []byte("ICC_PROFILE\x00"))
	case marker == mAPP14:
		return bytes.HasPrefix(payload, []byte("Adobe"))
	case marker > mAPP0 && marker <= mAPP15, marker == mCOM:
		return false
	}
	return true
}

// scanEnd finds the first marker after entropy-coded data that starts at i.
// 0xFF is escaped there as FF 00, and restart markers belong to the data.
func scanEnd(data []byte, i int) int {
	for ; i+1 < len(data); i++ {
		if data[i] != 0xFF {
			continue
		}
		if next := data[i+1]; next != 0 && next != 0xFF && (next < mRST0 || next > mRST7) {
			return i
		}
	}
	return len(data)
}

const (
	tagOrientation  = 0x0112
	orientationSize = 36
)

// exifOrientation returns the orientation in an Exif segment, or 0.
func exifOrientation(payload []byte) uint16 {
	tiff, ok := bytes.CutPrefix(payload, []byte("Exif\x00\x00"))
	if !ok || len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0
	}
	ifd := int64(order.Uint32(tiff[4:]))
	if ifd+2 > int64(len(tiff)) {
		return 0
	}
	entries := tiff[ifd+2:]
	for range order.Uint16(tiff[ifd:]) {
		if len(entries) < 12 {
			return 0
		}
		if order.Uint16(entries) == tagOrientation {
			if v := order.Uint16(entries[8:]); v >= 1 && v <= 8 {
				return v
			}
			return 0
		}
		entries = entries[12:]
	}
	return 0
}

// orientationSegment is an Exif segment that holds the orientation and nothing
// else. Without it, photos taken with a turned phone would lie on their side.
func orientationSegment(o uint16) []byte {
	b := []byte{0xFF, mAPP1, 0, orientationSize - 2}
	b = append(b, "Exif\x00\x00MM\x00\x2A"...)
	b = binary.BigEndian.AppendUint32(b, 8) // the first directory follows
	b = binary.BigEndian.AppendUint16(b, 1) // with one entry
	b = binary.BigEndian.AppendUint16(b, tagOrientation)
	b = binary.BigEndian.AppendUint16(b, 3) // of type SHORT
	b = binary.BigEndian.AppendUint32(b, 1)
	b = binary.BigEndian.AppendUint16(b, o)
	b = binary.BigEndian.AppendUint16(b, 0)
	return binary.BigEndian.AppendUint32(b, 0) // and no other directory
}

// pngImageChunks are the ancillary chunks that change how the image looks.
// Text, time, Exif and unknown chunks are dropped.
var pngImageChunks = []string{"tRNS", "gAMA", "cHRM", "sRGB", "iCCP", "cICP", "sBIT", "pHYs", "bKGD"}

func cleanPNG(data []byte) ([]byte, error) {
	out := make([]byte, 0, len(data))
	out = append(out, pngMagic...)
	hasPixels := false
	for rest := data[len(pngMagic):]; ; {
		if len(rest) < 12 {
			return nil, ErrUnsupported
		}
		size := int64(binary.BigEndian.Uint32(rest))
		if size > int64(len(rest))-12 {
			return nil, ErrUnsupported
		}
		chunk := rest[:size+12]
		rest = rest[size+12:]
		kind := string(chunk[4:8])
		if crc32.ChecksumIEEE(chunk[4:size+8]) != binary.BigEndian.Uint32(chunk[size+8:]) {
			return nil, ErrUnsupported
		}
		critical := kind[0]&0x20 == 0 // an upper-case first letter
		if critical || slices.Contains(pngImageChunks, kind) {
			out = append(out, chunk...)
		}
		hasPixels = hasPixels || kind == "IDAT"
		if kind == "IEND" {
			if !hasPixels {
				return nil, ErrUnsupported
			}
			return out, nil
		}
	}
}
