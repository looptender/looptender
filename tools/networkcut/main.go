package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/looptender/looptender/tools/networkcut/cut"
	"github.com/looptender/looptender/tools/networkcut/evidence"
)

const usage = `usage:
  networkcut allow                 mark this virtual machine as disposable (sudo)
  networkcut cut --minutes N       cut this machine's network for N minutes, 1 to 120 (sudo)
  networkcut stop                  restore the network now (sudo)
  networkcut status                show whether a cut is active (sudo)
  networkcut snapshot --step before|during|after --config FILE --looptender FILE --out FILE
  networkcut judge --leg idle|failed-turn|pause|stop --snapshots FILE --runs FILE --report FILE
                   [--cuts FILE] [--lanes N] [--retry-lanes]`

func main() {
	os.Exit(run(cut.Cutter{System: cut.Host(), Paths: cut.DefaultPaths}, os.Args[1:], os.Stdout, os.Stderr))
}

func run(c cut.Cutter, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, usage) }
	var err error
	pass := true
	switch args[0] {
	case "allow":
		if err = parse(fs, args[1:]); err == nil {
			if err = c.Allow(); err == nil {
				fmt.Fprintln(stdout, "This virtual machine is marked as disposable. Its network can now be cut.")
			}
		}
	case "cut":
		minutes := fs.String("minutes", "", "")
		var limit time.Duration
		if err = parse(fs, args[1:]); err == nil {
			if limit, err = cut.ParseLimit(*minutes); err == nil {
				var st cut.State
				if st, err = c.Cut(limit); err == nil {
					fmt.Fprintf(stdout, "The network is cut. It comes back by itself at %s, or now with `networkcut stop`.\n", st.Until.Format(time.RFC3339))
				}
			}
		}
	case "stop":
		if err = parse(fs, args[1:]); err == nil {
			if err = c.Stop(); err == nil {
				fmt.Fprintln(stdout, "No cut is active.")
			}
		}
	case "status":
		if err = parse(fs, args[1:]); err == nil {
			var st cut.State
			var active bool
			if st, active, err = c.Status(); err == nil && active {
				fmt.Fprintf(stdout, "A cut is active until %s.\n", st.Until.Format(time.RFC3339))
			} else if err == nil {
				fmt.Fprintln(stdout, "No cut is active.")
			}
		}
	case "watch":
		if err = parse(fs, args[1:]); err == nil {
			err = c.Watch()
		}
	case "snapshot":
		err = snapshot(fs, args[1:], stdout)
	case "judge":
		pass, err = judge(fs, args[1:], c.Paths.Log, stdout)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "networkcut:", err)
		return 2
	}
	if !pass {
		return 1
	}
	return 0
}

func parse(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("unexpected argument " + fs.Arg(0))
	}
	return nil
}

func snapshot(fs *flag.FlagSet, args []string, stdout io.Writer) error {
	step := fs.String("step", "", "")
	config := fs.String("config", "", "")
	binary := fs.String("looptender", "", "")
	out := fs.String("out", "", "")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *config == "" || *binary == "" || *out == "" {
		return errors.New("snapshot needs --config, --looptender and --out")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	raw, err := exec.CommandContext(ctx, *binary, "status", "-c", *config, "--json").Output()
	if err != nil {
		return fmt.Errorf("looptender status: %w", err)
	}
	s, err := evidence.ReadStatus(*step, raw, time.Now())
	if err != nil {
		return err
	}
	line, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	fmt.Fprintln(stdout, string(line))
	return nil
}

func judge(fs *flag.FlagSet, args []string, log string, stdout io.Writer) (bool, error) {
	var leg evidence.Leg
	fs.StringVar(&leg.Name, "leg", "", "")
	fs.IntVar(&leg.Lanes, "lanes", 0, "")
	fs.BoolVar(&leg.RetryLanes, "retry-lanes", false, "")
	snapshots := fs.String("snapshots", "", "")
	runs := fs.String("runs", "", "")
	cuts := fs.String("cuts", log, "")
	report := fs.String("report", "", "")
	if err := parse(fs, args); err != nil {
		return false, err
	}
	if *report == "" {
		return false, errors.New("judge needs --report")
	}
	taken, err := read(*snapshots, evidence.ReadSnapshots)
	if err != nil {
		return false, fmt.Errorf("--snapshots: %w", err)
	}
	checks, err := read(*runs, evidence.ReadChecks)
	if err != nil {
		return false, fmt.Errorf("--runs: %w", err)
	}
	made, err := read(*cuts, evidence.ReadCuts)
	if err != nil {
		return false, fmt.Errorf("--cuts: %w", err)
	}
	r, err := evidence.Judge(leg, made, checks, taken)
	if err != nil {
		return false, err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(*report, append(b, '\n'), 0o600); err != nil {
		return false, err
	}
	fmt.Fprint(stdout, r.Text())
	return r.Pass, nil
}

func read[T any](path string, parse func([]byte) (T, error)) (T, error) {
	var none T
	raw, err := os.ReadFile(path)
	if err != nil {
		return none, err
	}
	return parse(raw)
}
