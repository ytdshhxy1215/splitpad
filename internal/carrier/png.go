package carrier

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
)

const (
	MaxPNGBytes  = 64 << 20
	MaxPNGSide   = 16384
	MaxPNGPixels = 16_000_000

	// Row-major R, G, B low bits, most significant bit of each byte first.
	// SPN1 | uint32 big-endian byte length | SHA-256 | complete ciphertext.
	pngMagic  = "SPN1"
	pngHeader = len(pngMagic) + 4 + sha256.Size
)

var (
	errPNG      = errors.New("carrier: invalid or unsupported PNG")
	errPNGFrame = errors.New("carrier: missing or damaged PNG payload")
)

// PNG holds a decoded static image with straight, 8-bit color channels.
// Use a separate image per operation. Embed modifies the in-memory pixels.
type PNG struct {
	img *image.NRGBA
}

// DecodePNG bounds the input before pixel allocation. Reject 16-bit samples
// and animation to avoid silently discarding precision or entire frames.
func DecodePNG(data []byte) (*PNG, error) {
	if len(data) > MaxPNGBytes {
		return nil, errPNG
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > MaxPNGSide || cfg.Height > MaxPNGSide ||
		cfg.Width*cfg.Height > MaxPNGPixels || !staticPNG(data) {
		return nil, errPNG
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errPNG
	}
	var indices []byte
	var palette [256]color.NRGBA
	switch im := src.(type) {
	case *image.NRGBA:
		return &PNG{img: im}, nil
	case *image.RGBA:
		// image/png uses RGBA only for opaque RGB. No unpremultiplication.
		return &PNG{img: &image.NRGBA{Pix: im.Pix, Stride: im.Stride, Rect: im.Rect}}, nil
	case *image.Gray:
		indices = im.Pix
		for i := range palette {
			palette[i] = color.NRGBA{R: byte(i), G: byte(i), B: byte(i), A: 255}
		}
	case *image.Paletted:
		// Preserve straight RGB even for transparent palette entries.
		indices = im.Pix
		for i, c := range im.Palette {
			palette[i] = color.NRGBAModel.Convert(c).(color.NRGBA)
		}
	default:
		return nil, errPNG
	}
	out := image.NewNRGBA(src.Bounds())
	for i, index := range indices {
		c := palette[index]
		pix := out.Pix[4*i : 4*i+4]
		pix[0], pix[1], pix[2], pix[3] = c.R, c.G, c.B, c.A
	}
	return &PNG{img: out}, nil
}

// DecodeConfig has checked the signature and IHDR. The standard decoder
// checks CRCs but ignores APNG chunks and stops reading at IEND.
func staticPNG(data []byte) bool {
	if len(data) < 33 || string(data[12:16]) != "IHDR" || data[24] > 8 {
		return false
	}
	for chunks := data[33:]; len(chunks) >= 12; {
		n := binary.BigEndian.Uint32(chunks)
		if n > uint32(len(chunks)-12) {
			return false
		}
		switch string(chunks[4:8]) {
		case "acTL", "fcTL", "fdAT":
			return false
		case "IEND":
			return n == 0 && len(chunks) == 12
		case "IDAT", "PLTE":
			// Validated by image/png.
		default:
			if chunks[4]&0x20 == 0 { // unknown critical chunk
				return false
			}
		}
		chunks = chunks[12+n:]
	}
	return false
}

// Capacity returns the number of whole ciphertext bytes available after framing.
func (p *PNG) Capacity() int {
	return max(0, len(p.img.Pix)/4*3/8-pngHeader)
}

// Check reports whether the ciphertext fits and has valid outer framing.
// The caller must still authenticate it with Splitpad or age on receipt.
func (p *PNG) Check(ciphertext []byte) error {
	if len(ciphertext) > p.Capacity() {
		return errPNGFrame
	}
	if validPNGAge(ciphertext) {
		return nil
	}
	return copyEnvelope(io.Discard, bytes.NewReader(ciphertext))
}

// Each group of three bits skips the corresponding pixel's alpha byte.
func (p *PNG) put(offset int, data []byte) {
	bit := offset * 8
	for _, b := range data {
		for range 8 {
			i := bit + bit/3
			p.img.Pix[i] = p.img.Pix[i]&0xfe | b>>7
			b <<= 1
			bit++
		}
	}
}

func (p *PNG) get(offset int, dst []byte) {
	bit := offset * 8
	for i := range dst {
		var b byte
		for range 8 {
			b = b<<1 | p.img.Pix[bit+bit/3]&1
			bit++
		}
		dst[i] = b
	}
}

// Embed returns a newly encoded PNG without copying source metadata.
func (p *PNG) Embed(ciphertext []byte) ([]byte, error) {
	if err := p.Check(ciphertext); err != nil {
		return nil, err
	}
	header := binary.BigEndian.AppendUint32([]byte(pngMagic), uint32(len(ciphertext)))
	sum := sha256.Sum256(ciphertext)
	p.put(0, append(header, sum[:]...))
	p.put(pngHeader, ciphertext)
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, p.img); err != nil || out.Len() > MaxPNGBytes {
		return nil, errPNG
	}
	return out.Bytes(), nil
}

// Extract releases no bytes until length, checksum and framing all pass.
// The unkeyed checksum detects corruption only, not who produced the file.
func (p *PNG) Extract() ([]byte, error) {
	if p.Capacity() == 0 {
		return nil, errPNGFrame
	}
	var header [pngHeader]byte
	p.get(0, header[:])
	n := binary.BigEndian.Uint32(header[len(pngMagic):])
	if string(header[:len(pngMagic)]) != pngMagic || n == 0 || n > uint32(p.Capacity()) {
		return nil, errPNGFrame
	}
	data := make([]byte, n)
	p.get(pngHeader, data)
	sum := sha256.Sum256(data)
	if !bytes.Equal(sum[:], header[pngHeader-sha256.Size:]) || p.Check(data) != nil {
		return nil, errPNGFrame
	}
	return data, nil
}
