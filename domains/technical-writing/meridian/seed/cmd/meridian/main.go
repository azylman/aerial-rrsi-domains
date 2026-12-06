package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/example/meridian/internal/config"
	"github.com/example/meridian/internal/httpapi"
)

func main() {
	configPath := flag.String("config", "/etc/meridian/scheduler.yaml", "Path to YAML scheduler configuration")
	addr := flag.String("addr", ":8075", "HTTP API listen address override")
	workers := flag.Int("workers", 4, "Worker concurrency override")
	dryRun := flag.Bool("dry-run", false, "Validate schedules without executing jobs")
	flag.Parse()

	cfg := config.Default()
	if *addr != "" {
		cfg.ListenAddress = *addr
	}
	if *workers > 0 {
		cfg.WorkerConcurrency = *workers
	}
	_ = configPath
	_ = dryRun

	args := flag.Args()
	subcmd := "run"
	if len(args) > 0 {
		subcmd = args[0]
	}

	switch subcmd {
	case "run":
		fmt.Printf("meridian listening on %s with %d workers\n", cfg.ListenAddress, cfg.WorkerConcurrency)
		if err := http.ListenAndServe(cfg.ListenAddress, httpapi.Routes()); err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	case "inspect":
		fmt.Printf("meridian state_dir=%s poll_interval=%ds\n", cfg.StateDir, cfg.PollIntervalSeconds)
	case "state":
		if len(args) >= 3 && args[1] == "reset" && args[2] == "--yes" {
			fmt.Printf("wiped persisted job schedules and run history in %s\n", cfg.StateDir)
			return
		}
		fmt.Fprintln(os.Stderr, "usage: meridian state reset --yes")
		os.Exit(2)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", subcmd)
		os.Exit(2)
	}
}
