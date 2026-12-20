// Command splitpad is an experimental offline file tool, not a chat service.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

const usage = `Splitpad · 双人离线文件实验 / SP01 + SP02 (experimental)

  splitpad demo
  splitpad entropy
  splitpad benchmark [-bytes N]
  splitpad generate -bytes N -out NEW_DIR -review FILE -assessment FILE
  splitpad volumes -home DIR
  splitpad retire -home DIR -volume N -confirm-retire
  以下命令均支持 [-volume N]，默认 0：
  splitpad init   -home DIR -role A|B -pad RAW_OR_BUNDLE
  splitpad link   -home DIR -peer EXCHANGE -fingerprint HEX
  splitpad status -home DIR
  splitpad check  -home DIR [-json]
  splitpad verify -home DIR -in FILE.spmsg
  splitpad plan   -home DIR -in FILE [-stream] [-json]
  splitpad seal   -home DIR -in FILE -out NEW.spmsg [-stream]
  splitpad open   -home DIR -in FILE.spmsg -out NEW [-history-only]

  不读取站点的载体工具：
  splitpad carriers
  splitpad pack   -codec raw|base64 -in FILE.spmsg -out NEW
  splitpad unpack -codec raw|base64 -in FILE -out NEW.spmsg

只在可信离线渠道传递原始卷和 exchange.spkey；两者都是秘密。
只支持一个站点一个对方。≤8 MiB 默认 SP01；更大文件自动用 SP02。未验证物理熵，不承诺前向保密。
未经独立审查，不用于敏感通信。禁止重置账本、克隆发送站点或复用旧材料。`

func registry() (string, error) {
	var root string
	var err error
	if runtime.GOOS == "windows" {
		// Do not put the one-writer registry in a roaming profile.
		root = os.Getenv("LOCALAPPDATA")
	} else {
		root, err = os.UserConfigDir()
	}
	if err != nil || !filepath.IsAbs(root) {
		return "", errors.New("no absolute local configuration directory")
	}
	return filepath.Join(root, "splitpad", "ledger-v1"), nil
}

func main() {
	args := os.Args[1:]
	var root string
	var err error
	if len(args) > 0 && args[0] != "demo" && args[0] != "verify" && !help(args[0]) && !hardwareCommand(args[0]) && !carrierCommand(args[0]) {
		root, err = registry()
	}
	if err == nil {
		err = run(args, root, os.Stdout)
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "splitpad:", err)
		os.Exit(1)
	}
}

func help(s string) bool { return s == "help" || s == "-h" || s == "--help" }

