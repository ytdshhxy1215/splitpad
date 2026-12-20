package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/ytdshhxy1215/splitpad/internal/entropy"
	"github.com/ytdshhxy1215/splitpad/internal/station"
)

func hardwareCommand(cmd string) bool {
	return cmd == "entropy" || cmd == "benchmark" || cmd == "generate"
}

func hardware(args []string, w io.Writer) error {
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(w)
	var n int64
	var dir, record, evidence string
	switch args[0] {
	case "benchmark":
		f.Int64Var(&n, "bytes", 4<<20, "discard-only sample size, multiple of 8, 4096..1073741824")
	case "generate":
		f.Int64Var(&n, "bytes", 0, "required: multiple of 512, maximum 1 TiB")
		f.StringVar(&dir, "out", "", "new private bundle directory")
		f.StringVar(&record, "review", "", "local operator review JSON")
		f.StringVar(&evidence, "assessment", "", "local independent assessment referenced in review")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("expected named options only")
	}
	d := entropy.Probe()
	if args[0] == "entropy" {
		fmt.Fprintf(w, "vendor=%q\ncpuid=%08x\nrdseed=%t\nhypervisor=%t\ndiagnostic=%t\n", d.Vendor, d.Signature, d.RDSEED, d.Hypervisor, d.Supported())
		switch {
		case !d.Supported() || d.Signature == 0:
			fmt.Fprintln(w, "generation=blocked (unsupported CPU or platform)")
		case d.Hypervisor:
			fmt.Fprintln(w, "generation=blocked (hypervisor reported; diagnostic only)")
		default:
			fmt.Fprintln(w, "generation=requires-local-review-and-assessment")
		}
		fmt.Fprintln(w, "entropy=unverified; CPUID 仅表示设备报告的能力，不是物理熵认证。")
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if args[0] == "benchmark" {
		s, err := station.Benchmark(ctx, n)
		if err != nil {
			return err
		}
		fmt.Fprintln(w, "mode=discard-only; 不写样本，吞吐量不代表熵质量。")
		printRate(w, s)
		return nil
	}
	if dir == "" || record == "" || evidence == "" || n == 0 {
		return errors.New("generate requires -bytes N -out NEW_DIR -review FILE -assessment FILE")
	}
	s, err := station.Generate(ctx, dir, n, record, evidence)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "bundle=complete; 整个目录均为机密。仅记录本地审核声明，软件不认证熵质量。")
	printRate(w, s)
	return nil
}

func printRate(w io.Writer, s station.SampleStats) {
	secs := max(s.Elapsed, time.Nanosecond).Seconds()
	rate := float64(s.Bytes) / (1 << 20) / secs
	fmt.Fprintf(w, "bytes=%d retries=%d elapsed_seconds=%.4f MiB_per_second=%.3f estimated_1GiB_seconds=%.1f\n", s.Bytes, s.Retries, secs, rate, 1024/rate)
}

func volumeNumber(s string) (uint32, error) {
	id, err := strconv.ParseUint(s, 10, 32)
	if err != nil || strconv.FormatUint(id, 10) != s {
		return 0, errors.New("volume must be canonical decimal in 0..4294967295")
	}
	return uint32(id), nil
}

func listVolumes(p station.Profile, w io.Writer) error {
	ids, err := p.VolumeIDs()
	if err != nil {
		return err
	}
	for _, id := range ids {
		p.Volume = id
		provenance, err := p.Provenance()
		if err != nil {
			fmt.Fprintf(w, "volume=%d record=unavailable\n", id)
			continue
		}
		fmt.Fprintf(w, "volume=%d source=%s\n", id, provenance)
	}
	fmt.Fprintln(w, "仅列本地卷（含未配对卷），不表示发送可用；用 status -volume N 检查。")
	return nil
}

// Never let flag's last-occurrence-wins convention select a different writer
// or burn a different volume on an irreversible command.
func singleString(f *flag.FlagSet, dst *string, name, description string) {
	seen := false
	f.Func(name, description, func(value string) error {
		if seen {
			return fmt.Errorf("-%s specified twice", name)
		}
		seen = true
		*dst = value
		return nil
	})
}
