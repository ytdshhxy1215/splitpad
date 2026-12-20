package desktop_test

import (
	"bytes"
	"encoding/base64"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/wire"
)

const textPrefix = "Splitpad:"

// Redirect both per-account configuration and temporary storage before any action.
func isolatedSites(t *testing.T) (site, site, string) {
	t.Helper()
	a, b := newSites(t)
	scratch := t.TempDir()
	t.Chdir(a.root)
	for _, name := range []string{"LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(name, a.root)
	}
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, scratch)
	}
	if filepath.Clean(os.TempDir()) != filepath.Clean(scratch) {
		t.Fatal("temporary storage was not redirected")
	}
	return a, b, scratch
}

func textSites(t *testing.T, size int) (site, site) {
	t.Helper()
	a, b, _ := isolatedSites(t)
	pair(t, a, b, size)
	return a, b
}

func (s site) textUnchanged(t *testing.T, decrypt bool, input string, token [32]byte) (desktop.TextResult, error) {
	t.Helper()
	before := tree(t, s.root)
	r, err := desktop.RunText(s.Profile, decrypt, input, token)
	if !maps.Equal(before, tree(t, s.root)) {
		t.Fatalf("preview or rejected text request changed files (decrypt=%t, err=%v)", decrypt, err)
	}
	if r.Output != "" {
		t.Fatal("text returned before confirmation")
	}
	return r, err
}

func (s site) rejectText(t *testing.T, decrypt bool, input string, token [32]byte) {
	t.Helper()
	if _, err := s.textUnchanged(t, decrypt, input, token); err == nil {
		t.Fatalf("accepted invalid text request (decrypt=%t, bytes=%d)", decrypt, len(input))
	}
}

func (s site) previewText(t *testing.T, decrypt bool, input, private string) [32]byte {
	t.Helper()
	r, err := s.textUnchanged(t, decrypt, input, [32]byte{})
	if err != nil || strings.TrimSpace(r.Confirm) == "" || r.Token == [32]byte{} {
		t.Fatalf("expected text confirmation, err=%v", err)
	}
	if strings.Contains(r.Confirm, private) || strings.Contains(r.Confirm, input) {
		t.Fatal("confirmation included message content")
	}
	if !decrypt {
		cost, err := wire.Cost(len(input))
		if err != nil || r.Cost != cost {
			t.Fatalf("preview cost=%d, want %d, err=%v", r.Cost, cost, err)
		}
	}
	wrong := r.Token
	wrong[0] ^= 1
	s.rejectText(t, decrypt, input, wrong)
	return r.Token
}

func (s site) runText(t *testing.T, decrypt bool, input, private string) desktop.TextResult {
	t.Helper()
	token := s.previewText(t, decrypt, input, private)
	r, err := desktop.RunText(s.Profile, decrypt, input, token)
	if err != nil || r.Confirm != "" || r.Token != [32]byte{} || r.Output == "" {
		t.Fatalf("expected completed text action (decrypt=%t, err=%v)", decrypt, err)
	}
	return r
}

func textEnvelope(t *testing.T, cipher string) []byte {
	t.Helper()
	body, ok := strings.CutPrefix(cipher, textPrefix)
	raw, err := base64.StdEncoding.Strict().DecodeString(body)
	if !ok || err != nil || !bytes.HasPrefix(raw, []byte("SP01")) || base64.StdEncoding.EncodeToString(raw) != body {
		t.Fatal("expected canonical standard Base64 of SP01 with Splitpad: prefix")
	}
	return raw
}

func encodeText(raw []byte) string { return textPrefix + base64.StdEncoding.EncodeToString(raw) }

func TestTextCostAndValidation(t *testing.T) {
	if desktop.MaxTextBytes != 64<<10 || desktop.MaxTokenChars != 100000 {
		t.Fatal("unexpected desktop text limits")
	}
	for _, plain := range []string{
		"a", strings.Repeat("a", 188), strings.Repeat("界", 63),
		strings.Repeat(" ", 188) + "x", strings.Repeat("🙂", 1<<14),
	} {
		want, err := wire.Cost(len(plain))
		got, costErr := desktop.TextCost(plain)
		if err != nil || costErr != nil || got != want {
			t.Fatalf("%d bytes: cost=%d, want %d, errors=%v, %v", len(plain), got, want, costErr, err)
		}
	}
	a, b := textSites(t, 1<<19)
	for name, plain := range map[string]string{
		"empty":     "",
		"spaces":    " \t\r\n\u00a0\u3000",
		"nul":       "中\x00文",
		"invalid":   "x\xff",
		"too-large": strings.Repeat("🙂", 1<<14) + "x",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := desktop.TextCost(plain); err == nil {
				t.Fatal("invalid text cost accepted")
			}
			a.rejectText(t, false, plain, [32]byte{})
			// SP01 also carries arbitrary files. Authentication alone does not make them text.
			raw, _, err := a.Seal([]byte(plain))
			if err != nil {
				t.Fatal(err)
			}
			b.rejectText(t, true, encodeText(raw), [32]byte{})
		})
	}
}