func run(args []string, root string, out io.Writer) error {
	if len(args) == 0 || help(args[0]) {
		fmt.Fprintln(out, usage)
		return nil
	}
	if args[0] == "demo" {
		if len(args) != 1 {
			return errors.New("demo takes no arguments")
		}
		return demo(out)
	}
	cmd := args[0]
	if carrierCommand(cmd) {
		return convert(args, out)
	}
	if hardwareCommand(cmd) {
		return hardware(args, out)
	}
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(out)
	var home, role, pad, peer, fp, in, dest string
	var historical, confirm, stream, asJSON bool
	var volume string
	if cmd != "volumes" {
		def := "0"
		if cmd == "retire" {
			def = ""
		}
		volume = def
		singleString(flags, &volume, "volume", "local volume number (0=base)")
	}
	singleString(flags, &home, "home", "local profile directory")
	switch cmd {
	case "init":
		flags.StringVar(&role, "role", "", "offline-agreed A or B")
		flags.StringVar(&pad, "pad", "", "fresh, confidential external material (source unverified)")
	case "link":
		flags.StringVar(&peer, "peer", "", "peer's confidential exchange.spkey")
		flags.StringVar(&fp, "fingerprint", "", "peer's public fingerprint verified in person")
	case "open", "seal", "plan":
		singleString(flags, &in, "in", "input file")
		if cmd != "plan" {
			singleString(flags, &dest, "out", "new output file, never overwritten")
		}
		if cmd != "open" {
			flags.BoolVar(&stream, "stream", false, "select SP02 even for small files")
		}
		if cmd == "plan" {
			flags.BoolVar(&asJSON, "json", false, "print a versioned JSON report")
		}
		if cmd == "open" {
			flags.BoolVar(&historical, "history-only", false, "explicit historical read: skip receive history, still authenticate")
		}
	case "verify":
		singleString(flags, &in, "in", "historical envelope to authenticate without output or replay checks")
	case "check":
		flags.BoolVar(&asJSON, "json", false, "report a redacted profile inspection")
	case "status", "volumes":
	case "retire":
		flags.BoolVar(&confirm, "confirm-retire", false, "permanently consume this volume's remaining local send capacity")
	default:
		return fmt.Errorf("unknown command %q; use splitpad help", cmd)
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 || home == "" {
		return errors.New("expected -home DIR and named options only")
	}
	p := station.Profile{Home: home, Registry: root}
	if cmd == "volumes" {
		return listVolumes(p, out)
	}
	id, err := volumeNumber(volume)
	if err != nil {
		return err
	}
	p.Volume = id
	switch cmd {
	case "verify":
		if in == "" {
			return errors.New("verify requires -in FILE")
		}
		return verifyHistory(p, in, out)
	case "check":
		return checkProfile(p, asJSON, out)
	case "init":
		if len(role) != 1 || pad == "" {
			return errors.New("init requires -role A|B and -pad RAW")
		}
		own, err := p.Init(role[0], pad)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "role=%s\nfingerprint=%s\nexchange=%s\n", role, own, filepath.Join(p.VolumeDir(), station.ExchangeName))
		fmt.Fprintln(out, "交换件含密钥，必须保密并当面核验。材料来源未验证。")
	case "link":
		if peer == "" || fp == "" {
			return errors.New("link requires -peer EXCHANGE and -fingerprint HEX")
		}
		if err := p.Link(peer, strings.ToLower(fp)); err != nil {
			return err
		}
		fmt.Fprintln(out, "配对已固定。仅在双方均完成配对后开始使用。")
	case "retire":
		if !confirm {
			return errors.New("retire requires explicit -volume N and -confirm-retire")
		}
		burned, err := p.Retire()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "volume=%d permanently_discarded=%d bytes (local send only)\n", id, burned)
	case "status":
		source, err := p.Provenance()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "volume=%d\nsource=%s\n", id, source)
		st, err := p.Status()
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "role=%c\npeer=%s\nused=%d\ncapacity=%d\nremaining=%d\n", st.Role, st.PeerFingerprint, st.Used, st.Capacity, st.Capacity-st.Used)
		fmt.Fprintf(out, "frozen=%t\n", st.Frozen)
		fmt.Fprintln(out, "SP01 / SP02: OTP + AEAD + 签名。熵未验证；不提供前向保密或后量子签名。")
	case "plan":
		if in == "" {
			return errors.New("plan requires -in FILE")
		}
		return preview(p, in, stream, asJSON, out)
	case "seal", "open":
		if in == "" || dest == "" {
			return errors.New("both -in FILE and -out NEW are required")
		}
		if cmd == "seal" {
			return sealFile(p, in, dest, stream, out)
		}
		return openFile(p, in, dest, historical, out)
	}
	return nil
}

func sealFile(p station.Profile, in, dest string, stream bool, out io.Writer) error {
	plan, err := p.SealFile(in, dest, stream)
	if err != nil {
		if plan.Cost > 0 {
			return fmt.Errorf("reserved %d bytes permanently; delivery failed: %w", plan.Cost, err)
		}
		return err
	}
	fmt.Fprintf(out, "format=%s sealed=%d bytes; consumed=%d bytes; entropy=unverified\n", plan.Format, plan.EnvelopeBytes, plan.Cost)
	return nil
}

func openFile(p station.Profile, in, dest string, historical bool, out io.Writer) error {
	receipt, err := p.OpenFile(in, dest, historical)
	if err != nil {
		return err
	}
	if !receipt.Checked {
		fmt.Fprintln(out, "警告：仅历史读取，未检查重复或区间重叠；不得作为新交付。")
	} else {
		fmt.Fprintf(out, "duplicate=%t\n", receipt.Duplicate)
	}
	fmt.Fprintf(out, "verified=%x\n", receipt.ID)
	return nil
}
