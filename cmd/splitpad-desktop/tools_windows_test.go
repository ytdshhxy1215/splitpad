//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func toolRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func toolAbsent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("expected no output at %q, got %v", path, err)
		}
	}
}

// Exercise the actual button and selection handler with an in-memory picker.
func toolPick(t *testing.T, a *app, id int, path string) {
	t.Helper()
	previous := a.pick
	defer func() { a.pick = previous }()
	a.pick = func(hwnd, pickSpec) (string, error) { return path, nil }
	press(t, a, id)
}

func toolDecline(t *testing.T, a *app, id int) {
	t.Helper()
	previous := a.confirm
	defer func() { a.confirm = previous }()
	var asked bool
	a.confirm = func(_ hwnd, prompt string) bool { asked = prompt != ""; return false }
	press(t, a, id)
	if !asked {
		t.Fatalf("action %d skipped confirmation", id)
	}
}

func toolGenerateKeys(t *testing.T, a *app, dir string, algorithm int) (secret, public string) {
	t.Helper()
	press(t, a, navStart+keys)
	press(t, a, modeSend)
	if algorithm == algorithmHybrid {
		press(t, a, algorithmClassic) // Hybrid is already selected on entry.
	}
	press(t, a, algorithm)
	if a.visible[algorithm].kind != chosenButton {
		t.Fatal("algorithm selection was not reflected in the form")
	}
	secret, public = filepath.Join(dir, "私钥.key"), filepath.Join(dir, "公钥.pub")
	toolPick(t, a, chooseKey, secret)
	setText(a.controls[outputEdit], public)
	toolDecline(t, a, primary)
	toolAbsent(t, secret, public)
	if a.fileDone || a.value(reportBox) != "" || a.value(keyEdit) != secret || a.value(outputEdit) != public {
		t.Fatal("cancelled key generation changed the form or reported success")
	}
	press(t, a, primary)
	pub := toolRead(t, public)
	if !a.fileDone || !bytes.HasPrefix(pub, []byte("age1")) || bytes.HasPrefix(pub, []byte("age1pq1")) != (algorithm == algorithmHybrid) {
		t.Fatal("generated recipient does not match selected algorithm")
	}
	return secret, public
}

func TestWindowAgeKeysAndText(t *testing.T) {
	for _, tc := range []struct {
		name      string
		algorithm int
	}{{"classic", algorithmClassic}, {"hybrid", algorithmHybrid}} {
		t.Run(tc.name, func(t *testing.T) {
			a, root := testApp(t)
			secret, public := toolGenerateKeys(t, a, root, tc.algorithm)
			fp, err := desktop.AgeFingerprint(public, false)
			if err != nil || !strings.Contains(a.value(reportBox), fp) {
				t.Fatalf("missing generated recipient fingerprint: %v", err)
			}
			press(t, a, modeReceive)
			toolPick(t, a, chooseKey, secret)
			exported := filepath.Join(root, "重新导出.pub")
			setText(a.controls[outputEdit], exported)
			press(t, a, checkKey)
			toolAbsent(t, exported)
			if !strings.Contains(a.value(reportBox), fp) || a.fileDone {
				t.Fatal("fingerprint preview did not match the generated public key")
			}
			press(t, a, primary)
			if !bytes.Equal(toolRead(t, exported), toolRead(t, public)) || !strings.Contains(a.value(reportBox), fp) {
				t.Fatal("re-export changed the public key or fingerprint")
			}

			press(t, a, toText)
			if a.page != messages || !a.publicMode || a.receive || a.value(keyEdit) != "" {
				t.Fatal("key page did not open a clean public-key send form")
			}
			const draft = "  测试消息 🙂\r\n保留换行和空格  "
			toolPick(t, a, chooseKey, exported)
			setText(a.controls[messageBox], draft)
			toolDecline(t, a, primary)
			if a.value(resultBox) != "" || a.public != "" || a.value(messageBox) != draft {
				t.Fatal("cancelled encryption changed the draft or exposed a result")
			}
			press(t, a, primary)
			cipher := a.value(resultBox)
			if !strings.HasPrefix(cipher, "SplitpadAge:") || !validPublicClipboard(cipher) || a.public != cipher || a.copied {
				t.Fatal("missing copyable age ciphertext")
			}
			toolDecline(t, a, modeReceive)
			if a.receive || a.value(resultBox) != cipher || a.value(keyEdit) != exported {
				t.Fatal("cancelled switch discarded unsent ciphertext")
			}
			var copied []string
			a.copy = func(_ hwnd, s string) error { copied = append(copied, s); return nil }
			press(t, a, copyResult)
			if len(copied) != 1 || copied[0] != cipher || !a.copied {
				t.Fatal("copy did not deliver exactly the displayed ciphertext")
			}
			press(t, a, modeReceive)
			toolPick(t, a, chooseKey, secret)
			setText(a.controls[messageBox], copied[0])
			toolDecline(t, a, primary)
			if a.value(resultBox) != "" || a.public != "" || a.value(messageBox) != cipher {
				t.Fatal("cancelled decryption exposed plaintext or lost ciphertext")
			}
			press(t, a, primary)
			if _, shown := a.visible[copyResult]; shown || a.public != "" || len(copied) != 1 || a.value(resultBox) != draft {
				t.Fatal("plaintext changed or was made available for automatic copying")
			}
			toolPick(t, a, chooseKey, secret)
			if a.value(resultBox) != "" {
				t.Fatal("key selection left stale decrypted text visible")
			}
		})
	}
}

