package carrier

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func pngBytes(t *testing.T, src image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func pngCover(t *testing.T, src image.Image) *PNG {
	t.Helper()
	p, err := DecodePNG(pngBytes(t, src))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func pngEnvelope(prefix string, size int) []byte {
	b := bytes.Repeat([]byte{0x97}, size)
	copy(b, prefix)
	return b
}

func TestPNGExactFit(t *testing.T) {
	// Exactly (40 + 350) * 8 bits. One less pixel loses a whole byte.
	ciphertext := pngEnvelope("SP01\x01", 350)
	for _, pixels := range []int{1, 106, 107, 1039, 1040, 1041} {
		im := image.NewNRGBA(image.Rect(0, 0, pixels, 1))
		for i := range im.Pix {
			im.Pix[i] = byte(i/4 + i%4)
		}
		p := pngCover(t, im)
		if want := max(0, pixels*3/8-40); p.Capacity() != want {
			t.Fatalf("%d pixels: capacity %d, want %d", pixels, p.Capacity(), want)
		}
		if data, err := p.Extract(); err == nil || data != nil {
			t.Fatal("accepted an unmarked image")
		}
		out, err := p.Embed(ciphertext)
		if pixels < 1040 {
			if err == nil || out != nil {
				t.Fatalf("accepted %d pixels", pixels)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodePNG(out)
		if err != nil {
			t.Fatal(err)
		}
		for i, orig := range im.Pix {
			diff := orig ^ decoded.img.Pix[i]
			if diff > 1 || ((i%4 == 3 || i/4 >= 1040) && diff != 0) {
				t.Fatalf("unexpected change at channel byte %d", i)
			}
		}
		if got, err := decoded.Extract(); err != nil || !bytes.Equal(got, ciphertext) {
			t.Fatalf("round trip at %d pixels: %v", pixels, err)
		}
	}
}

func TestPNGColorModels(t *testing.T) {
	r := image.Rect(0, 0, 64, 32)
	opaque := image.NewRGBA(r)
	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 255
	}
	for _, src := range []image.Image{
		opaque, image.NewGray(r), image.NewNRGBA(r),
		image.NewPaletted(r, color.Palette{color.White, color.Black}),
	} {
		p := pngCover(t, src)
		for _, data := range [][]byte{pngEnvelope("SP02\x01\x28", 366), []byte(pngAgeSample())} {
			out, err := p.Embed(data)
			if err != nil {
				t.Fatal(err)
			}
			im, err := DecodePNG(out)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := im.Extract(); err != nil || !bytes.Equal(got, data) {
				t.Fatalf("%T: %v", src, err)
			}
		}
	}
}

func TestPNGRejectDamagedFrames(t *testing.T) {
	p := pngCover(t, image.NewGray(image.Rect(0, 0, 64, 64)))
	data := pngEnvelope("SP01\x01", 350)
	if _, err := p.Embed(data); err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		if out, err := p.Extract(); err == nil || out != nil {
			t.Fatal("released damaged or malformed payload")
		}
	}
	for _, bit := range []int{0, 8 * 8, (40+349)*8 + 7} {
		i := bit + bit/3
		p.img.Pix[i] ^= 1
		reject()
		p.img.Pix[i] ^= 1
	}
	for _, n := range []uint32{0, uint32(p.Capacity() + 1), ^uint32(0)} {
		p.put(4, binary.BigEndian.AppendUint32(nil, n))
		reject()
	}
	// Even a matching checksum must not make arbitrary data acceptable.
	for _, invalid := range [][]byte{
		[]byte("ordinary text"), data[:349], append(data, 0), pngEnvelope("SP01\x02", 350),
		pngEnvelope("SP02\x01\x27", 366), pngEnvelope("SP02\x01\x28", 365),
		[]byte("age-encryption.org/v1\n"), []byte("-----BEGIN AGE ENCRYPTED FILE-----\n"),
	} {
		if out, err := p.Embed(invalid); err == nil || out != nil {
			t.Fatal("embedded invalid ciphertext")
		}
		p.put(4, binary.BigEndian.AppendUint32(nil, uint32(len(invalid))))
		sum := sha256.Sum256(invalid)
		p.put(8, sum[:])
		p.put(40, invalid)
		reject()
	}
}

func TestPNGImageLimits(t *testing.T) {
	gray := func(w, h int) []byte { return pngBytes(t, image.NewGray(image.Rect(0, 0, w, h))) }
	if _, err := DecodePNG(gray(MaxPNGSide, 1)); err != nil {
		t.Fatal(err)
	}
	valid := gray(48, 48)
	badCRC := bytes.Clone(valid)
	badCRC[len(badCRC)-1] ^= 1
	actl := append([]byte{0, 0, 0, 8}, []byte("acTL\x00\x00\x00\x02\x00\x00\x00\x00")...)
	actl = binary.BigEndian.AppendUint32(actl, crc32.ChecksumIEEE(actl[4:]))
	animated := bytes.Join([][]byte{valid[:33], actl, valid[33:]}, nil)
	for _, bad := range [][]byte{
		nil, []byte("not a PNG"), valid[:len(valid)-1], append(valid, 0), badCRC, animated,
		gray(MaxPNGSide+1, 1), gray(1, MaxPNGSide+1), gray(4000, 4001),
		pngBytes(t, image.NewGray16(image.Rect(0, 0, 48, 48))),
	} {
		if im, err := DecodePNG(bad); err == nil || im != nil {
			t.Fatal("accepted invalid or unsupported image")
		}
	}
}

func pngAgeSample() string {
	field := strings.Repeat("A", 43)
	return "age-encryption.org/v1\n-> X25519 " + field + "\n" + field + "\n--- " + field + "\n" + strings.Repeat("\xff", 32)
}

func TestPNGAgeFraming(t *testing.T) {
	const intro = "age-encryption.org/v1\n"
	field := strings.Repeat("A", 43)
	x := "-> X25519 " + field + "\n" + field + "\n"
	scrypt := "-> scrypt " + strings.Repeat("A", 22) + " 18\n" + field + "\n"
	extra := "-> example.org/test arg\n" + strings.Repeat("A", 64) + "\n\n"
	end := "--- " + field + "\n" + strings.Repeat("\xff", 32)
	for _, stanza := range []string{
		x, x + x, extra + x, scrypt,
		"-> mlkem768x25519 " + strings.Repeat("A", 1494) + "\n" + field + "\n",
		"-> p256tag AAAAAA " + strings.Repeat("A", 87) + "\n" + field + "\n",
		"-> mlkem768p256tag AAAAAA " + strings.Repeat("A", 1538) + "\n" + field + "\n",
	} {
		if !validPNGAge([]byte(intro + stanza + end)) {
			t.Fatal("rejected valid stanza framing")
		}
	}
	for _, stanza := range []string{
		"", "-> \n\n", "-> x  y\n\n", "-> x\t\n\n", "-> x\nAB\n", "-> x\nAA==\n", "-> x\nAA\r\n",
		"-> x\n" + strings.Repeat("A", 65) + "\n", extra[:len(extra)-1], "-> X25519\n\n",
		x + scrypt, scrypt + x, strings.Replace(scrypt, "18", "01", 1), strings.Replace(scrypt, "18", "2a", 1),
	} {
		if validPNGAge([]byte(intro + stanza + end)) {
			t.Fatalf("accepted malformed stanza %q", stanza)
		}
	}
	for _, bad := range []string{
		strings.Replace(pngAgeSample(), "v1", "v2", 1),
		intro + x + "--- " + field[:42] + "B\n" + strings.Repeat("x", 32),
		intro + x + end[1:], pngAgeSample()[:len(pngAgeSample())-1],
	} {
		if validPNGAge([]byte(bad)) {
			t.Fatal("accepted malformed age header or short payload")
		}
	}
	for _, n := range []int{-1, 0, 1, 15, 16, 17} {
		data := pngAgeSample() + strings.Repeat("\x00", 65536+n)
		if validPNGAge([]byte(data)) != (n <= 0 || n > 16) {
			t.Fatalf("wrong age chunk boundary at %+d", n)
		}
	}
}

func TestPNGPaletteAlpha(t *testing.T) {
	palette := color.Palette{color.NRGBA{R: 39, G: 20, B: 182, A: 0}, color.NRGBA{R: 253, G: 80, B: 165, A: 3}}
	im := image.NewPaletted(image.Rect(0, 0, 2, 1), palette)
	im.Pix[1] = 1
	p := pngCover(t, im)
	for x, c := range palette {
		if p.img.NRGBAAt(x, 0) != c {
			t.Fatalf("changed palette entry %d", x)
		}
	}
}
