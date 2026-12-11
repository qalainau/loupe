package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/qalainau/loupe/internal/mcp"
)

// runInspect prints what loupe_inspect returns for one route.
func runInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	var a mcp.InspectArgs
	fs.StringVar(&a.Config, "config", "", "Path to loupe.yaml (auto-detected if omitted)")
	fs.StringVar(&a.URL, "url", "", "Base URL (instead of a config)")
	fs.StringVar(&a.Section, "section", "", `List only "fields" or "buttons"`)
	fs.IntVar(&a.Offset, "offset", 0, "With --section, the first entry to show")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: loupe inspect [--config PATH] <route>")
	}
	a.Route = fs.Arg(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	text, err := mcp.InspectText(ctx, a)
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// runOverview prints what loupe_overview returns.
func runOverview(args []string) error {
	fs := flag.NewFlagSet("overview", flag.ContinueOnError)
	var a mcp.OverviewArgs
	fs.StringVar(&a.Config, "config", "", "Path to loupe.yaml (auto-detected if omitted)")
	fs.StringVar(&a.URL, "url", "", "Base URL (instead of a config)")
	fs.IntVar(&a.Limit, "limit", 60, "Most pages to open")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: loupe overview [--config PATH] [--limit N]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	text, err := mcp.OverviewText(ctx, a)
	if err != nil {
		return err
	}
	fmt.Print(text)
	return nil
}

// reorderFlags moves the positional route to the end so that `loupe inspect /route --config x` also works.
func reorderFlags(args []string) []string {
	var flags, rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) > 1 && a[0] == '-' {
			flags = append(flags, a)
			if !containsEq(a) && i+1 < len(args) && a != "-h" && a != "--help" {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		rest = append(rest, a)
	}
	return append(flags, rest...)
}

func containsEq(s string) bool {
	for _, c := range s {
		if c == '=' {
			return true
		}
	}
	return false
}
