package carrier

import (
	"encoding/base64"
	"errors"
	"io"
)

type base64Codec struct{}

func (base64Codec) encoder(dst io.Writer) (io.Writer, func() error) {
	enc := base64.NewEncoder(base64.StdEncoding, dst)
	return enc, enc.Close
}

func (base64Codec) decoder(src io.Reader) io.Reader {
	return base64.NewDecoder(base64.StdEncoding.Strict(), &canonicalReader{src: src})
}

// Strict checks padding bits but still ignores CR/LF. The stream decoder
// can also decode successive padded blocks across separate reads. Require
// a single unbroken token, allowing at most two final '=' bytes.
type canonicalReader struct {
	src     io.Reader
	padding int
}

var errBase64 = errors.New("carrier: non-canonical base64")

func (r *canonicalReader) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	for _, b := range p[:n] {
		if b == '=' {
			r.padding++
			if r.padding > 2 {
				return 0, errBase64
			}
		} else if r.padding != 0 || b == '\r' || b == '\n' {
			return 0, errBase64
		}
	}
	return n, err
}
