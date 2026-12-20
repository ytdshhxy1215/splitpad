package desktop_test

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/desktop"
	"github.com/ytdshhxy1215/splitpad/internal/localstate"
	"github.com/ytdshhxy1215/splitpad/internal/wire"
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

func exerciseSend(t *testing.T, tut *desktop.Tutorial, plain string) string {
	t.Helper()
	want, err := wire.Cost(len(plain))
	if err != nil {
		t.Fatal(err)
	}
	cipher, cost, err := tut.Encrypt(plain)
	if err != nil || cost != want {
		t.Fatalf("tutorial send cost=%d, want %d, err=%v", cost, want, err)
	}
	textEnvelope(t, cipher)
	return cipher
}

func exerciseReceive(t *testing.T, tut *desktop.Tutorial, cipher, want string) {
	t.Helper()
	plain, duplicate, err := tut.Decrypt(cipher)
	if err != nil || duplicate || plain != want {
		t.Fatalf("expected exact first delivery, duplicate=%t, err=%v", duplicate, err)
	}
}

func rejectExerciseReceive(t *testing.T, tut *desktop.Tutorial, cipher string) {
	t.Helper()
	if plain, dup, err := tut.Decrypt(cipher); err == nil || plain != "" || dup {
		t.Fatal("unexpected tutorial delivery or plaintext on failure")
	}
}

func rejectExerciseSend(t *testing.T, tut *desktop.Tutorial, plain string) {
	t.Helper()
	if cipher, cost, err := tut.Encrypt(plain); err == nil || cipher != "" || cost != 0 {
		t.Fatal("unexpected tutorial send or charge")
	}
}

func TestTutorialTurnsAndRetry(t *testing.T) {
	_, _, scratch := isolatedSites(t)
	tut := newExercise(t)
	const first = "  你好，乙🙂\r\n第二行\t"
	rejectExerciseSend(t, tut, first)
	rejectExerciseReceive(t, tut, "")
	if err := tut.Pair(); err != nil {
		t.Fatal(err)
	}
	if err := tut.Pair(); err == nil {
		t.Fatal("paired twice")
	}
	rejectExerciseReceive(t, tut, "")
	rejectExerciseSend(t, tut, " \n\t")
	cipher := exerciseSend(t, tut, first)
	before := tree(t, scratch)
	rejectExerciseSend(t, tut, "too soon")
	rejectExerciseReceive(t, tut, "incomplete")
	raw := textEnvelope(t, cipher)
	raw[len(raw)-1] ^= 1
	rejectExerciseReceive(t, tut, encodeText(raw))
	if !maps.Equal(before, tree(t, scratch)) {
		t.Fatal("failed attempt changed tutorial files")
	}
	exerciseReceive(t, tut, "\n"+cipher+" \t", first)
	rejectExerciseReceive(t, tut, cipher)

	reply := strings.Repeat("收到了！", 24)
	back := exerciseSend(t, tut, reply)
	// B's previous incoming envelope must not be readable by A on the reply turn.
	rejectExerciseReceive(t, tut, cipher)
	exerciseReceive(t, tut, back, reply)
	next := exerciseSend(t, tut, first)
	rejectExerciseReceive(t, tut, back)
	exerciseReceive(t, tut, next, first)
}

func TestTutorialResetAndIsolation(t *testing.T) {
	a, b, scratch := isolatedSites(t)
	// Simulate an existing account, including a live ledger at the launcher's default path.
	registry, err := localstate.Registry()
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(a.root, registry); err != nil || !filepath.IsLocal(rel) {
		t.Fatal("registry escaped the isolated account")
	}
	b.Registry = registry
	pair(t, a, b, 4096)
	const plain = "同一条消息，独立站点"
	real, _, err := a.Seal([]byte(plain))
	if err != nil {
		t.Fatal(err)
	}
	account := tree(t, a.root)
	write(t, filepath.Join(scratch, "unrelated.txt"), []byte("keep"))
	baseline := tree(t, scratch)
	old := newExercise(t)
	if err := old.Pair(); err != nil {
		t.Fatal(err)
	}
	previous := exerciseSend(t, old, plain)
	if maps.Equal(baseline, tree(t, scratch)) || !maps.Equal(account, tree(t, a.root)) {
		t.Fatal("exercise did not stay in separate temporary storage")
	}
	rejectExerciseReceive(t, old, encodeText(real))
	b.rejectText(t, true, previous, [32]byte{})
	for range 2 {
		if err := old.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if old.Pair() == nil {
		t.Fatal("closed exercise reactivated")
	}
	rejectExerciseSend(t, old, plain)
	rejectExerciseReceive(t, old, previous)
	if !maps.Equal(baseline, tree(t, scratch)) {
		t.Fatal("reset left files or removed unrelated data")
	}

	fresh := newExercise(t)
	rejectExerciseSend(t, fresh, plain)
	if err := fresh.Pair(); err != nil {
		t.Fatal(err)
	}
	current := exerciseSend(t, fresh, plain)
	rejectExerciseReceive(t, fresh, previous)
	exerciseReceive(t, fresh, current, plain)
	if err := fresh.Close(); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(account, tree(t, a.root)) || !maps.Equal(baseline, tree(t, scratch)) {
		t.Fatal("tutorial changed the account or left temporary data")
	}
	if r, err := b.Open(real, false); err != nil || !r.Checked || r.Duplicate || string(r.Data) != plain {
		t.Fatalf("unrelated delivery changed during tutorial: %v", err)
	}
}
