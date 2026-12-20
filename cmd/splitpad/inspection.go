package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func verifyHistory(p station.Profile, in string, out io.Writer) error {
	id, err := p.VerifyFile(in)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "verified=%x\n警告：仅核验身份与信封完整性，未检查重放、重复或区间重叠；未登记、未输出明文。\n", id)
	return err
}

// Null means unknown; never present a lost cursor as free capacity or zero use.
type checkReport struct {
	Schema        string  `json:"schema"`
	Volume        uint32  `json:"volume"`
	Pair          string  `json:"pair"`
	Material      string  `json:"material"`
	Ledger        string  `json:"ledger"`
	Source        string  `json:"source"`
	Used          *uint64 `json:"used"`
	Capacity      *uint64 `json:"capacity"`
	Remaining     *uint64 `json:"remaining"`
	Frozen        *bool   `json:"frozen"`
	SendReady     bool    `json:"send_ready"`
	Healthy       bool    `json:"healthy"`
	SourceWarning bool    `json:"source_warning"`
}

func checkProfile(p station.Profile, asJSON bool, out io.Writer) error {
	s := p.Inspect()
	r := checkReport{Schema: "splitpad/check/1", Volume: s.Volume, Pair: s.Pair, Material: s.Material, Ledger: s.Ledger, Source: s.Source, SendReady: s.SendReady}
	if s.Pair == "ok" {
		r.Capacity = &s.Capacity
	}
	if s.Ledger == "ok" {
		remaining := s.Capacity - s.Used
		r.Used = &s.Used
		r.Remaining = &remaining
		r.Frozen = &s.Frozen
	}
	// The operator receipt is informational. Report it independently of
	// send readiness: neither its presence nor its absence certifies the pad.
	r.SourceWarning = s.Source == "unavailable"
	r.Healthy = s.Pair == "ok" && s.Material == "ok" && s.Ledger == "ok" && !s.Frozen
	if asJSON {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			return err
		}
	} else {
		var text bytes.Buffer
		fmt.Fprintf(&text, "volume=%d pair=%s material=%s ledger=%s source=%s\n", s.Volume, s.Pair, s.Material, s.Ledger, s.Source)
		if r.Remaining != nil {
			fmt.Fprintf(&text, "used=%d capacity=%d remaining=%d frozen=%t\n", s.Used, s.Capacity, *r.Remaining, s.Frozen)
		}
		fmt.Fprintf(&text, "healthy=%t send_ready=%t\n只检查本地一致性，不能认证熵来源或排除整套状态回滚。\n", r.Healthy, r.SendReady)
		if r.SourceWarning {
			fmt.Fprintln(&text, "警告：来源履历不可用，请线下核对。此字段不参与本地容量判断。")
		}
		if _, err := text.WriteTo(out); err != nil {
			return err
		}
	}
	if !r.Healthy {
		return errors.New("profile check did not pass; preserve state and stop sending")
	}
	return nil
}