func TestTextDelivery(t *testing.T) {
	a, b := textSites(t, 1<<18)
	const marker = "private-你好🙂"
	head := " \t" + marker + "\r\n第二行\n"
	plain := head + strings.Repeat("x", desktop.MaxTextBytes-len(head)-3) + " \n\t"
	cost, err := wire.Cost(len(plain))
	if err != nil {
		t.Fatal(err)
	}
	sent := a.runText(t, false, plain, marker)
	raw := textEnvelope(t, sent.Output)
	if sent.Cost != cost || sent.Duplicate || len(sent.Output) > desktop.MaxTokenChars {
		t.Fatal("invalid text send result at 64 KiB")
	}
	if st, err := a.Status(); err != nil || st.Used != cost || st.Frozen {
		t.Fatalf("sender after one confirmation: %+v, %v", st, err)
	}
	padded := "\t\u3000" + sent.Output + "\r\n "
	first := b.runText(t, true, padded, marker)
	if first.Output != plain || first.Duplicate {
		t.Fatal("first delivery changed text or was already registered")
	}
	receipt, err := b.Open(raw, false)
	if err != nil || !receipt.Checked || !receipt.Duplicate || string(receipt.Data) != plain {
		t.Fatalf("station did not recognize desktop delivery: %v", err)
	}
	again := b.runText(t, true, sent.Output, marker)
	if again.Output != plain || !again.Duplicate {
		t.Fatal("repeat delivery lost text or duplicate flag")
	}
	if st, err := b.Status(); err != nil || st.Used != 0 || st.Frozen {
		t.Fatalf("receiver after repeat: %+v, %v", st, err)
	}
}

func TestTextConfirmationBindsRequest(t *testing.T) {
	a, b := textSites(t, 4096)
	childA, childB := a, b
	childA.Volume, childB.Volume = 17, 17
	pair(t, childA, childB, 4096)
	const plain = "text-private-A"
	token := a.previewText(t, false, plain, plain)
	a.rejectText(t, false, "text-private-B", token)
	b.rejectText(t, false, plain, token)
	childA.rejectText(t, false, plain, token)
	// Alternative paths still address the same usable files and displayed balance.
	for _, field := range []string{"home", "registry"} {
		other := a
		if field == "home" {
			other.Home += string(filepath.Separator)
		} else {
			other.Registry += string(filepath.Separator)
		}
		other.previewText(t, false, plain, plain)
		other.rejectText(t, false, plain, token)
	}
	raw, _, err := b.Seal([]byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	cipher := encodeText(raw)
	openToken := a.previewText(t, true, cipher, plain)
	a.rejectText(t, false, cipher, openToken)
	a.rejectText(t, true, " "+cipher, openToken)
	otherRaw, _, err := b.Seal([]byte("text-private-B"))
	if err != nil {
		t.Fatal(err)
	}
	a.rejectText(t, true, encodeText(otherRaw), openToken)
	if _, _, err := a.Seal([]byte("another send")); err != nil {
		t.Fatal(err)
	}
	a.rejectText(t, false, plain, token)
}

func TestTextStrictPasteAndAuthentication(t *testing.T) {
	a, b := textSites(t, 4096)
	const plain = "valid-private-message"
	raw, _, err := a.Seal([]byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	valid := encodeText(raw)
	body := valid[len(textPrefix):]
	// Change only unused padding bits. A permissive decoder recovers the same SP01.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	i := len(strings.TrimRight(valid, "=")) - 1
	noncanonical := valid[:i] + string(alphabet[strings.IndexByte(alphabet, valid[i])|1]) + valid[i+1:]
	if decoded, err := base64.StdEncoding.DecodeString(noncanonical[len(textPrefix):]); err != nil || noncanonical == valid || !bytes.Equal(decoded, raw) {
		t.Fatal("invalid Base64 padding fixture")
	}
	raw[len(raw)-1] ^= 1
	atLimit := valid + strings.Repeat(" ", desktop.MaxTokenChars-len(valid))
	for name, input := range map[string]string{
		"empty":        "",
		"no-prefix":    body,
		"wrong-case":   "splitpad:" + body,
		"space":        textPrefix + " " + body,
		"newline":      valid[:20] + "\r\n" + valid[20:],
		"no-padding":   strings.TrimRight(valid, "="),
		"padding-bits": noncanonical,
		"concatenated": valid + body,
		"damaged":      encodeText(raw),
		"too-long":     atLimit + " ",
	} {
		t.Run(name, func(t *testing.T) { b.rejectText(t, true, input, [32]byte{}) })
	}
	a.rejectText(t, true, valid, [32]byte{})
	if r := b.runText(t, true, atLimit, plain); r.Output != plain || r.Duplicate {
		t.Fatal("valid station message rejected or recorded early")
	}
}

func TestTextMissingLedger(t *testing.T) {
	a, b := textSites(t, 4096)
	const plain = "private-ledger-test"
	raw, _, err := a.Seal([]byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	cipher := encodeText(raw)
	open := b.previewText(t, true, cipher, plain)
	send := b.previewText(t, false, plain, plain)
	if err := os.Rename(b.Registry, b.Registry+".offline"); err != nil {
		t.Fatal(err)
	}
	// The envelope remains readable in explicit station history mode only.
	if r, err := b.Open(raw, true); err != nil || r.Checked || string(r.Data) != plain {
		t.Fatalf("expected a readable historical envelope: %v", err)
	}
	b.rejectText(t, true, cipher, open)
	b.rejectText(t, true, cipher, [32]byte{})
	b.rejectText(t, false, plain, send)
	b.rejectText(t, false, plain, [32]byte{})
}

func TestTextExhaustion(t *testing.T) {
	a, b := textSites(t, 512)
	const plain = "one-message"
	a.rejectText(t, false, strings.Repeat("a", 256), [32]byte{})
	sent := a.runText(t, false, plain, plain)
	a.rejectText(t, false, plain, [32]byte{})
	if r := b.runText(t, true, sent.Output, plain); r.Output != plain || r.Duplicate {
		t.Fatal("last available message was not delivered")
	}
}
