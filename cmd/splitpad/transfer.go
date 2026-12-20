package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/carrier"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func carrierCommand(cmd string) bool { return cmd == "carriers" || cmd == "pack" || cmd == "unpack" }
func convert(args []string, w io.Writer) error {
	if args[0] == "carriers" {
		if len(args) != 1 {
			return errors.New("carriers takes no options")
		}
		fmt.Fprintln(w, strings.Join(carrier.Names(), "\n"))
		return nil
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(w)
	var path, dest, name string
	singleString(f, &path, "in", "input file")
	singleString(f, &dest, "out", "new output file")
	singleString(f, &name, "codec", "required: "+strings.Join(carrier.Names(), " or "))
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 || name == "" || path == "" || dest == "" {
		return errors.New("specify -codec NAME -in FILE -out NEW")
	}
	runCodec := carrier.Pack
	if args[0] == "unpack" {
		runCodec = carrier.Unpack
	}
	if err := station.ConvertFile(path, dest, func(dst io.Writer, src io.Reader) error { return runCodec(name, dst, src) }); err != nil {
		return err
	}
	fmt.Fprintln(w, "只检查了信封外形，未认证；请用 open 核验内容和身份。")
	return nil
}

type report struct {
	Schema         string  `json:"schema"`
	Format         string  `json:"format"`
	Volume         uint32  `json:"volume"`
	Role           string  `json:"role"`
	Peer           string  `json:"peer_fingerprint"`
	Content        int64   `json:"content_bytes"`
	Cost           uint64  `json:"otp_bytes"`
	Envelope       uint64  `json:"envelope_bytes"`
	Remaining      uint64  `json:"remaining_before"`
	After          *uint64 `json:"remaining_if_sent"`
	Ready          bool    `json:"can_reserve_now"`
	Reason         string  `json:"reason"`
	Source         string  `json:"source"`
	Entropy        string  `json:"entropy"`
	Authentication string  `json:"authentication"`
	Signature      string  `json:"signature"`
	ForwardSecrecy bool    `json:"forward_secrecy"`
	PQSignature    bool    `json:"post_quantum_signature"`
	LengthHiding   string  `json:"length_hiding"`
}

// A snapshot, never a commitment: seal will re-open and re-check everything.
func preview(p station.Profile, path string, stream, asJSON bool, out io.Writer) error {
	plan, err := station.PlanFile(path, stream)
	if err != nil {
		return err
	}
	origin, err := p.Provenance()
	if err != nil {
		return err
	}
	s, err := p.Status()
	if err != nil {
		return err
	}
	r := report{Schema: "splitpad/plan/1", Format: plan.Format, Volume: p.Volume, Role: string(s.Role), Peer: s.PeerFingerprint, Content: plan.ContentBytes, Cost: plan.Cost, Envelope: plan.EnvelopeBytes, Remaining: s.Capacity - s.Used, Source: origin, Entropy: "unverified", Authentication: "XChaCha20-Poly1305", Signature: "Ed25519", LengthHiding: "256-byte buckets"}
	if r.Format == "SP02" {
		r.Authentication = "Tink AES256-GCM-HKDF streaming"
		r.Signature = "Ed25519ph"
	}
	switch {
	case s.Frozen:
		r.Reason = "frozen"
	case plan.Cost > r.Remaining:
		r.Reason = "insufficient_capacity"
	default:
		r.Ready = true
		r.Reason = "ready"
		after := r.Remaining - r.Cost
		r.After = &after
	}
	if asJSON {
		return json.NewEncoder(out).Encode(r)
	}
	fmt.Fprintf(out, "%s · 卷 %d · 发送方 %s\n对方公钥指纹：%s\n", r.Format, r.Volume, r.Role, r.Peer)
	fmt.Fprintf(out, "输入 %d B   OTP 消耗 %d B   信封 %d B\n余额 %d B   状态 %s\n", r.Content, r.Cost, r.Envelope, r.Remaining, r.Reason)
	if r.After != nil {
		fmt.Fprintf(out, "若现在发送，预计剩余 %d B\n", *r.After)
	}
	fmt.Fprintf(out, "%s + %s；来源 %s\n", r.Authentication, r.Signature, r.Source)
	fmt.Fprintln(out, "熵未验证；长度按 256 B 分档；不提供前向保密或后量子签名。预览不预留额度。")
	return nil
}
