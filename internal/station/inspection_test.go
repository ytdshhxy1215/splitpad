package station_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/ledger"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

// Include both sites, all ledger files, inputs and empty directories. Checking
// Used alone would miss an inbound registration or a newly created registry.
func inspectionTree(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	files := make(map[string][32]byte)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			files[path] = [32]byte{}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func wantInspection(t *testing.T, p station.Profile, want station.Inspection) {
	t.Helper()
	root := filepath.Dir(p.Home)
	before := inspectionTree(t, root)
	if got := p.Inspect(); got != want {
		t.Errorf("Inspect() = %+v, want %+v", got, want)
	}
	if !maps.Equal(before, inspectionTree(t, root)) {
		t.Fatal("Inspect changed the temporary site, registry or files")
	}
}

func TestInspectSendBoundary(t *testing.T) {
	a, b := pair(t, 1024)
	want := station.Inspection{Pair: "ok", Material: "ok", Ledger: "ok", Source: "external-unverified", Capacity: 512, SendReady: true}
	wantInspection(t, a, want)
	volumeMessage(t, a, "first")
	want.Used = 256 // exactly one bucket left
	wantInspection(t, a, want)
	volumeMessage(t, a, "last")
	want.Used, want.SendReady = 512, false
	wantInspection(t, a, want)

	// An external pad can leave a nonzero remainder smaller than one bucket.
	child, _ := linkVolumePair(t, a, b, 7, freshPad(t, filepath.Join(t.TempDir(), "raw"), 1022))
	volumeMessage(t, child, "one")
	want.Volume, want.Capacity, want.Used = 7, 511, 256
	wantInspection(t, child, want)
}

func TestInspectUnavailable(t *testing.T) {
	for _, failure := range []string{"volume", "material", "ledger", "partial-ledger"} {
		t.Run(failure, func(t *testing.T) {
			a, _ := pair(t, 1024)
			volumeMessage(t, a, "spent")
			want := station.Inspection{Pair: "ok", Material: "ok", Ledger: "ok", Source: "external-unverified", Capacity: 512, Used: 256}
			switch failure {
			case "volume":
				a.Volume = 9
				want = station.Inspection{Volume: 9, Pair: "unavailable", Material: "unchecked", Ledger: "unchecked", Source: "unavailable"}
			case "material":
				path := filepath.Join(a.Home, "material.spad")
				if err := os.Rename(path, path+".offline"); err != nil {
					t.Fatal(err)
				}
				want.Material = "unavailable"
			case "ledger", "partial-ledger":
				if failure == "ledger" {
					if err := os.Rename(a.Registry, a.Registry+".offline"); err != nil {
						t.Fatal(err)
					}
				} else {
					// Simulate an incomplete witness write, never a real writer.
					dirs, err := os.ReadDir(a.Registry)
					if err != nil || len(dirs) != 1 {
						t.Fatalf("expected one synthetic registry entry: %v", err)
					}
					if err := os.Truncate(filepath.Join(a.Registry, dirs[0].Name(), "A", "witness"), 1); err != nil {
						t.Fatal(err)
					}
				}
				want.Ledger, want.Used = "unavailable", 0
			}
			wantInspection(t, a, want)
		})
	}
}

func TestInspectRecordedSource(t *testing.T) {
	a, _ := pair(t, 1024)
	raw, err := os.ReadFile(filepath.Join(a.Home, "material.spad"))
	if err != nil {
		t.Fatal(err)
	}
	// A synthetic local receipt, not a hardware generation or entropy test.
	record := fmt.Sprintf(`{
		"format":"splitpad/source/1", "source":"intel-rdseed64", "bytes":1024, "sha256":"%x",
		"created_utc":"2025-01-01T00:00:00Z", "cpuid_signature":"00123456",
		"review_sha256":"%x", "retries":7, "guard":"adjacent64-pass"
	}`, sha256.Sum256(raw), sha256.Sum256([]byte("synthetic")))
	path := filepath.Join(a.Home, "source.private.json")
	if err := station.Publish(path, []byte(record)); err != nil {
		t.Fatal(err)
	}
	want := station.Inspection{Pair: "ok", Material: "ok", Ledger: "ok", Source: "recorded-unverified", Capacity: 512, SendReady: true}
	wantInspection(t, a, want)
	if err := os.Truncate(path, 1); err != nil {
		t.Fatal(err)
	}
	want.Source = "unavailable"
	wantInspection(t, a, want)
}

func TestInspectFrozenAndVerifyConflict(t *testing.T) {
	a, b := pair(t, 1024)
	root := filepath.Dir(a.Home)
	// As in TestConflictStopsPairedSite, only copy disposable synthetic state.
	stale := a
	stale.Registry = filepath.Join(root, "synthetic-snapshot")
	if err := os.CopyFS(stale.Registry, os.DirFS(a.Registry)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(volumeMessage(t, a, "first"), false); err != nil {
		t.Fatal(err)
	}
	conflict := volumeMessage(t, stale, "other")
	path := filepath.Join(root, "conflict")
	if err := station.Publish(path, conflict); err != nil {
		t.Fatal(err)
	}
	want := station.Inspection{Pair: "ok", Material: "ok", Ledger: "ok", Source: "external-unverified", Capacity: 512, SendReady: true}
	for _, frozen := range []bool{false, true} {
		if frozen {
			if _, err := b.Open(conflict, false); !errors.Is(err, ledger.ErrOverlap) {
				t.Fatalf("expected verified overlap: %v", err)
			}
			want.Frozen, want.SendReady = true, false
		}
		before := inspectionTree(t, root)
		if _, err := b.VerifyFile(path); err != nil {
			t.Fatalf("history check consulted replay state: %v", err)
		}
		if !maps.Equal(before, inspectionTree(t, root)) {
			t.Fatal("verification modified overlap history")
		}
		wantInspection(t, b, want)
	}
}

func TestVerifyFileHistoryOnly(t *testing.T) {
	for _, format := range []string{"SP01", "SP02"} {
		t.Run(format, func(t *testing.T) {
			size := 73
			if format == "SP02" {
				size += 1 << 20 // require authentication beyond the first segment
			}
			a, b := pair(t, 2*(size+512))
			root := filepath.Dir(a.Home)
			t.Chdir(root)
			input := freshPad(t, filepath.Join(root, "input"), size)
			env := filepath.Join(root, "envelope")
			plan, err := a.SealFile(input, env, format == "SP02")
			if err != nil || plan.Format != format {
				t.Fatalf("seal %s: %+v %v", format, plan, err)
			}
			raw, err := os.ReadFile(env)
			if err != nil {
				t.Fatal(err)
			}
			badTag, badSuite, badMagic := bytes.Clone(raw), bytes.Clone(raw), bytes.Clone(raw)
			badTag[len(raw)-1] ^= 1
			badSuite[4] ^= 1
			badMagic[0] ^= 1
			damaged := map[string][]byte{"short": raw[:4], "magic": badMagic, "suite": badSuite,
				"tail": badTag, "truncated": raw[:len(raw)-1], "trailing": append(raw, 0)}
			for name, data := range damaged {
				if err := station.Publish(filepath.Join(root, name), data); err != nil {
					t.Fatal(err)
				}
			}

			_, other := linkVolumePair(t, a, b, 7, freshPad(t, filepath.Join(root, "other-pad"), 1024))
			// Neither verifier should need a writable temporary plaintext spool.
			for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(key, input) // an existing file, not a directory
			}
			before := inspectionTree(t, root)
			reject := func(p station.Profile, path string) {
				t.Helper()
				if id, err := p.VerifyFile(path); err == nil || id != [16]byte{} {
					t.Errorf("volume %d: invalid %s accepted or returned an ID", p.Volume, filepath.Base(path))
				}
			}
			for name := range damaged {
				reject(b, filepath.Join(root, name))
			}
			reject(a, env)     // wrong direction
			reject(other, env) // valid but unrelated volume; no retry on the root
			missing := b
			missing.Volume = 42
			reject(missing, env) // must not fall back to volume zero
			id, err := b.VerifyFile(env)
			if err != nil || id == [16]byte{} {
				t.Fatalf("verify: missing ID or error: %v", err)
			}
			if !maps.Equal(before, inspectionTree(t, root)) {
				t.Fatal("VerifyFile changed state or left output behind")
			}
			r, err := b.OpenFile(env, filepath.Join(root, "delivered"), false)
			if err != nil || !r.Checked || r.Duplicate || r.ID != id {
				t.Fatalf("first delivery after verification: checked=%t duplicate=%t ID match=%t err=%v", r.Checked, r.Duplicate, r.ID == id, err)
			}

			if err := os.Rename(b.Registry, b.Registry+".offline"); err != nil {
				t.Fatal(err)
			}
			before = inspectionTree(t, root)
			for _, reg := range []string{b.Registry, ""} {
				history := b
				history.Registry = reg
				if got, err := history.VerifyFile(env); err != nil || got != id {
					t.Fatalf("historical verification without a ledger: %v", err)
				}
			}
			if !maps.Equal(before, inspectionTree(t, root)) {
				t.Fatal("history verification recreated state or wrote output")
			}
			pad := filepath.Join(b.Home, "material.spad")
			if err := os.Rename(pad, pad+".offline"); err != nil {
				t.Fatal(err)
			}
			reject(b, env) // authentic input still requires the selected material
		})
	}
}
