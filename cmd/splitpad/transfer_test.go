package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func TestPlanStreamAndCarriers(t *testing.T) {
	home := t.TempDir()
	file := func(s string) string { return filepath.Join(home, s) }
	registry := file("registry")
	ok := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := run(args, registry, &out); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
		return out.String()
	}
	put := func(name string, data []byte) {
		t.Helper()
		if err := station.Publish(file(name), data); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(file(name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	a := station.Profile{Home: file("A"), Registry: registry}
	b := station.Profile{Home: file("B"), Registry: registry}
	raw := make([]byte, 1024)
	rand.Read(raw)
	put("pad", raw)
	fpa, err := a.Init('A', file("pad"))
	if err != nil {
		t.Fatal(err)
	}
	fpb, err := b.Init('B', file("pad"))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Link(filepath.Join(b.Home, station.ExchangeName), fpb); err != nil {
		t.Fatal(err)
	}
	if err := b.Link(filepath.Join(a.Home, station.ExchangeName), fpa); err != nil {
		t.Fatal(err)
	}
	put("input", bytes.Repeat([]byte{'x'}, 186))
	preview := func(force bool) report {
		t.Helper()
		args := []string{"plan", "-home", a.Home, "-in", file("input"), "-json"}
		if force {
			args = append(args, "-stream")
		}
		var r report
		if err := json.Unmarshal([]byte(ok(args...)), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := preview(false)
	if first.Format != "SP01" || first.Cost != 256 || first.After == nil || *first.After != 256 || !first.Ready {
		t.Fatalf("small plan: %+v", first)
	}
	second := preview(true)
	if second.Format != "SP02" || second.Cost != 512 || second.Remaining != 512 || second.After == nil || *second.After != 0 || second.PQSignature || second.ForwardSecrecy || second.Entropy != "unverified" || second.Peer != fpb {
		t.Fatalf("stream plan: %+v", second)
	}
	ok("seal", "-home", a.Home, "-in", file("input"), "-out", file("packed"), "-stream")
	msg := read("packed")
	if string(msg[:4]) != "SP02" || uint64(len(msg)) != second.Envelope {
		t.Fatal("plan and actual envelope differ")
	}
	after := preview(false)
	if after.Remaining != 0 || after.After != nil || after.Ready || after.Reason != "insufficient_capacity" {
		t.Fatalf("exhausted plan: %+v", after)
	}
	if names := ok("carriers"); names != "base64\nraw\n" {
		t.Fatal(names)
	}
	ok("pack", "-in", file("packed"), "-out", file("token"), "-codec", "base64")
	ok("unpack", "-in", file("token"), "-out", file("restored"), "-codec", "base64")
	if !bytes.Equal(read("restored"), msg) {
		t.Fatal("wrong unpacked envelope")
	}
	ok("open", "-home", b.Home, "-in", file("restored"), "-out", file("clear"))
	if !bytes.Equal(read("input"), read("clear")) {
		t.Fatal("wrong decrypted content")
	}
	if out := ok("open", "-home", b.Home, "-in", file("packed"), "-out", file("again")); !strings.Contains(out, "duplicate=true") {
		t.Fatal("carrier changed receipt")
	}
	bad := bytes.Clone(msg)
	bad[5] = 39
	put("wrong-header", bad)
	put("encoded-wrong-header", []byte(base64.StdEncoding.EncodeToString(bad)))
	for _, op := range []string{"pack", "unpack"} {
		for _, codec := range []string{"raw", "base64"} {
			src := "wrong-header"
			if op == "unpack" && codec == "base64" {
				src = "encoded-wrong-header"
			}
			if err := run([]string{op, "-codec", codec, "-in", file(src), "-out", file("failed")}, registry, io.Discard); err == nil {
				t.Fatalf("%s %s accepted bad stream header", op, codec)
			}
			if _, err := os.Stat(file("failed")); !os.IsNotExist(err) {
				t.Fatal("released bad header")
			}
		}
	}
	put("trailing-LF", append(read("token"), '\n'))
	for _, args := range [][]string{
		{"unpack", "-codec", "base64", "-in", file("trailing-LF"), "-out", file("failed")},
		{"pack", "-codec", "raw", "-in", file("input"), "-out", file("failed")},
		{"pack", "-codec", "not-supported", "-in", file("packed"), "-out", file("failed")},
		{"pack", "-in", file("packed"), "-out", file("failed")},
		{"open", "-in", file("token"), "-home", b.Home, "-out", file("failed")},
	} {
		if err := run(args, registry, io.Discard); err == nil {
			t.Fatal("invalid conversion accepted")
		}
		if _, err := os.Stat(file("failed")); !os.IsNotExist(err) {
			t.Fatal("released failed output")
		}
	}
}
