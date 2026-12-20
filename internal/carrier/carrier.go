// Package carrier wraps and unwraps completed envelopes. It checks outer
// framing only: success never implies authenticity. Both operations can write
// partial output on failure; callers must stage output and discard it on error.
package carrier

import (
	"errors"
	"io"
	"maps"
	"slices"
)

// A codec only transforms bytes. The caller owns the streams; finish flushes
// the encoder's final bytes without closing dst. Registration is source-only.
type codec interface {
	encoder(dst io.Writer) (out io.Writer, finish func() error)
	decoder(src io.Reader) io.Reader
}

var registry = map[string]codec{
	"raw":    rawCodec{},
	"base64": base64Codec{},
}

var errUnknown = errors.New("carrier: unknown carrier name")

// Names returns a fresh, sorted list of built-in carrier names.
func Names() []string {
	return slices.Sorted(maps.Keys(registry))
}

// Pack writes the named representation of a structurally valid envelope.
func Pack(name string, dst io.Writer, envelope io.Reader) error {
	c, ok := registry[name]
	if !ok {
		return errUnknown
	}
	out, finish := c.encoder(checkedWriter{dst})
	if err := copyEnvelope(out, envelope); err != nil {
		return err
	}
	return finish()
}

// Unpack decodes exactly the named representation. The resulting envelope
// still needs authentication by the caller.
func Unpack(name string, dst io.Writer, carrier io.Reader) error {
	c, ok := registry[name]
	if !ok {
		return errUnknown
	}
	return copyEnvelope(checkedWriter{dst}, c.decoder(carrier))
}

// Some encoders rely on the Writer contract and check only the error.
type checkedWriter struct{ dst io.Writer }

func (w checkedWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

type rawCodec struct{}

func (rawCodec) encoder(dst io.Writer) (io.Writer, func() error) {
	return dst, func() error { return nil }
}

func (rawCodec) decoder(src io.Reader) io.Reader { return src }
