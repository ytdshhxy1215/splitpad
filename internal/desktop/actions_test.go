package desktop_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

type site struct {
	station.Profile
	root string
}

func newSites(t *testing.T) (site, site) {
	t.Helper()
	root := t.TempDir()
	makeSite := func(name string) site {
		return site{station.Profile{Home: filepath.Join(root, name), Registry: filepath.Join(root, name+"-registry")}, root}
	}
	return makeSite("A"), makeSite("B")
}

func (s site) request(action, input, output string) desktop.Request {
	return desktop.Request{Action: action, Home: s.Home, Volume: strconv.FormatUint(uint64(s.Volume), 10), Input: input, Output: output}
}

func write(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func rawVolume(t *testing.T, root string, n int) string {
	t.Helper()
	data := make([]byte, n)
	rand.Read(data)
	return write(t, filepath.Join(root, rand.Text()+".raw"), data)
}

func exchange(s site) string { return filepath.Join(s.VolumeDir(), station.ExchangeName) }

// Seed unrelated tests through station, independently of the desktop setup flow.
func pair(t *testing.T, a, b site, size int) {
	t.Helper()
	raw := rawVolume(t, a.root, size)
	fpA, err := a.Init('A', raw)
	if err != nil {
		t.Fatal(err)
	}
	fpB, err := b.Init('B', raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Link(exchange(b), fpB); err != nil {
		t.Fatal(err)
	}
	if err := b.Link(exchange(a), fpA); err != nil {
		t.Fatal(err)
	}
}

// Checking Status.Used alone misses inbound records, empty directories and stray outputs.
func tree(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	files := make(map[string][32]byte)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[path] = [32]byte{}
		} else {
			files[path] = sha256.Sum256(read(t, path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (s site) unchanged(t *testing.T, req desktop.Request, token [32]byte) (desktop.Result, error) {
	t.Helper()
	before := tree(t, s.root)
	res, err := desktop.Run(s.Registry, req, token)
	if !maps.Equal(before, tree(t, s.root)) {
		t.Fatalf("%s changed the site, ledger or files without a valid commit (err=%v)", req.Action, err)
	}
	return res, err
}

func (s site) reject(t *testing.T, req desktop.Request, token [32]byte) {
	t.Helper()
	if _, err := s.unchanged(t, req, token); err == nil {
		t.Fatalf("unexpectedly accepted %+v", req)
	}
}

func (s site) preview(t *testing.T, req desktop.Request) [32]byte {
	t.Helper()
	res, err := s.unchanged(t, req, [32]byte{})
	if err != nil || strings.TrimSpace(res.Confirm) == "" || res.Token == [32]byte{} || res.Text != "" {
		t.Fatalf("%s: expected confirmation only, err=%v", req.Action, err)
	}
	wrong := res.Token
	wrong[0] ^= 1
	s.reject(t, req, wrong)
	return res.Token
}

func (s site) run(t *testing.T, req desktop.Request) string {
	t.Helper()
	var res desktop.Result
	var err error
	switch req.Action {
	case "init", "link", "seal", "open":
		res, err = desktop.Run(s.Registry, req, s.preview(t, req))
	default:
		s.reject(t, req, [32]byte{1})
		res, err = s.unchanged(t, req, [32]byte{})
	}
	if err != nil || strings.TrimSpace(res.Text) == "" || res.Confirm != "" || res.Token != [32]byte{} {
		t.Fatalf("%s: expected final text only, err=%v", req.Action, err)
	}
	return res.Text
}

// A malformed source can be rejected at review or at commit, but never installed.
func (s site) rejectSource(t *testing.T, req desktop.Request) {
	t.Helper()
	res, err := s.unchanged(t, req, [32]byte{})
	if err == nil {
		if res.Token == [32]byte{} || strings.TrimSpace(res.Confirm) == "" {
			t.Fatalf("%s: accepted invalid input without review", req.Action)
		}
		s.reject(t, req, res.Token)
	}
}

func TestInitAndLink(t *testing.T) {
	a, b := newSites(t)
	raw := rawVolume(t, a.root, 4096)
	fingerprint := regexp.MustCompile(`(?i)\b[0-9a-f]{64}\b`)
	initSite := func(s site, role string) string {
		t.Helper()
		r := s.request("init", raw, "")
		r.Role = role
		fp := fingerprint.FindString(s.run(t, r))
		if fp == "" || len(read(t, exchange(s))) == 0 {
			t.Fatal("missing fingerprint or exchange")
		}
		s.reject(t, r, [32]byte{}) // no reinitialization
		return fp
	}
	r := a.request("init", raw, "")
	r.Role = "AA"
	a.reject(t, r, [32]byte{})
	r.Role = "A"
	r.Input = rawVolume(t, a.root, 513)
	a.rejectSource(t, r)
	r.Input = raw
	token := a.preview(t, r)
	r.Role = "B"
	a.reject(t, r, token)
	fpA, fpB := initSite(a, "A"), initSite(b, "B")
	a.reject(t, a.request("check", "", ""), [32]byte{})
	link := a.request("link", exchange(b), "")
	link.PeerFingerprint = fpB[:62]
	a.reject(t, link, [32]byte{})
	link.PeerFingerprint = fpA
	a.rejectSource(t, link)
	link.PeerFingerprint = fpB
	linkToken := a.preview(t, link)
	changed := link
	changed.Input = write(t, filepath.Join(a.root, "copy.spkey"), read(t, link.Input))
	a.reject(t, changed, linkToken)
	a.run(t, link)
	back := b.request("link", exchange(a), "")
	back.PeerFingerprint = fpA
	b.run(t, back)
	check := func(s site, role byte, peer string) {
		t.Helper()
		st, err := s.Status()
		if err != nil || st.Used != 0 || st.Frozen || st.Role != role || !strings.EqualFold(st.PeerFingerprint, peer) {
			t.Fatalf("unexpected paired state: %+v, %v", st, err)
		}
		s.run(t, s.request("check", "", ""))
	}
	check(a, 'A', fpB)
	check(b, 'B', fpA)
}

func TestDesktopDelivery(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%t", stream), func(t *testing.T) {
			a, b := newSites(t)
			pair(t, a, b, 4096)
			if stream {
				a, b = b, a // SP01 from A to B, SP02 from B to A.
			}
			data := []byte("desktop-private-content\x00\xff")
			input := write(t, filepath.Join(a.root, "input"), data)
			env := filepath.Join(a.root, "envelope")
			plan, err := station.PlanFile(input, stream)
			if err != nil {
				t.Fatal(err)
			}
			r := a.request("plan", input, "")
			r.Stream = stream
			if !strings.Contains(a.run(t, r), plan.Format) {
				t.Fatal("plan did not identify the requested format")
			}
			check := a.request("check", "", "")
			before := a.run(t, check)
			r.Action, r.Output = "seal", env
			a.run(t, r)
			if a.run(t, check) == before {
				t.Fatal("check did not reflect the send")
			}
			if msg := read(t, env); !bytes.HasPrefix(msg, []byte(plan.Format)) || uint64(len(msg)) != plan.EnvelopeBytes {
				t.Fatal("sealed file differs from station plan")
			}
			if st, err := a.Status(); err != nil || st.Used != plan.Cost || st.Frozen {
				t.Fatalf("sender: %+v, %v", st, err)
			}
			a.reject(t, r, [32]byte{}) // output already exists
			out := filepath.Join(b.root, "received")
			verify := b.request("verify", env, out)
			for range 2 {
				if strings.Contains(b.run(t, verify), "desktop-private-content") {
					t.Fatal("verify returned plaintext")
				}
			}
			open := b.request("open", env, out)
			first := b.run(t, open)
			if !bytes.Equal(read(t, out), data) {
				t.Fatal("first delivery differs")
			}
			b.reject(t, open, [32]byte{})
			// An independent checked read must already see a duplicate.
			receipt, err := b.OpenFile(env, out+".station", false)
			if err != nil || !receipt.Checked || !receipt.Duplicate {
				t.Fatalf("desktop open did not register delivery: %v", err)
			}
			open.Output += ".again"
			again := b.run(t, open)
			if !bytes.Equal(read(t, open.Output), data) || strings.ReplaceAll(again, open.Output, out) == first {
				t.Fatal("repeat delivery lost data or was not distinguished from first delivery")
			}
			if st, err := b.Status(); err != nil || st.Used != 0 || st.Frozen {
				t.Fatalf("receiver: %+v, %v", st, err)
			}
		})
	}
}

func TestRequestValidation(t *testing.T) {
	a, b := newSites(t)
	pair(t, a, b, 4096)
	// A relative spelling would resolve to a real, usable site if accepted.
	t.Chdir(a.root)
	input := write(t, filepath.Join(a.root, "input"), []byte("message"))
	out := filepath.Join(a.root, "out")
	var zero [32]byte
	for _, action := range []string{"", "retire", "history", "open-history", "unknown"} {
		a.reject(t, a.request(action, input, out), zero)
	}
	for _, home := range []string{"", ".", filepath.Base(a.Home), a.Home + "\n", a.Home + "\u202e"} {
		r := a.request("check", "", "")
		r.Home = home
		a.reject(t, r, zero)
		r = a.request("init", input, "")
		r.Home, r.Role = home, "A"
		a.reject(t, r, zero)
	}
	for _, vol := range []string{"", "00", "01", "+0", "-1", " 0", "0 ", "0x0", "1.0", "4294967296"} {
		// volumes does not need the selected volume to exist.
		r := a.request("volumes", "", "")
		r.Volume = vol
		a.reject(t, r, zero)
	}
	for _, registry := range []string{"", filepath.Base(a.Registry)} {
		bad := a
		bad.Registry = registry
		bad.reject(t, a.request("volumes", "", ""), zero)
	}
	for _, path := range []string{"", filepath.Base(input), a.root, input + ".missing"} {
		a.reject(t, a.request("plan", path, ""), zero)
		a.reject(t, a.request("seal", path, out), zero)
	}
	if _, err := a.SealFile(input, out, false); err != nil {
		t.Fatal(err)
	}
	for _, dest := range []string{"", "relative", input, a.root, filepath.Join(a.root, "missing", "out")} {
		a.reject(t, a.request("seal", input, dest), zero)
		b.reject(t, b.request("open", out, dest), zero)
	}
}

func TestConfirmationBindsRequest(t *testing.T) {
	a, b := newSites(t)
	pair(t, a, b, 4096)
	childA, childB := a, b
	childA.Volume, childB.Volume = 17, 17
	pair(t, childA, childB, 4096)
	// Use an inbound file so switching from seal to open is otherwise valid.
	envelope, _, err := b.Seal([]byte("inbound"))
	if err != nil {
		t.Fatal(err)
	}
	input := write(t, filepath.Join(a.root, "inbound"), envelope)
	copyPath := write(t, input+".copy", envelope)
	out := filepath.Join(a.root, "out")
	seal := a.request("seal", input, out)
	token := a.preview(t, seal)
	for field, change := range map[string]func(*desktop.Request){
		"action":      func(r *desktop.Request) { r.Action = "open" },
		"read-only":   func(r *desktop.Request) { r.Action = "plan" },
		"volume":      func(r *desktop.Request) { r.Volume = "17" },
		"input":       func(r *desktop.Request) { r.Input = copyPath },
		"output":      func(r *desktop.Request) { r.Output += ".other" },
		"stream":      func(r *desktop.Request) { r.Stream = true },
		"role":        func(r *desktop.Request) { r.Role = "A" },
		"fingerprint": func(r *desktop.Request) { r.PeerFingerprint = strings.Repeat("a", 64) },
	} {
		t.Run(field, func(t *testing.T) {
			changed := seal
			change(&changed)
			a.reject(t, changed, token)
		})
	}
	open := a.request("open", input, out)
	openToken := a.preview(t, open)
	open.Output += ".other"
	a.reject(t, open, openToken)
	// Neither the home nor the registry may be substituted during setup.
	init := a.request("init", rawVolume(t, a.root, 2048), "")
	init.Role, init.Home = "A", filepath.Join(a.root, "new")
	initToken := a.preview(t, init)
	b.reject(t, init, initToken)
	init.Home += "-other"
	a.reject(t, init, initToken)
	// A concurrent send changes the displayed balance, even with the same form.
	if _, _, err := a.Seal(nil); err != nil {
		t.Fatal(err)
	}
	a.reject(t, seal, token)
	token = a.preview(t, seal)
	write(t, input, []byte("different size"))
	a.reject(t, seal, token)
	token = a.preview(t, seal)
	write(t, out, []byte("claimed after preview"))
	a.reject(t, seal, token)
}

func TestVolumeSelectionAndExhaustion(t *testing.T) {
	a, b := newSites(t)
	pair(t, a, b, 4096)
	childA, childB := a, b
	childA.Volume, childB.Volume = 17, 17
	pair(t, childA, childB, 512)
	if !strings.Contains(a.run(t, a.request("volumes", "", "")), "17") {
		t.Fatal("child volume not listed")
	}
	input := write(t, filepath.Join(a.root, "input"), []byte("one bucket"))
	env := filepath.Join(a.root, "envelope")
	childA.run(t, childA.request("seal", input, env))
	if st, err := childA.Status(); err != nil || st.Used != st.Capacity || st.Used == 0 {
		t.Fatalf("child not exhausted: %+v, %v", st, err)
	}
	childA.reject(t, childA.request("plan", input, ""), [32]byte{})
	childA.reject(t, childA.request("seal", input, env+".next"), [32]byte{})
	if st, err := a.Status(); err != nil || st.Used != 0 {
		t.Fatalf("unexpected root usage: %+v, %v", st, err)
	}
	b.reject(t, b.request("verify", env, ""), [32]byte{})
	childB.run(t, childB.request("verify", env, ""))
}

func TestVerifyAndNoHistoryFallback(t *testing.T) {
	a, b := newSites(t)
	pair(t, a, b, 4096)
	input := write(t, filepath.Join(a.root, "input"), []byte("private"))
	env, out := input+".envelope", input+".received"
	if _, err := a.SealFile(input, env, false); err != nil {
		t.Fatal(err)
	}
	bad := read(t, env)
	bad[len(bad)-1] ^= 1
	broken := write(t, env+".damaged", bad)
	for _, path := range []string{"", input, broken} {
		b.reject(t, b.request("verify", path, out), [32]byte{})
		b.reject(t, b.request("open", path, out), [32]byte{})
	}
	a.reject(t, a.request("verify", env, ""), [32]byte{})
	open := b.request("open", env, out)
	token := b.preview(t, open)
	if err := os.Rename(b.Registry, b.Registry+".offline"); err != nil {
		t.Fatal(err)
	}
	b.reject(t, b.request("check", "", ""), [32]byte{})
	b.reject(t, b.request("seal", input, out), [32]byte{})
	b.run(t, b.request("verify", env, out))
	b.reject(t, open, token)
}
