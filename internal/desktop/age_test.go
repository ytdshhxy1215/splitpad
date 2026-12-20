package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"filippo.io/age"
)

func ageWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func ageRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ageAbsent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("unexpected output", path)
		}
	}
}

func ageReject(t *testing.T, req AgeRequest, token [32]byte) {
	t.Helper()
	r, err := RunAge(req, token)
	if err == nil || r != (AgeResult{}) || strings.Contains(err.Error(), "AGE-SECRET-") {
		t.Fatalf("unsafe or successful %s rejection", req.Action)
	}
}

func agePreview(t *testing.T, req AgeRequest) AgeResult {
	t.Helper()
	r, err := RunAge(req, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Output != "" || r.Token == [32]byte{} || !strings.Contains(r.Confirm, "无发件人认证") ||
		!strings.Contains(r.Confirm, "X25519") || strings.Contains(r.Confirm, "AGE-SECRET-") {
		t.Fatal("invalid preview")
	}
	if req.Action != "generate" {
		fp, err := AgeFingerprint(req.Key, req.Action != "encrypt")
		if err != nil || !strings.Contains(r.Confirm, fp) {
			t.Fatal("missing fingerprint")
		}
	}
	wrong := r.Token
	wrong[0] ^= 1
	ageReject(t, req, wrong)
	if !req.IsText {
		ageAbsent(t, req.Output)
	}
	if req.Action == "generate" {
		ageAbsent(t, req.Key)
	}
	return r
}

func ageConfirm(t *testing.T, req AgeRequest, preview AgeResult) string {
	t.Helper()
	r, err := RunAge(req, preview.Token)
	if err != nil {
		t.Fatal(err)
	}
	if r.Confirm != "" || r.Token != [32]byte{} || r.Output == "" {
		t.Fatal("invalid result")
	}
	return r.Output
}

func agePair(t *testing.T, hybrid bool) AgeRequest {
	t.Helper()
	dir := t.TempDir()
	req := AgeRequest{Action: "generate", Hybrid: hybrid, Key: filepath.Join(dir, "identity"), Output: filepath.Join(dir, "recipient")}
	preview := agePreview(t, req)
	if strings.Contains(preview.Confirm, "ML-KEM-768") != hybrid {
		t.Fatal("incorrect generation algorithm")
	}
	changed := req
	changed.Hybrid = !hybrid
	ageReject(t, changed, preview.Token)
	summary := ageConfirm(t, req, preview)
	if strings.Contains(summary, "AGE-SECRET-") {
		t.Fatal("secret in generation result")
	}
	fp, err := AgeFingerprint(req.Key, true)
	if err != nil || len(fp) != 64 || !strings.Contains(summary, fp) {
		t.Fatal("missing generated fingerprint")
	}
	pubFP, err := AgeFingerprint(req.Output, false)
	pub := bytes.TrimSpace(ageRead(t, req.Output))
	if err != nil || pubFP != fp || fp != fmt.Sprintf("%x", sha256.Sum256(pub)) || bytes.HasPrefix(pub, []byte("age1pq1")) != hybrid {
		t.Fatal("public fingerprint or algorithm mismatch")
	}
	return req
}

func TestAgeKeys(t *testing.T) {
	for _, hybrid := range []bool{false, true} {
		pair := agePair(t, hybrid)
		secret, pub := ageRead(t, pair.Key), ageRead(t, pair.Output)
		if runtime.GOOS != "windows" {
			fi, err := os.Stat(pair.Key)
			if err != nil || fi.Mode().Perm()&0077 != 0 {
				t.Fatal("unsafe key permissions")
			}
		}
		ageReject(t, pair, [32]byte{})
		ageWrite(t, pair.Key, []byte("# age-keygen\r\n\r\n"+strings.TrimSpace(string(secret))+"\r\n"))
		ageWrite(t, pair.Output, append([]byte("# recipient\n"), pub...))
		a, err := AgeFingerprint(pair.Key, true)
		b, err2 := AgeFingerprint(pair.Output, false)
		if err != nil || err2 != nil || a != b {
			t.Fatal("comment handling")
		}
		req := AgeRequest{Action: "public", Key: pair.Key, Output: filepath.Join(t.TempDir(), "public"), Hybrid: !hybrid}
		p := agePreview(t, req)
		if strings.Contains(p.Confirm, "ML-KEM-768") != hybrid {
			t.Fatal("public used UI algorithm")
		}
		if strings.Contains(ageConfirm(t, req, p), "AGE-SECRET-") || !bytes.Equal(pub, ageRead(t, req.Output)) {
			t.Fatal("bad public export")
		}
		ageReject(t, req, p.Token)
		for _, tc := range []struct {
			data    []byte
			private bool
		}{
			{secret, false}, {pub, true}, {append(bytes.Clone(secret), secret...), true}, {append(bytes.Clone(pub), pub...), false},
			{[]byte("age1AGE-SECRET-KEY-DO-NOT-LOG\n"), false}, {[]byte("AGE-SECRET-KEY-1DO-NOT-LOG"), true},
			{nil, false}, {bytes.Repeat([]byte{'#'}, 65537), true},
		} {
			path := filepath.Join(t.TempDir(), "bad")
			ageWrite(t, path, tc.data)
			if fp, err := AgeFingerprint(path, tc.private); fp != "" || err == nil || strings.Contains(err.Error(), "AGE-SECRET-") {
				t.Fatal("bad key accepted or exposed")
			}
			action := "encrypt"
			if tc.private {
				action = "decrypt"
			}
			ageReject(t, AgeRequest{Action: action, Key: path, IsText: true, Text: "sample"}, [32]byte{})
		}
	}
}

func TestAgeText(t *testing.T) {
	for _, hybrid := range []bool{false, true} {
		pair := agePair(t, hybrid)
		wrong := agePair(t, hybrid)
		for _, plain := range []string{" \t秘密原文\r\n🔑  ", strings.Repeat("字", MaxTextBytes/3) + "!"} {
			enc := AgeRequest{Action: "encrypt", IsText: true, Key: pair.Output, Text: plain, Hybrid: !hybrid}
			p := agePreview(t, enc)
			if strings.Contains(p.Confirm, plain) || strings.Contains(p.Confirm, "ML-KEM-768") != hybrid {
				t.Fatal("unsafe or incorrect text preview")
			}
			changed := enc
			changed.Text = strings.TrimSpace(plain) + "?"
			ageReject(t, changed, p.Token)
			cipher := ageConfirm(t, enc, p)
			if !IsAgeCiphertext(cipher) || strings.ContainsAny(cipher, " \r\n\t") || !strings.HasPrefix(cipher, "SplitpadAge:") || len(cipher) > MaxTokenChars {
				t.Fatal("invalid clipboard token")
			}
			if cipher == ageConfirm(t, enc, p) {
				t.Fatal("repeated ciphertext")
			}
			dec := AgeRequest{Action: "decrypt", IsText: true, Key: pair.Key, Text: cipher, Hybrid: !hybrid}
			d := agePreview(t, dec)
			if strings.Contains(d.Confirm, plain) || strings.Contains(d.Confirm, cipher) || !strings.Contains(d.Confirm, "验证通过") {
				t.Fatal("unsafe decrypt preview")
			}
			if ageConfirm(t, dec, d) != plain {
				t.Fatal("text changed")
			}
			dec.Text = " " + cipher + "\r\n"
			if IsAgeCiphertext(dec.Text) {
				t.Fatal("clipboard allowed extra lines or padding")
			}
			ageReject(t, dec, d.Token)
			if ageConfirm(t, dec, agePreview(t, dec)) != plain {
				t.Fatal("clipboard trim")
			}
			dec.Key = wrong.Key
			ageReject(t, dec, [32]byte{})
			raw := unpackAgeText(cipher)
			raw[len(raw)-1] ^= 1
			dec.Key, dec.Text = pair.Key, ageTextPrefix+base64.StdEncoding.EncodeToString(raw)
			ageReject(t, dec, [32]byte{})
			ageReject(t, dec, d.Token)
		}
	}
}

// Use the upstream writer directly to test incoming files independently of
// the desktop's streaming reader and text validation.
func ageExternal(t *testing.T, data []byte, recipients ...age.Recipient) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, recipients...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAgeInvalidText(t *testing.T) {
	pair := agePair(t, false)
	pub, err := age.ParseX25519Recipient(strings.TrimSpace(string(ageRead(t, pair.Output))))
	if err != nil {
		t.Fatal("bad public key")
	}
	for _, plain := range []string{"", "\t \r\n", "x\x00y", "\xff", strings.Repeat("x", MaxTextBytes+1)} {
		ageReject(t, AgeRequest{Action: "encrypt", IsText: true, Key: pair.Output, Text: plain}, [32]byte{})
		cipher := ageTextPrefix + base64.StdEncoding.EncodeToString(ageExternal(t, []byte(plain), pub))
		ageReject(t, AgeRequest{Action: "decrypt", IsText: true, Key: pair.Key, Text: cipher}, [32]byte{})
	}
	raw := ageExternal(t, []byte("sample"), pub)
	body := base64.StdEncoding.EncodeToString(raw)
	for _, bad := range []string{"", ageTextPrefix, textPrefix + body, body, ageTextPrefix + "xxx!", ageTextPrefix + "AAAA", ageTextPrefix + body[:20] + "\n" + body[20:],
		ageTextPrefix + body[:20] + " " + body[20:], ageTextPrefix + strings.Repeat("A", MaxTokenChars),
		ageTextPrefix + base64.StdEncoding.EncodeToString(raw[:len(raw)-12]),
		ageTextPrefix + base64.StdEncoding.EncodeToString(ageExternal(t, []byte("sample"), pub, pub))} {
		if IsAgeCiphertext(bad) {
			t.Fatal("clipboard accepted invalid envelope")
		}
		ageReject(t, AgeRequest{Action: "decrypt", IsText: true, Key: pair.Key, Text: bad}, [32]byte{})
	}
}

func TestAgeFiles(t *testing.T) {
	for _, hybrid := range []bool{false, true} {
		pair := agePair(t, hybrid)
		ids, err := age.ParseIdentities(bytes.NewReader(ageRead(t, pair.Key)))
		if err != nil || len(ids) != 1 {
			t.Fatal("external identity parse failed")
		}
		recipients, err := age.ParseRecipients(bytes.NewReader(ageRead(t, pair.Output)))
		if err != nil || len(recipients) != 1 {
			t.Fatal("external recipient parse failed")
		}
		for _, input := range [][]byte{nil, bytes.Repeat([]byte{0xff}, 64<<10), append([]byte("SP02\x00"), bytes.Repeat([]byte{0, 1, 2, 0xfe}, (1<<19)+1)...)} {
			dir := t.TempDir()
			enc := AgeRequest{Action: "encrypt", Key: pair.Output, Input: filepath.Join(dir, "input"), Output: filepath.Join(dir, "output.age"), Hybrid: !hybrid}
			ageWrite(t, enc.Input, input)
			ageConfirm(t, enc, agePreview(t, enc))
			raw := ageRead(t, enc.Output)
			if !bytes.HasPrefix(raw, []byte("age-encryption.org/v1\n")) {
				t.Fatal("not a binary age file")
			}
			r, err := age.Decrypt(bytes.NewReader(raw), ids...)
			if err != nil {
				t.Fatal("external decrypt failed")
			}
			plain, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(plain, input) {
				t.Fatal("external plaintext mismatch")
			}
			dec := AgeRequest{Action: "decrypt", Key: pair.Key, Input: enc.Output, Output: filepath.Join(dir, "restored"), Hybrid: !hybrid}
			ageWrite(t, dec.Input, ageExternal(t, input, recipients...))
			p := agePreview(t, dec)
			if !strings.Contains(p.Confirm, "验证通过") || strings.Contains(p.Confirm, "ML-KEM-768") != hybrid {
				t.Fatal("bad file preview")
			}
			ageConfirm(t, dec, p)
			if !bytes.Equal(ageRead(t, dec.Output), input) {
				t.Fatal("desktop plaintext mismatch")
			}
			ageReject(t, dec, p.Token)
			ageReject(t, enc, [32]byte{})
		}
	}
}

func TestAgeFileChangesAndCorruption(t *testing.T) {
	pair, other := agePair(t, false), agePair(t, false)
	dir := t.TempDir()
	data := bytes.Repeat([]byte("SP01\x00"), 30000)
	enc := AgeRequest{Action: "encrypt", Key: pair.Output, Input: filepath.Join(dir, "data"), Output: filepath.Join(dir, "encrypted")}
	ageWrite(t, enc.Input, data)
	p := agePreview(t, enc)
	info, err := os.Stat(enc.Input)
	if err != nil {
		t.Fatal(err)
	}
	altered := bytes.Clone(data)
	altered[0] ^= 1
	ageWrite(t, enc.Input, altered)
	if err := os.Chtimes(enc.Input, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	ageReject(t, enc, p.Token)
	ageWrite(t, enc.Input, data)
	pub := ageRead(t, pair.Output)
	ageWrite(t, pair.Output, ageRead(t, other.Output))
	ageReject(t, enc, p.Token)
	ageWrite(t, pair.Output, pub)
	changed := enc
	changed.Output = filepath.Join(dir, "elsewhere")
	ageReject(t, changed, p.Token)
	ageAbsent(t, enc.Output, changed.Output)
	ageConfirm(t, enc, p)
	dec := AgeRequest{Action: "decrypt", Key: pair.Key, Input: enc.Output, Output: filepath.Join(dir, "restored")}
	d := agePreview(t, dec)
	raw := ageRead(t, dec.Input)
	wrong := dec
	wrong.Key = other.Key
	ageReject(t, wrong, [32]byte{})
	recipients, err := age.ParseRecipients(bytes.NewReader(pub))
	if err != nil {
		t.Fatal("bad recipient")
	}
	ageWrite(t, dec.Input, ageExternal(t, data, recipients...)) // valid, different ciphertext
	ageReject(t, dec, d.Token)
	damaged := bytes.Clone(raw)
	damaged[len(damaged)-1] ^= 1
	for _, bad := range [][]byte{nil, raw[:len(raw)-1], damaged, append(bytes.Clone(raw), 1), ageExternal(t, data, recipients[0], recipients[0])} {
		ageWrite(t, dec.Input, bad)
		ageReject(t, dec, [32]byte{})
		ageReject(t, dec, d.Token)
		ageAbsent(t, dec.Output)
	}
	ageWrite(t, dec.Input, raw)
	ageWrite(t, dec.Output, []byte("existing"))
	ageReject(t, dec, d.Token)
	if string(ageRead(t, dec.Output)) != "existing" {
		t.Fatal("output replaced")
	}
}

func TestAgePaths(t *testing.T) {
	pair := agePair(t, false)
	dir := t.TempDir()
	key, output := filepath.Join(dir, "new"), filepath.Join(dir, "out")
	for _, req := range []AgeRequest{
		{Action: "bogus"}, {Action: "generate", Key: key, Output: key}, {Action: "generate", Key: pair.Key, Output: output},
		{Action: "generate", Key: key, Output: pair.Output}, {Action: "generate", Key: key, Output: output, IsText: true},
		{Action: "generate", Key: "relative", Output: output}, {Action: "public", Key: pair.Key, Output: "relative"},
		{Action: "encrypt", Key: pair.Output, Input: dir, Output: output}, {Action: "encrypt", Key: pair.Output, Input: "relative", Output: output},
		{Action: "encrypt", Key: pair.Output, Input: pair.Output, Output: pair.Output}, {Action: "decrypt", Key: dir, Input: pair.Output, Output: output},
		{Action: "public", Key: pair.Key, Output: filepath.Join(dir, "missing", "public")},
	} {
		ageReject(t, req, [32]byte{})
	}
	if _, err := AgeFingerprint("relative", true); err == nil {
		t.Fatal("accepted relative path")
	}
	ageAbsent(t, key, output)
	link := filepath.Join(dir, "link")
	if os.Symlink(pair.Output, link) == nil {
		if _, err := AgeFingerprint(link, false); err == nil {
			t.Fatal("accepted key symlink")
		}
		ageReject(t, AgeRequest{Action: "encrypt", Key: pair.Output, Input: link, Output: output}, [32]byte{})
	}
}

func TestAgeAtomicPublication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain")
	pair := agePair(t, true)
	key, err := readAgeKey(pair.Key, true)
	if err != nil {
		t.Fatal(err)
	}
	raw := ageExternal(t, bytes.Repeat([]byte{1}, 130000), key.public)
	raw[len(raw)-1] ^= 1
	err = publishAgeFile(path, func(w io.Writer) error {
		return key.transform(bytes.NewReader(raw), w)
	})
	if !errors.Is(err, errAgeDecrypt) {
		t.Fatal("failed to detect damaged final chunk")
	}
	ageAbsent(t, path)
	err = publishAgeFile(path, func(w io.Writer) error {
		if _, err := io.WriteString(w, "pending"); err != nil {
			return err
		}
		ageAbsent(t, path)
		ageWrite(t, path, []byte("winner"))
		return nil
	})
	if !errors.Is(err, errAgePublish) || string(ageRead(t, path)) != "winner" {
		t.Fatal("clobbered concurrent output")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("temporary file left behind")
	}
}

func TestAgeConcurrentConfirmation(t *testing.T) {
	pair := agePair(t, true)
	dir := t.TempDir()
	req := AgeRequest{Action: "encrypt", Key: pair.Output, Input: filepath.Join(dir, "input"), Output: filepath.Join(dir, "file.age")}
	ageWrite(t, req.Input, []byte("temporary input"))
	p := agePreview(t, req)
	const workers = 6
	start := make(chan struct{})
	done := make(chan error, workers)
	for range workers {
		go func() {
			<-start
			_, err := RunAge(req, p.Token)
			done <- err
		}()
	}
	close(start)
	wins := 0
	for range workers {
		if <-done == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("got %d successful publications", wins)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("unexpected temporary files")
	}
	dec := AgeRequest{Action: "decrypt", Key: pair.Key, Input: req.Output, Output: filepath.Join(dir, "restored")}
	ageConfirm(t, dec, agePreview(t, dec))
	if !bytes.Equal(ageRead(t, dec.Output), ageRead(t, req.Input)) {
		t.Fatal("concurrent output corrupted")
	}
}
