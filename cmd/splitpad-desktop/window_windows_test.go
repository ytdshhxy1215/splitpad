//go:build windows && (amd64 || arm64)

package main

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

// Real, hidden Win32 controls. No native pickers, modal dialogs, clipboard or
// production profiles are accessed. Only our own work thread and controls run.
func testApp(t *testing.T) (*app, string) {
	t.Helper()
	root := t.TempDir()
	a, err := build(filepath.Join(root, "registry"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { destroy(a.window); a.freeFonts(); runtime.UnlockOSThread() })
	a.confirm = func(hwnd, string) bool { return true }
	a.copy = func(hwnd, string) error { t.Fatal("unexpected clipboard operation"); return nil }
	return a, root
}
func tap(t *testing.T, a *app, id int) {
	t.Helper()
	if _, ok := a.visible[id]; !ok {
		t.Fatalf("control %d is not present on page %d step %d: %s", id, a.page, a.step, a.status)
	}
	send(a.controls[id], 0xf5, 0, 0) // BM_CLICK: button sends the real parent notification
}
func settle(t *testing.T, a *app) {
	t.Helper()
	until := time.Now().Add(15 * time.Second)
	for a.busy && time.Now().Before(until) {
		send(a.window, 0x113, workerTimer, 0)
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	if a.busy {
		t.Fatal("worker did not complete")
	}
}
func press(t *testing.T, a *app, id int) {
	t.Helper()
	tap(t, a, id)
	settle(t, a)
	if a.failed {
		t.Fatalf("action %d: %s", id, a.status)
	}
}

func TestWindowTutorial(t *testing.T) {
	a, root := testApp(t)
	if a.page != learn || a.step != intro {
		t.Fatal("must start in a no-setup exercise")
	}
	tap(t, a, primary)
	tap(t, a, navStart+books)
	if !a.busy || a.page != learn {
		t.Fatal("allowed navigation while busy")
	}
	settle(t, a)
	if a.step != exchange || a.lesson == nil {
		t.Fatal(a.status)
	}
	press(t, a, primary)
	if a.step != compose || a.value(messageBox) == "" {
		t.Fatal("expected editable example")
	}
	for i, msg := range []string{"周六见！🙂\r\n这是第二行。", "好的，到时见。"} {
		if i == 1 {
			press(t, a, primary)
		}
		if a.from != i || a.step != compose {
			t.Fatal("wrong active sender")
		}
		setText(a.controls[messageBox], msg)
		press(t, a, primary)
		if a.step != handoff || !strings.HasPrefix(a.cipher, "Splitpad:") || a.value(resultBox) != a.cipher || a.value(messageBox) != "" {
			t.Fatal("cipher handoff")
		}
		press(t, a, primary)
		if a.step != readCipher || a.value(messageBox) != a.cipher {
			t.Fatal("did not transfer ciphertext")
		}
		setText(a.controls[messageBox], "damaged")
		tap(t, a, primary)
		settle(t, a)
		if !a.failed || a.step != readCipher || a.value(resultBox) != "" {
			t.Fatal("invalid input revealed content")
		}
		press(t, a, recover)
		press(t, a, primary)
		if a.step != complete || a.value(resultBox) != msg || a.public != "" {
			t.Fatal("decrypted text did not match")
		}
	}
	press(t, a, reset)
	if a.step != intro || a.lesson != nil || a.cipher != "" || a.value(resultBox) != "" {
		t.Fatal("reset left data")
	}
	press(t, a, primary)
	a.confirm = func(hwnd, string) bool { return false }
	press(t, a, navStart+files)
	if a.page != learn || a.lesson == nil {
		t.Fatal("cancelled departure destroyed exercise")
	}
	a.confirm = func(hwnd, string) bool { return true }
	press(t, a, navStart+messages)
	if a.lesson != nil || a.page != messages || a.profile.Home != "" {
		t.Fatal("practice mixed with normal profile")
	}
	if _, err := os.Stat(filepath.Join(root, "registry")); !os.IsNotExist(err) {
		t.Fatal("exercise wrote normal ledger")
	}
}

func TestWindowBookAndMessages(t *testing.T) {
	a, root := testApp(t)
	raw := make([]byte, 1<<18)
	rand.Read(raw)
	path := filepath.Join(root, "sample")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	press(t, a, navStart+books)
	press(t, a, bookNew)
	setText(a.controls[nameEdit], "小夏的密码本")
	setText(a.controls[homeEdit], root)
	setText(a.controls[inputEdit], path)
	press(t, a, roleA)
	a.confirm = func(hwnd, string) bool { return false }
	press(t, a, primary)
	if _, err := os.Stat(filepath.Join(root, "小夏的密码本")); !os.IsNotExist(err) {
		t.Fatal("cancel wrote to disk")
	}
	a.confirm = func(hwnd, string) bool { return true }
	press(t, a, primary)
	if a.bookPage != binding || len(a.localFP) != 64 || !strings.Contains(a.value(reportBox), a.localFP) {
		t.Fatal("missing automatic next step or fingerprint")
	}
	b := station.Profile{Home: filepath.Join(root, "other"), Registry: a.registry}
	fpB, err := b.Init('B', path)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Link(filepath.Join(a.profile.Home, station.ExchangeName), a.localFP); err != nil {
		t.Fatal(err)
	}
	setText(a.controls[inputEdit], filepath.Join(b.Home, station.ExchangeName))
	setText(a.controls[fpEdit], fpB)
	if !strings.Contains(a.value(reportBox), a.localFP) {
		t.Fatal("edit hid the sender's fingerprint")
	}
	press(t, a, primary)
	if a.bookPage != overview {
		t.Fatal("expected paired book")
	}
	press(t, a, bookAdd)
	if a.role != "A" || a.value(volumeEdit) != "1" {
		t.Fatal("missing automatic role/number")
	}
	press(t, a, back)
	if strings.Contains(a.value(reportBox), "缺少原始材料") {
		t.Fatal("false damage report")
	}
	press(t, a, toText)
	const msg = "直接输入 🙂\r\n空格也要保留   "
	setText(a.controls[messageBox], msg)
	a.confirm = func(hwnd, string) bool { return false }
	press(t, a, primary)
	if got := a.profile.Inspect(); got.Used != 0 {
		t.Fatal("cancel consumed pad")
	}
	a.confirm = func(hwnd, string) bool { return true }
	press(t, a, primary)
	cipher := a.value(resultBox)
	if !strings.HasPrefix(cipher, "Splitpad:") {
		t.Fatal("missing text output")
	}
	// Read-only original and an explicit EN_CHANGE cannot discard paid ciphertext.
	send(a.controls[messageBox], 0x102, uintptr('x'), 0)
	send(a.window, 0x111, uintptr(messageBox|0x300<<16), uintptr(a.controls[messageBox]))
	if a.value(messageBox) != msg || a.value(resultBox) != cipher || a.public != cipher {
		t.Fatal("editing destroyed paid message")
	}
	a.confirm = func(hwnd, string) bool { return false }
	press(t, a, erase)
	press(t, a, modeReceive)
	if a.receive || a.value(resultBox) != cipher || a.public != cipher {
		t.Fatal("cancelling discarded paid message")
	}
	a.confirm = func(hwnd, string) bool { return true }
	var copied string
	a.copy = func(_ hwnd, s string) error { copied = s; return nil }
	press(t, a, copyResult)
	if copied != cipher {
		t.Fatal("wrong clipboard value")
	}
	// A stale click for a now-hidden primary button is ignored.
	send(a.window, 0x111, primary, uintptr(a.controls[primary]))
	if a.profile.Inspect().Used != 256 {
		t.Fatal("accidental repeat spent pad")
	}
	press(t, a, erase)
	a.openBook(b)
	settle(t, a)
	press(t, a, modeReceive)
	setText(a.controls[messageBox], cipher)
	press(t, a, primary)
	if a.value(resultBox) != msg || a.public != "" {
		t.Fatal("text open mismatch")
	}
	if _, ok := a.visible[copyResult]; ok {
		t.Fatal("automatic plaintext copy offered")
	}
	press(t, a, erase)
	press(t, a, navStart+files)
	if a.profile.Home != b.Home || a.value(messageBox) != "" || a.value(resultBox) != "" {
		t.Fatal("tool switch state")
	}
	cleartext := filepath.Join(root, "original.txt")
	enc := cleartext + ".spmsg"
	if err := os.WriteFile(cleartext, []byte(msg), 0600); err != nil {
		t.Fatal(err)
	}
	setText(a.controls[inputEdit], cleartext)
	setText(a.controls[outputEdit], enc)
	press(t, a, secondary)
	press(t, a, primary)
	if _, err := os.Stat(enc); err != nil {
		t.Fatal(err)
	}
}

func TestFeedbackAfterAccounting(t *testing.T) {
	a, _ := testApp(t)
	press(t, a, navStart+files)
	for _, err := range []error{os.ErrExist, os.ErrPermission} {
		a.put(reportBox, "预览：仍有 4000 字节")
		a.finish(outcome{err: &desktop.SpentError{Bytes: 512, Cause: err}})
		if !a.failed || !strings.Contains(a.status, "512") || !strings.Contains(a.status, "永久消耗") || a.value(reportBox) != "" {
			t.Fatal("lost charge or retained stale preview", a.status)
		}
		a.finish(outcome{err: &station.RegisteredError{Cause: err}})
		if !a.failed || !strings.Contains(a.status, "已登记收件") {
			t.Fatal("lost recording warning")
		}
	}
}

func TestWindowFirstBookPreservesDraftAndPracticeIsolation(t *testing.T) {
	a, root := testApp(t)
	sender := station.Profile{Home: filepath.Join(root, "a"), Registry: a.registry}
	receiver := station.Profile{Home: filepath.Join(root, "b"), Registry: a.registry}
	raw := make([]byte, 4096)
	rand.Read(raw)
	file := filepath.Join(root, "raw")
	if err := station.Publish(file, raw); err != nil {
		t.Fatal(err)
	}
	fpA, err := sender.Init('A', file)
	if err != nil {
		t.Fatal(err)
	}
	fpB, err := receiver.Init('B', file)
	if err != nil {
		t.Fatal(err)
	}
	if err = sender.Link(filepath.Join(receiver.Home, station.ExchangeName), fpB); err != nil {
		t.Fatal(err)
	}
	if err = receiver.Link(filepath.Join(sender.Home, station.ExchangeName), fpA); err != nil {
		t.Fatal(err)
	}
	press(t, a, navStart+messages)
	setText(a.controls[messageBox], "保留草稿")
	a.openBook(sender)
	settle(t, a)
	if a.profile != sender || a.value(messageBox) != "保留草稿" {
		t.Fatal("opening a first book lost pending text")
	}
	press(t, a, navStart+learn)
	for range 5 {
		press(t, a, primary)
	}
	if a.step != complete {
		t.Fatal("tutorial incomplete")
	}
	press(t, a, secondary)
	if a.profile != sender || a.page != books || a.lesson != nil || sender.Inspect().Used != 0 {
		t.Fatal("tutorial changed existing profile")
	}
	press(t, a, toText)
	press(t, a, modeReceive)
	value := strings.Repeat("b", 64)
	preview, err := desktop.RunText(receiver, false, value, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := desktop.RunText(receiver, false, value, preview.Token)
	if err != nil {
		t.Fatal(err)
	}
	setText(a.controls[messageBox], msg.Output)
	press(t, a, primary)
	if a.public != "" || a.value(resultBox) != value {
		t.Fatal("unexpected copy target for hex plaintext")
	}
	send(a.window, 0x111, copyResult, uintptr(a.controls[copyResult]))
	setText(a.controls[messageBox], "incorrect")
	send(a.window, 0x111, uintptr(messageBox|0x300<<16), uintptr(a.controls[messageBox]))
	if a.value(resultBox) != "" {
		t.Fatal("stale plaintext after changing ciphertext")
	}
	tap(t, a, primary)
	settle(t, a)
	if !a.failed || !strings.Contains(a.status, "Splitpad:") {
		t.Fatalf("lost paste guidance: %s", a.status)
	}
}

func TestWindowFileReceiptAndCancelledSave(t *testing.T) {
	a, root := testApp(t)
	x := station.Profile{Home: filepath.Join(root, "sender"), Registry: a.registry}
	y := station.Profile{Home: filepath.Join(root, "receiver"), Registry: a.registry}
	data := make([]byte, 8192)
	rand.Read(data)
	raw := filepath.Join(root, "new.raw")
	if err := station.Publish(raw, data); err != nil {
		t.Fatal(err)
	}
	fp, err := x.Init('A', raw)
	if err != nil {
		t.Fatal(err)
	}
	other, err := y.Init('B', raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = x.Link(filepath.Join(y.Home, station.ExchangeName), other); err != nil {
		t.Fatal(err)
	}
	if err = y.Link(filepath.Join(x.Home, station.ExchangeName), fp); err != nil {
		t.Fatal(err)
	}
	input, env := filepath.Join(root, "original"), filepath.Join(root, "opaque")
	if err = station.Publish(input, []byte("file payload")); err != nil {
		t.Fatal(err)
	}
	if _, err = x.SealFile(input, env, true); err != nil {
		t.Fatal(err)
	}
	press(t, a, navStart+files)
	press(t, a, modeReceive)
	setText(a.controls[inputEdit], env)
	a.openBook(y)
	settle(t, a)
	if a.value(inputEdit) != env || a.value(outputEdit) != "" {
		t.Fatal("incorrect initial file selection")
	}
	press(t, a, secondary)
	dst := filepath.Join(root, "decrypted")
	setText(a.controls[outputEdit], dst)
	a.confirm = func(hwnd, string) bool { return false }
	press(t, a, primary)
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("save on cancel")
	}
	press(t, a, modeSend)
	if !a.receive || a.value(outputEdit) != dst {
		t.Fatal("file form lost on cancel")
	}
	a.confirm = func(hwnd, string) bool { return true }
	press(t, a, primary)
	if !strings.Contains(a.value(reportBox), "第一次收到") {
		t.Fatal("not first receipt")
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "file payload" {
		t.Fatal("file did not open")
	}
	setText(a.controls[outputEdit], dst+"-again")
	press(t, a, primary)
	if !strings.Contains(a.value(reportBox), "以前已解密") {
		t.Fatal("lost duplicate status")
	}
}
