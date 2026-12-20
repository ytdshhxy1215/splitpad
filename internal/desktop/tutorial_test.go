package desktop_test

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/localstate"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func newExercise(t *testing.T) *desktop.Tutorial {
	t.Helper()
	tut, err := desktop.NewTutorial()
	if err != nil || tut == nil {
		t.Fatalf("create tutorial: %v", err)
	}
	t.Cleanup(func() {
		if err := tut.Close(); err != nil {
			t.Errorf("close tutorial: %v", err)
		}
	})
	return tut
}

func TestTutorialWorkspace(t *testing.T) {
	_, _, scratch := isolatedSites(t)
	tut := newExercise(t)
	root := filepath.Dir(tut.Shared())
	if filepath.Dir(root) != scratch || filepath.Dir(tut.Material()) != tut.Shared() {
		t.Fatal("unexpected workspace or material location")
	}
	seen := map[string]bool{tut.Shared(): true}
	for who := range 2 {
		for _, dir := range []string{tut.Home(who), tut.Registry(who)} {
			entries, err := os.ReadDir(dir)
			if err != nil || seen[dir] || filepath.Dir(dir) != root || len(entries) != 0 {
				t.Fatalf("expected distinct empty private directory %q: %v", dir, err)
			}
			seen[dir] = true
		}
		if err := tut.Check(who, filepath.Join(tut.Home(who), "新密码本"), tut.Material(), ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(tree(t, root)) != 7 || len(read(t, tut.Material())) != 256<<10 {
		t.Fatal("expected just the workspace, five directories and one 256 KiB file")
	}
	other := newExercise(t)
	if bytes.Equal(read(t, tut.Material()), read(t, other.Material())) || tut.Check(0, "", other.Material()) == nil {
		t.Fatal("exercises shared material or accepted each other's files")
	}
}

// Drive the same two calls as the GUI. A zero token only previews, dropping
// the result cancels. Check the paths again on each separate confirmation.
func TestTutorialManualActions(t *testing.T) {
	_, _, scratch := isolatedSites(t)
	tut := newExercise(t)
	var books [2]site
	for who, name := range []string{"小林的密码本", "小夏的密码本"} {
		books[who] = site{station.Profile{Home: filepath.Join(tut.Home(who), name), Registry: tut.Registry(who)}, scratch}
	}
	run := func(who int, req desktop.Request, token [32]byte) desktop.Result {
		t.Helper()
		paths := []string{"", req.Input, req.Output}
		if req.Action == "link" {
			paths = []string{req.Input}
		}
		if err := tut.Check(who, req.Home, paths...); err != nil {
			t.Fatal(err)
		}
		before := tree(t, scratch)
		r, err := desktop.Run(tut.Registry(who), req, token)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		if token == [32]byte{} {
			if r.Confirm == "" || r.Token == [32]byte{} || r.Text != "" || !maps.Equal(before, tree(t, scratch)) {
				t.Fatalf("%s skipped confirmation or changed files on preview", req.Action)
			}
		} else if r.Confirm != "" || r.Text == "" {
			t.Fatalf("%s did not complete", req.Action)
		}
		return r
	}
	text := func(who int, decrypt bool, input string, token [32]byte) desktop.TextResult {
		t.Helper()
		p := books[who].Profile
		if err := tut.Check(who, p.Home); err != nil {
			t.Fatal(err)
		}
		before := tree(t, scratch)
		r, err := desktop.RunText(p, decrypt, input, token)
		if err != nil {
			t.Fatal(err)
		}
		if token == [32]byte{} {
			if r.Confirm == "" || r.Token == [32]byte{} || r.Output != "" || !maps.Equal(before, tree(t, scratch)) {
				t.Fatal("text preview changed files or disclosed output")
			}
		} else if r.Confirm != "" || r.Output == "" {
			t.Fatal("text action did not complete")
		}
		return r
	}

	var zero [32]byte
	var fp [2]string
	fingerprint := regexp.MustCompile(`\b[0-9a-f]{64}\b`)
	for who, role := range []string{"A", "B"} {
		req := books[who].request("init", tut.Material(), "")
		req.Role = role
		run(who, req, zero) // Cancel the first review.
		review := run(who, req, zero)
		created := run(who, req, review.Token)
		fp[who] = fingerprint.FindString(created.Text)
		if fp[who] == "" || !strings.Contains(created.Text, exchange(books[who])) {
			t.Fatal("missing fingerprint or exchange path")
		}
		books[who].rejectText(t, false, "尚未配对", zero)
	}
	for _, who := range []int{1, 0} {
		req := books[who].request("link", exchange(books[1-who]), "")
		req.PeerFingerprint = fp[1-who]
		review := run(who, req, zero)
		if !strings.Contains(review.Confirm, req.PeerFingerprint) {
			t.Fatal("pairing preview omitted peer fingerprint")
		}
		run(who, req, review.Token)
		status, err := books[who].Status()
		if err != nil || status.PeerFingerprint != fp[1-who] || status.Used != 0 || status.Role != "AB"[who] {
			t.Fatalf("wrong pairing or initial usage: %v", err)
		}
	}

	const plain = "  你好，小夏🙂\r\n第二行\t"
	text(0, false, "撤销这次预览", zero)
	review := text(0, false, plain, zero)
	books[0].rejectText(t, false, plain+"!", review.Token)
	sent := text(0, false, plain, review.Token)
	if sent.Cost == 0 || sent.Cost != review.Cost || tut.Check(1, books[0].Home) == nil {
		t.Fatal("incorrect charge or role switch allowed the previous book")
	}
	raw := textEnvelope(t, sent.Output)
	raw[len(raw)-1] ^= 1
	books[1].rejectText(t, true, encodeText(raw), zero)
	text(1, true, sent.Output, zero) // Cancel receipt before seeing the plaintext.
	for _, duplicate := range []bool{false, true} {
		review = text(1, true, sent.Output, zero) // Resend by copying the very same ciphertext.
		got := text(1, true, sent.Output, review.Token)
		if got.Output != plain || got.Duplicate != duplicate {
			t.Fatalf("wrong delivery, expected duplicate=%t", duplicate)
		}
	}
	if status, err := books[0].Status(); err != nil || status.Used != sent.Cost {
		t.Fatalf("expected exactly one charge: %v", err)
	}
	const reply = "收到了！"
	review = text(1, false, reply, zero)
	back := text(1, false, reply, review.Token)
	review = text(0, true, back.Output, zero)
	if got := text(0, true, back.Output, review.Token); got.Output != reply || got.Duplicate {
		t.Fatal("reply was not delivered to 小林")
	}

	source := write(t, filepath.Join(tut.Home(0), "便笺.txt"), []byte(plain))
	envelope := filepath.Join(tut.Shared(), "消息.spmsg")
	dest := filepath.Join(tut.Home(1), "收件.txt")
	seal := books[0].request("seal", source, envelope)
	open := books[1].request("open", envelope, dest)
	run(0, seal, run(0, seal, zero).Token)
	run(1, open, run(1, open, zero).Token)
	if string(read(t, dest)) != plain {
		t.Fatal("wrong file delivery")
	}
}

func TestTutorialResetAndIsolation(t *testing.T) {
	a, b, scratch := isolatedSites(t)
	registry, err := localstate.Registry()
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(a.root, registry); err != nil || !filepath.IsLocal(rel) {
		t.Fatal("registry escaped the isolated account")
	}
	b.Registry = registry
	pair(t, a, b, 4096)
	const plain = "日常站点的消息"
	real, _, err := a.Seal([]byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	account := tree(t, a.root)
	keep := write(t, filepath.Join(scratch, "unrelated.txt"), []byte("keep"))
	baseline := tree(t, scratch)
	old := newExercise(t)
	copyOfOld := *old
	if old.Check(0, a.Home) == nil || old.Check(1, "", exchange(a)) == nil || old.Check(0, "", "", keep) == nil {
		t.Fatal("accepted real profile or unrelated temporary file")
	}
	write(t, filepath.Join(old.Home(0), "private"), []byte("exercise"))
	if err := copyOfOld.Close(); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil || old.Check(0, "") == nil || old.Home(1) != "" || old.Registry(0) != "" || old.Material() != "" || old.Shared() != "" {
		t.Fatal("closed exercise reactivated or retained usable paths")
	}
	if !maps.Equal(baseline, tree(t, scratch)) || !maps.Equal(account, tree(t, a.root)) {
		t.Fatal("reset changed the account, left files or removed unrelated data")
	}
	if r, err := b.Open(real, false); err != nil || !r.Checked || r.Duplicate || string(r.Data) != plain {
		t.Fatalf("unrelated delivery changed during tutorial: %v", err)
	}
}

func TestTutorialPaths(t *testing.T) {
	a, _, scratch := isolatedSites(t)
	tut := newExercise(t)
	for _, who := range []int{-1, 2} {
		if tut.Home(who) != "" || tut.Registry(who) != "" || tut.Check(who, "") == nil {
			t.Fatalf("accepted unknown person %d", who)
		}
	}
	for who := range 2 {
		own, peer := tut.Home(who), tut.Home(1-who)
		home := filepath.Join(own, "新密码本")
		shared := filepath.Join(tut.Shared(), "message.spmsg")
		private := write(t, filepath.Join(own, "private.txt"), []byte("private"))
		if err := tut.Check(who, "", "", private, shared, ""); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{own, private, tut.Shared(), shared, tut.Material(), filepath.Join(peer, "book"), tut.Registry(who), a.Home} {
			if tut.Check(who, bad) == nil {
				t.Errorf("invalid book %q", bad)
			}
		}
		sep := string(filepath.Separator)
		for _, bad := range []string{
			"relative", a.Home, scratch, filepath.Dir(own), filepath.Join(own+"-extra", "other"),
			filepath.Join(tut.Registry(who), "witness"), filepath.Join(tut.Registry(1-who), "ledger.db"),
			filepath.Join(peer, "identity.key"), filepath.Join(peer, station.ExchangeName),
			filepath.Join(peer, "other-"+station.ExchangeName), filepath.Join(peer, "book", station.ExchangeName, "x"),
			own + sep + ".." + sep + "other", own + sep + ".. " + sep + "other", home + "\x00invalid",
		} {
			if tut.Check(who, home, bad) == nil || tut.Check(who, "", "", bad) == nil {
				t.Errorf("accepted path %q", bad)
			}
		}
		peerBook := filepath.Join(peer, "volume")
		if err := os.Mkdir(peerBook, 0700); err != nil {
			t.Fatal(err)
		}
		input := write(t, filepath.Join(peerBook, station.ExchangeName), []byte("pairing file"))
		if err := tut.Check(who, home, input, ""); err != nil {
			t.Fatal(err)
		}
		if tut.Check(who, home, "", input) == nil || tut.Check(who, home, private, shared, input) == nil {
			t.Fatal("peer exception leaked to an output or additional argument")
		}
	}
}

func TestTutorialRejectsHardLinks(t *testing.T) {
	a, _, _ := isolatedSites(t)
	outside := write(t, filepath.Join(a.root, "daily"), []byte("keep"))
	tut := newExercise(t)
	book := filepath.Join(tut.Home(0), "book")
	for _, path := range []string{
		filepath.Join(book, "identity.key"),
		filepath.Join(tut.Registry(0), "digest", "A", "witness"),
		filepath.Join(tut.Home(1), "book", station.ExchangeName),
		filepath.Join(tut.Shared(), "file"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := tut.Check(0, book); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(outside, path); err != nil {
			t.Fatal(err)
		}
		if tut.Check(0, book, path) == nil || tut.Check(0, book) == nil {
			t.Fatalf("accepted linked input or implicit state %q", path)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(outside, filepath.Join(tut.Shared(), "alias")); err != nil {
		t.Fatal(err)
	}
	if err := tut.Close(); err != nil || string(read(t, outside)) != "keep" {
		t.Fatalf("unsafe hard link cleanup: %v", err)
	}
}

func TestTutorialRejectsDirectoryLink(t *testing.T) {
	_, _, scratch := isolatedSites(t)
	outside := filepath.Join(scratch, "daily")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	keep := write(t, filepath.Join(outside, "keep"), []byte("keep"))
	tut := newExercise(t)
	link := filepath.Join(tut.Home(0), "redirect")
	makeTutorialLink(t, link, outside)
	if string(read(t, filepath.Join(link, "keep"))) != "keep" {
		t.Fatal("invalid test link")
	}
	if tut.Check(0, filepath.Join(link, "book")) == nil || tut.Check(0, "", filepath.Join(link, "keep")) == nil || tut.Check(0, "", "", filepath.Join(link, "new")) == nil {
		t.Fatal("accepted redirected book, input or new output")
	}
	if err := tut.Close(); err != nil || string(read(t, keep)) != "keep" {
		t.Fatalf("unsafe directory link cleanup: %v", err)
	}
}

func TestTutorialCloseReplacementAndRetry(t *testing.T) {
	for _, which := range []string{"workspace", "home", "registry", "shared"} {
		t.Run(which, func(t *testing.T) {
			_, _, scratch := isolatedSites(t)
			tut := newExercise(t)
			root := filepath.Dir(tut.Shared())
			path := map[string]string{"workspace": root, "home": tut.Home(0), "registry": tut.Registry(1), "shared": tut.Shared()}[which]
			moved := filepath.Join(scratch, "original")
			if err := os.Rename(path, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			keep := write(t, filepath.Join(path, "unrelated"), []byte("keep"))
			before := tree(t, scratch)
			if tut.Check(0, "") == nil || tut.Close() == nil || string(read(t, keep)) != "keep" || !maps.Equal(before, tree(t, scratch)) {
				t.Fatal("accepted or removed replacement directory")
			}
			if err := os.Rename(path, filepath.Join(scratch, "unrelated")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(moved, path); err != nil {
				t.Fatal(err)
			}
			if tut.Check(0, "") == nil || tut.Close() != nil {
				t.Fatal("failed close reactivated the exercise or could not be retried")
			}
			if _, err := os.Stat(root); !os.IsNotExist(err) {
				t.Fatal("exercise remained after retry")
			}
		})
	}
}

func TestTutorialRedirectedTemp(t *testing.T) {
	_, _, scratch := isolatedSites(t)
	real := filepath.Join(scratch, "daily")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(scratch, "redirect")
	makeTutorialLink(t, link, real)
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(key, link)
	}
	if tut, err := desktop.NewTutorial(); err == nil || tut != nil {
		tut.Close()
		t.Fatal("created practice data through a redirected temporary directory")
	}
	if entries, err := os.ReadDir(real); err != nil || len(entries) != 0 {
		t.Fatal("wrote to redirected directory")
	}
}

func TestTutorialMovedRoot(t *testing.T) {
	_, _, scratch := isolatedSites(t)
	tut := newExercise(t)
	root := filepath.Dir(tut.Shared())
	moved := filepath.Join(scratch, "moved")
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	if tut.Check(0, "") == nil || tut.Close() == nil {
		t.Fatal("reported success while private data still exists")
	}
	if err := os.Rename(moved, root); err != nil {
		t.Fatal(err)
	}
	if err := tut.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTutorialAlreadyRemoved(t *testing.T) {
	isolatedSites(t)
	tut := newExercise(t)
	root := filepath.Dir(tut.Shared())
	if filepath.Dir(root) != os.TempDir() || !strings.HasPrefix(filepath.Base(root), "splitpad-tutorial-") {
		t.Fatal("unexpected exercise path")
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := tut.Close(); err != nil {
		t.Fatal(err)
	}
}
