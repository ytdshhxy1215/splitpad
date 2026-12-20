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
		t.Fatalf("control %d is not present on page %d section %d: %s", id, a.page, a.bookPage, a.status)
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
	if a.page != learn || a.lesson != nil {
		t.Fatal("unexpected initial mode")
	}
	tap(t, a, primary)
	tap(t, a, navStart+files)
	if !a.busy || a.page != learn {
		t.Fatal("navigation while creating workspace")
	}
	settle(t, a)
	if a.lesson == nil || a.page != books || a.profile.Home != "" {
		t.Fatal("entering practice created a book", a.status)
	}
	l := a.lesson
	dir := filepath.Dir(l.Shared())
	var copied string
	a.copy = func(_ hwnd, v string) error {
		if !validPublicClipboard(v) {
			t.Fatal("copying non-public value")
		}
		copied = v
		return nil
	}
	a.pick = func(_ hwnd, spec pickSpec) (string, error) {
		if spec.folder && spec.start == l.Home(a.who) {
			return spec.start, nil
		}
		if spec.start == l.Shared() {
			return l.Material(), nil
		}
		if spec.start == a.players[1-a.who].profile.Home && spec.start != "" {
			return filepath.Join(spec.start, station.ExchangeName), nil
		}
		t.Fatalf("wrong initial directory %v", spec)
		return "", nil
	}
	for who := range 2 {
		if a.who != who || a.registry != l.Registry(who) {
			t.Fatal("wrong active user")
		}
		press(t, a, bookNew)
		if a.bookPage != newBook || a.profile.Home != "" || a.role != "" || a.value(inputEdit) != "" || a.value(homeEdit) != "" {
			t.Fatal("skipped new-book form")
		}
		setText(a.controls[nameEdit], people[who])
		press(t, a, chooseParent)
		press(t, a, chooseInput)
		press(t, a, roleB-who)
		tap(t, a, primary)
		settle(t, a)
		if !a.failed || a.bookPage != newBook || a.profile.Home != "" {
			t.Fatal("wrong practice role registered the only pad")
		}
		press(t, a, roleA+who)
		a.confirm = func(hwnd, string) bool { return false }
		press(t, a, primary)
		entries, err := os.ReadDir(l.Home(who))
		if err != nil || len(entries) != 0 || a.bookPage != newBook {
			t.Fatal("cancelling init wrote state")
		}
		a.confirm = func(hwnd, string) bool { return true }
		press(t, a, primary)
		if !a.pendingPair || a.bookPage != binding || a.value(inputEdit) != "" || a.value(fpEdit) != "" {
			t.Fatal("auto-pair or auto-entered exchange")
		}
		if who == 0 {
			press(t, a, copyFP)
			press(t, a, asXia)
		}
	}
	for _, who := range []int{1, 0} {
		if who != a.who || copied != a.players[1-who].localFP {
			t.Fatal("wrong copied fingerprint")
		}
		press(t, a, chooseInput)
		setText(a.controls[fpEdit], copied)
		press(t, a, copyFP)
		a.confirm = func(hwnd, string) bool { return false }
		press(t, a, primary)
		if !a.pendingPair || a.bookPage != binding {
			t.Fatal("pairing did not require confirmation")
		}
		a.confirm = func(hwnd, string) bool { return true }
		press(t, a, primary)
		if a.pendingPair || a.bookPage != overview {
			t.Fatal("pairing incomplete")
		}
		if who == 1 {
			press(t, a, asLin)
		}
	}
	for i, msg := range []string{"周六见！🙂\r\n这是第二行。", "好的，到时见。"} {
		press(t, a, navStart+messages)
		if i == 1 {
			press(t, a, modeSend)
		}
		if a.value(messageBox) != "" || a.who != i {
			t.Fatal("automatic message")
		}
		setText(a.controls[messageBox], msg)
		a.confirm = func(hwnd, string) bool { return false }
		press(t, a, primary)
		if a.profile.Inspect().Used != 0 || a.public != "" {
			t.Fatal("spent on cancellation")
		}
		a.confirm = func(hwnd, string) bool { return true }
		press(t, a, primary)
		cipher := a.value(resultBox)
		if !strings.HasPrefix(cipher, "Splitpad:") || copied == cipher {
			t.Fatal("no ciphertext or auto copy")
		}
		press(t, a, copyResult)
		press(t, a, asXia-i)
		press(t, a, navStart+messages)
		press(t, a, modeReceive)
		if copied != cipher || a.value(messageBox) != "" || a.value(resultBox) != "" {
			t.Fatal("automatic handoff or stale draft")
		}
		setText(a.controls[messageBox], "damaged")
		tap(t, a, primary)
		settle(t, a)
		if !a.failed || a.value(resultBox) != "" {
			t.Fatal("invalid input disclosed content")
		}
		setText(a.controls[messageBox], copied)
		a.confirm = func(hwnd, string) bool { return false }
		press(t, a, primary)
		if a.value(resultBox) != "" {
			t.Fatal("cancelled decryption showed result")
		}
		a.confirm = func(hwnd, string) bool { return true }
		press(t, a, primary)
		if a.value(resultBox) != msg || a.public != "" {
			t.Fatal("wrong recipient or plaintext")
		}
	}
	a.confirm = func(hwnd, string) bool { return false }
	press(t, a, reset)
	if a.lesson != l || a.value(resultBox) == "" {
		t.Fatal("cancelled exit lost lesson")
	}
	a.confirm = func(hwnd, string) bool { return true }
	press(t, a, reset)
	if a.lesson != nil || a.value(resultBox) != "" || a.profile.Home != "" || a.registry != filepath.Join(root, "registry") {
		t.Fatal("did not restore daily state")
	}
	for _, path := range []string{dir, a.registry} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("practice leaked files", path)
		}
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
	press(t, a, primary)
	if a.lesson == nil || a.registry == sender.Registry || a.profile.Home != "" {
		t.Fatal("daily context still active")
	}
	a.pick = func(hwnd, pickSpec) (string, error) { return sender.Home, nil }
	tap(t, a, bookOpen)
	settle(t, a)
	if !a.failed || a.profile.Home != "" {
		t.Fatal("opened real book from practice")
	}
	press(t, a, navStart+randomFiles)
	setText(a.controls[outputEdit], filepath.Join(root, "real.random"))
	tap(t, a, primary)
	settle(t, a)
	if !a.failed {
		t.Fatal("wrote random data outside exercise")
	}
	if _, err := os.Stat(filepath.Join(root, "real.random")); !os.IsNotExist(err) {
		t.Fatal("practice write escaped")
	}
	press(t, a, reset)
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
