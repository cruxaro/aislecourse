package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/orivstelq/aislecourse"
)

//go:embed web warehouse.json
var assets embed.FS

const usage = `Usage:
  aislecourse serve [-listen 127.0.0.1:8040]
  aislecourse plan  [-timeout 3s] [-states 150000] [-nodes 1200] SCENARIO
  aislecourse version

Use - for stdin or @sample for the built-in warehouse scenario.`

func main() {
	code, err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "aislecourse:", err)
	}
	os.Exit(code)
}

func run(args []string, in io.Reader, out, stderr io.Writer) (int, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, usage)
		return outputStatus(0, err)
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		_, err := fmt.Fprintln(out, "aislecourse 0.1.0")
		return outputStatus(0, err)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	switch args[0] {
	case "serve":
		address := fs.String("listen", "127.0.0.1:8040", "literal loopback IP and port")
		if err := fs.Parse(args[1:]); err != nil {
			return flagStatus(err)
		}
		if fs.NArg() != 0 {
			return 2, errors.New("serve takes no positional arguments")
		}
		return outputStatus(0, serve(*address, out))
	case "plan":
		timeout := fs.Duration("timeout", 3*time.Second, "maximum planning time")
		var options aislecourse.Options
		fs.IntVar(&options.MaxLowStates, "states", 150_000, "low-level state budget")
		fs.IntVar(&options.MaxCBSNodes, "nodes", 1200, "CBS expansion budget")
		if err := fs.Parse(args[1:]); err != nil {
			return flagStatus(err)
		}
		if fs.NArg() != 1 || *timeout <= 0 || *timeout > time.Minute {
			return 2, errors.New("plan needs one scenario and a positive timeout up to one minute")
		}
		scenario, err := inputScenario(fs.Arg(0), in)
		if err != nil {
			return 2, err
		}
		interrupts, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		ctx, cancel := context.WithTimeout(interrupts, *timeout)
		defer cancel()
		result, err := aislecourse.Plan(ctx, scenario, options)
		if err != nil {
			return 2, err
		}
		code := 0
		switch result.Status {
		case aislecourse.Infeasible, aislecourse.AssignmentFailed, aislecourse.HorizonExhausted:
			code = 1
		case aislecourse.BudgetExhausted, aislecourse.Canceled:
			code = 3
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return outputStatus(code, enc.Encode(result))
	default:
		return 2, errors.New("expected serve, plan, or version")
	}
}

func inputScenario(name string, in io.Reader) (aislecourse.Scenario, error) {
	if name == "-" {
		return aislecourse.Decode(in)
	}
	if name == "@sample" {
		f, err := assets.Open("warehouse.json")
		if err != nil {
			return aislecourse.Scenario{}, err
		}
		defer f.Close()
		return aislecourse.Decode(f)
	}
	info, err := os.Stat(name)
	if err != nil {
		return aislecourse.Scenario{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > aislecourse.MaxScenarioBytes {
		return aislecourse.Scenario{}, errors.New("use a regular scenario file at most 96 KiB or standard input")
	}
	f, err := os.Open(name)
	if err != nil {
		return aislecourse.Scenario{}, err
	}
	defer f.Close()
	return aislecourse.Decode(f)
}

func flagStatus(err error) (int, error) {
	if errors.Is(err, flag.ErrHelp) {
		return 0, nil
	}
	return 2, err
}

func outputStatus(code int, err error) (int, error) {
	if err != nil {
		return 2, err
	}
	return code, nil
}
