package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type offlineOutput struct{}

func (offlineOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestCheckOutputAndSourceWarning(t *testing.T) {
	a, _ := inspectionPair(t)
	for _, jsonMode := range []bool{false, true} {
		if err := checkProfile(a, jsonMode, offlineOutput{}); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("lost output: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(a.Home, "source.private.json"), []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := checkProfile(a, true, &out); err != nil {
		t.Fatal(err)
	}
	wantCheckJSON(t, out.Bytes(), map[string]any{"healthy": true, "send_ready": true, "source": "unavailable", "source_warning": true})
	out.Reset()
	if err := checkProfile(a, false, &out); err != nil || !strings.Contains(out.String(), "警告") {
		t.Fatalf("missing receipt warning: %v", err)
	}
}
