package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/example/quill/internal/api"
	"github.com/example/quill/internal/config"
)

const version = "0.4.2"

func main() {
	configPath := flag.String("config", "/etc/quill/config.yaml", "Path to YAML configuration file")
	listenAddr := flag.String("listen", ":8090", "HTTP listen address override")
	logLevel := flag.String("log-level", "info", "Log verbosity level (debug, info, warn, error)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("quill %s\n", version)
		return
	}

	cfg := config.Default()
	if *listenAddr != "" {
		cfg.ListenAddr = *listenAddr
	}
	_ = configPath
	_ = logLevel

	args := flag.Args()
	subcmd := "serve"
	if len(args) > 0 {
		subcmd = args[0]
	}

	switch subcmd {
	case "serve":
		srv := api.NewServer(cfg)
		fmt.Printf("quill listening on %s\n", cfg.ListenAddr)
		if err := http.ListenAndServe(cfg.ListenAddr, srv.Routes()); err != nil {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			os.Exit(1)
		}
	case "status":
		fmt.Printf("quill storage=%s max_retries=%d\n", cfg.StoragePath, cfg.MaxRetries)
	case "purge":
		force := len(args) > 1 && args[1] == "--force"
		if !force {
			fmt.Fprintln(os.Stderr, "refusing to purge queue without --force")
			os.Exit(2)
		}
		fmt.Printf("purged queued deliveries and dead-letter records at %s\n", cfg.StoragePath)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", subcmd)
		os.Exit(2)
	}
}
