package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

// demo is the only synthetic pad generator. It accepts no paths and never
// exports a pad, keys or a profile to a real station or the user's registry.
func demo(out io.Writer) (err error) {
	parent, err := filepath.Abs(os.TempDir())
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "splitpad-demo-")
	if err != nil {
		return err
	}
	if filepath.Dir(tmp) != parent {
		return errors.New("invalid temporary directory")
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	raw := filepath.Join(tmp, "synthetic.spad")
	pad := make([]byte, 64<<10)
	rand.Read(pad)
	if err = station.Publish(raw, pad); err != nil {
		return err
	}
	clear(pad)
	a := station.Profile{Home: filepath.Join(tmp, "Alice"), Registry: filepath.Join(tmp, "registry")}
	b := station.Profile{Home: filepath.Join(tmp, "Bob"), Registry: a.Registry}
	fpA, err := a.Init('A', raw)
	if err != nil {
		return err
	}
	fpB, err := b.Init('B', raw)
	if err != nil {
		return err
	}
	if err = a.Link(filepath.Join(b.Home, station.ExchangeName), fpB); err != nil {
		return err
	}
	if err = b.Link(filepath.Join(a.Home, station.ExchangeName), fpA); err != nil {
		return err
	}
	fmt.Fprintln(out, "临时双端配对完成。仅合成测试材料，不是合格的物理熵源。")
	first := []byte("离线消息 1")
	second := []byte("离线消息 2")
	reply := []byte("已收到")
	m1, _, err := a.Seal(first)
	if err != nil {
		return err
	}
	m2, _, err := a.Seal(second)
	if err != nil {
		return err
	}
	m3, _, err := b.Seal(reply)
	if err != nil {
		return err
	}
	for _, step := range []struct {
		dest      station.Profile
		msg, want []byte
		duplicate bool
	}{{b, m2, second, false}, {b, m1, first, false}, {b, m2, second, true}, {a, m3, reply, false}} {
		r, err := step.dest.Open(step.msg, false)
		if err != nil {
			return err
		}
		if !bytes.Equal(r.Data, step.want) || !r.Checked || r.Duplicate != step.duplicate {
			return errors.New("round trip mismatch")
		}
		fmt.Fprintf(out, "%s ← %s (duplicate=%t)\n", filepath.Base(step.dest.Home), r.Data, r.Duplicate)
	}
	for _, side := range []station.Profile{a, b} {
		st, err := side.Status()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%c: used=%d / %d bytes\n", st.Role, st.Used, st.Capacity)
	}
	return nil
}
