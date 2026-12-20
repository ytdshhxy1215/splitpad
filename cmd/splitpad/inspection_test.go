package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func inspectionPair(t *testing.T) (station.Profile, station.Profile) {
	t.Helper()
	root := t.TempDir()
	a := station.Profile{Home: filepath.Join(root, "A"), Registry: filepath.Join(root, "registry")}
	b := station.Profile{Home: filepath.Join(root, "B"), Registry: a.Registry}
	src := filepath.Join(root, "synthetic")
	pad := make([]byte, 512)
	rand.Read(pad)
	if err := station.Publish(src, pad); err != nil {
		t.Fatal(err)
	}
	fpA, err := a.Init('A', src)
	if err != nil {
		t.Fatal(err)
	}
	fpB, err := b.Init('B', src)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Link(filepath.Join(b.Home, station.ExchangeName), fpB); err != nil {
		t.Fatal(err)
	}
	if err := b.Link(filepath.Join(a.Home, station.ExchangeName), fpA); err != nil {
		t.Fatal(err)
	}
	return a, b
}

func TestCLIVerifyHistoryOnly(t *testing.T) {
	for _, format := range []string{"SP01", "SP02"} {
		t.Run(format, func(t *testing.T) {
			a, b := inspectionPair(t)
			dir := filepath.Dir(a.Home)
			src, env, dst := filepath.Join(dir, "input"), filepath.Join(dir, "message"), filepath.Join(dir, "output")
			const text = "private synthetic payload"
			if err := station.Publish(src, []byte(text)); err != nil {
				t.Fatal(err)
			}
			if plan, err := a.SealFile(src, env, format == "SP02"); err != nil || plan.Format != format {
				t.Fatalf("seal %s: %v", format, err)
			}
			args := []string{"verify", "-home", b.Home, "-volume", "0", "-in", env}
			var out bytes.Buffer
			if err := run(append(args, "-out", dst), b.Registry, &out); err == nil {
				t.Fatal("verify accepted -out")
			}
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal("verify produced an output file")
			}
			out.Reset()
			if err := run(args, b.Registry, &out); err != nil {
				t.Fatal(err)
			}
			var offline bytes.Buffer
			if err := run(args, "", &offline); err != nil || offline.String() != out.String() {
				t.Fatalf("verify without registry configuration: %v", err)
			}
			r, err := b.OpenFile(env, dst, false)
			if err != nil || !r.Checked || r.Duplicate {
				t.Fatalf("expected first delivery after verify: %v", err)
			}
			lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
			if len(lines) != 2 || lines[0] != fmt.Sprintf("verified=%x", r.ID) ||
				!strings.Contains(lines[1], "警告") || !strings.Contains(lines[1], "未检查重放") ||
				strings.Contains(out.String(), text) || strings.Contains(out.String(), "duplicate=") {
				t.Fatalf("expected only a verified ID and replay warning: %q", out.String())
			}
			out.Reset()
			if err := run([]string{"verify", "-home", a.Home, "-volume", "0", "-in", env}, "", &out); err == nil || out.Len() != 0 {
				t.Fatal("wrong direction returned success or verification output")
			}
		})
	}
}

// Check key presence explicitly: e.g. an omitted send_ready must not pass as
// false, and unknown ledger counters must not masquerade as zero usage.
func wantCheckJSON(t *testing.T, out []byte, want map[string]any) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid check JSON: %v (%q)", err, out)
	}
	for key, value := range want {
		if v, ok := got[key]; !ok || v != value {
			t.Errorf("expected %s=%v in %s", key, value, out)
		}
	}
}

func TestCLICheckExhaustion(t *testing.T) {
	a, _ := inspectionPair(t)
	args := []string{"check", "-home", a.Home, "-volume", "0"}
	want := map[string]any{"volume": 0.0, "pair": "ok", "material": "ok", "ledger": "ok", "source": "external-unverified",
		"healthy": true, "send_ready": true, "frozen": false, "used": 0.0, "capacity": 256.0, "remaining": 256.0}
	var out bytes.Buffer
	if err := run(append(args, "-json"), a.Registry, &out); err != nil {
		t.Fatal(err)
	}
	wantCheckJSON(t, out.Bytes(), want)
	if _, n, err := a.Seal(nil); err != nil || n != 256 {
		t.Fatalf("check consumed the last bucket: %v", err)
	}
	out.Reset()
	if err := run(append(args, "-json"), a.Registry, &out); err != nil {
		t.Fatal(err)
	}
	want["send_ready"], want["used"], want["remaining"] = false, 256.0, 0.0
	wantCheckJSON(t, out.Bytes(), want)
	out.Reset()
	if err := run(args, a.Registry, &out); err != nil || !strings.Contains(out.String(), "send_ready=false") {
		t.Fatalf("normal exhaustion: %q %v", out.String(), err)
	}
	if err := os.Rename(a.Registry, a.Registry+".offline"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(args, a.Registry, &out); err == nil || !strings.Contains(out.String(), "ledger=unavailable") || !strings.Contains(out.String(), "send_ready=false") {
		t.Fatalf("missing ledger: %q %v", out.String(), err)
	}
	if _, err := os.Stat(a.Registry); !os.IsNotExist(err) {
		t.Fatal("check recreated the missing registry")
	}
}

func TestCLICheckFailureExit(t *testing.T) {
	// Run the actual main entry point with all configuration roots redirected
	// to an empty temporary directory. Keep stderr separate from JSON stdout.
	if home := os.Getenv("SPLITPAD_TEST_CHECK_HOME"); home != "" {
		os.Args = []string{"splitpad", "check", "-home", home, "-volume", "0", "-json"}
		main()
		return
	}
	a, _ := inspectionPair(t)
	config := t.TempDir()
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-test.run=^TestCLICheckFailureExit$")
	cmd.Dir = config
	cmd.Env = append(cmd.Environ(), "SPLITPAD_TEST_CHECK_HOME="+a.Home,
		"LOCALAPPDATA="+config, "XDG_CONFIG_HOME="+config, "HOME="+config)
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() <= 0 {
		t.Fatalf("expected nonzero check exit: %v (%q)", err, out)
	}
	wantCheckJSON(t, out, map[string]any{"volume": 0.0, "pair": "ok", "material": "ok", "ledger": "unavailable",
		"healthy": false, "send_ready": false, "capacity": 256.0, "used": nil, "remaining": nil, "frozen": nil})
	if entries, err := os.ReadDir(config); err != nil || len(entries) != 0 {
		t.Fatalf("check did not leave the temporary configuration directory empty: %v", err)
	}
}