func TestWindowRandomFiles(t *testing.T) {
	a, root := testApp(t)
	press(t, a, navStart+randomFiles)
	press(t, a, modeSend)
	base := filepath.Join(root, "随机样本")
	path := base + ".random"
	setText(a.controls[sizeEdit], "513")
	setText(a.controls[outputEdit], base)
	toolDecline(t, a, primary)
	toolAbsent(t, base, path)
	if a.cancel != nil || a.fileDone || a.value(outputEdit) != path {
		t.Fatal("cancelled preview left an active job or incorrect output path")
	}

	// Stop before pumping the preview result. No large file or timing race is needed.
	prev := a.confirm
	a.confirm = func(hwnd, string) bool { t.Fatal("prompt after Stop"); return false }
	tap(t, a, primary)
	limit := time.Now().Add(5 * time.Second)
	for len(a.done) == 0 && time.Now().Before(limit) {
		time.Sleep(time.Millisecond)
	}
	if len(a.done) == 0 {
		t.Fatal("preview did not finish")
	}
	tap(t, a, cancelJob)
	settle(t, a)
	a.confirm = prev
	toolAbsent(t, path)
	if _, shown := a.visible[cancelJob]; shown || a.cancel != nil || a.fileDone || !strings.Contains(a.status, "停止") {
		t.Fatalf("job was not stopped and cleaned up: %s", a.status)
	}
	press(t, a, primary)
	original := toolRead(t, path)
	if len(original) != 513 || !a.fileDone || !strings.Contains(a.value(reportBox), path) {
		t.Fatal("wrong random file length or completion report")
	}
	tap(t, a, primary)
	settle(t, a)
	if !a.failed || a.fileDone || !strings.Contains(a.status, "已存在") || !bytes.Equal(original, toolRead(t, path)) || a.value(reportBox) != "" {
		t.Fatalf("existing random file was not protected: %s", a.status)
	}

	press(t, a, modeReceive)
	bundle := filepath.Join(root, "物理材料")
	setText(a.controls[sizeEdit], "512")
	setText(a.controls[outputEdit], bundle)
	tap(t, a, primary)
	settle(t, a)
	if !a.failed || !strings.Contains(a.status, "审核") {
		t.Fatalf("physical mode accepted missing review files: %s", a.status)
	}
	toolAbsent(t, bundle, bundle+".random")
}

func toolPair(t *testing.T, sender, receiver station.Profile) {
	t.Helper()
	pad := make([]byte, 8192)
	rand.Read(pad)
	path := filepath.Join(t.TempDir(), "pad.raw")
	if err := station.Publish(path, pad); err != nil {
		t.Fatal(err)
	}
	fpA, err := sender.Init('A', path)
	if err != nil {
		t.Fatal(err)
	}
	fpB, err := receiver.Init('B', path)
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Link(filepath.Join(receiver.Home, station.ExchangeName), fpB); err != nil {
		t.Fatal(err)
	}
	if err := receiver.Link(filepath.Join(sender.Home, station.ExchangeName), fpA); err != nil {
		t.Fatal(err)
	}
}

func TestWindowPictureFileRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		layered bool
	}{{"OTP", false}, {"OTP+age", true}} {
		t.Run(tc.name, func(t *testing.T) {
			sender, src := testApp(t)
			receiver, dst := testApp(t)
			bookA := station.Profile{Home: filepath.Join(src, "A"), Registry: sender.registry}
			bookB := station.Profile{Home: filepath.Join(dst, "B"), Registry: receiver.registry}
			toolPair(t, bookA, bookB)
			original := []byte("文件内容\x00\xff\r\n二进制样本 🙂")
			input := filepath.Join(src, "原文.bin")
			if err := station.Publish(input, original); err != nil {
				t.Fatal(err)
			}
			var cover bytes.Buffer
			if err := png.Encode(&cover, image.NewGray(image.Rect(0, 0, 128, 128))); err != nil {
				t.Fatal(err)
			}
			imagePath := filepath.Join(src, "封面.png")
			if err := station.Publish(imagePath, cover.Bytes()); err != nil {
				t.Fatal(err)
			}

			press(t, sender, navStart+files)
			toolPick(t, sender, bookOpen, bookA.Home)
			toolPick(t, sender, chooseInput, input)
			inner := filepath.Join(src, "内层.spmsg")
			setText(sender.controls[outputEdit], inner)
			format := "SP01"
			if tc.layered {
				press(t, sender, opt)
				format = "SP02"
			}
			press(t, sender, primary)
			innerBytes := toolRead(t, inner)
			if !bytes.HasPrefix(innerBytes, []byte(format)) {
				t.Fatalf("expected %s file before embedding", format)
			}
			payload := inner
			var secret string
			if tc.layered {
				var public string
				secret, public = toolGenerateKeys(t, receiver, dst, algorithmHybrid)
				press(t, sender, addLayer)
				payload = sender.value(outputEdit)
				if sender.page != files || sender.receive || !sender.publicMode || sender.value(inputEdit) != inner || filepath.Dir(payload) != src || filepath.Ext(payload) != ".age" {
					t.Fatal("adding the public-key layer lost the OTP input or suggested an invalid output")
				}
				toolPick(t, sender, chooseKey, public)
				press(t, sender, primary)
			}
			payloadBytes := toolRead(t, payload)
			press(t, sender, toPicture)
			if sender.page != pictures || sender.receive || sender.value(inputEdit) != payload || sender.value(outputEdit) != "" {
				t.Fatal("embedding form did not receive the outermost ciphertext")
			}
			toolPick(t, sender, chooseImage, imagePath)
			base := filepath.Join(src, "发送图片")
			setText(sender.controls[outputEdit], base)
			press(t, sender, primary)
			if sender.value(outputEdit) != base+".png" || !bytes.Equal(cover.Bytes(), toolRead(t, imagePath)) {
				t.Fatal("embedding used the wrong extension or changed the cover")
			}

			press(t, receiver, navStart+pictures)
			press(t, receiver, modeReceive)
			toolPick(t, receiver, chooseImage, base+".png")
			// No extension hints: the extracted contents must select the next mode.
			extracted := filepath.Join(dst, "提取结果")
			setText(receiver.controls[outputEdit], extracted)
			toolDecline(t, receiver, primary)
			toolAbsent(t, extracted)
			if _, shown := receiver.visible[addLayer]; shown {
				t.Fatal("cancelled extraction offered a decryption step")
			}
			press(t, receiver, primary)
			if !bytes.Equal(toolRead(t, extracted), payloadBytes) {
				t.Fatal("PNG extraction changed the ciphertext")
			}
			press(t, receiver, addLayer)
			if receiver.page != files || !receiver.receive || receiver.publicMode != tc.layered || receiver.value(inputEdit) != extracted || receiver.value(outputEdit) != "" {
				t.Fatal("extraction selected the wrong decryption mode or paths")
			}
			if tc.layered {
				toolPick(t, receiver, chooseKey, secret)
				extracted = filepath.Join(dst, "解开外层")
				setText(receiver.controls[outputEdit], extracted)
				press(t, receiver, primary)
				if !bytes.Equal(toolRead(t, extracted), innerBytes) {
					t.Fatal("public-key decryption did not restore the OTP ciphertext")
				}
				press(t, receiver, addLayer)
			}
			if receiver.page != files || !receiver.receive || receiver.publicMode || receiver.value(inputEdit) != extracted || receiver.value(outputEdit) != "" || receiver.value(keyEdit) != "" {
				t.Fatal("OTP decryption form retained the wrong mode, input or key")
			}
			toolPick(t, receiver, bookOpen, bookB.Home)
			restored := filepath.Join(dst, "还原.bin")
			setText(receiver.controls[outputEdit], restored)
			press(t, receiver, primary)
			if !bytes.Equal(toolRead(t, restored), original) || !strings.Contains(receiver.value(reportBox), "第一次收到") {
				t.Fatal("OTP decryption did not restore the original file and record its first receipt")
			}
		})
	}
}
