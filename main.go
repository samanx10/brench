package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"api-benchmark/internal/cli"
	"api-benchmark/internal/config"
	"api-benchmark/internal/server"
	"api-benchmark/web"
)

func main() {
	// headless subcommand: api-benchmark run --config ...
	if len(os.Args) > 1 && os.Args[1] == "run" {
		runHeadless()
		return
	}
	cfg := config.ApplyFlags(config.LoadFromEnv())
	// structured logger
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	srv := server.NewWithConfig(cfg, web.FS)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := srv.Start(cfg.Host, cfg.Port); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
	slog.Info("server stopped")
}

func runHeadless() {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	cfgPath := fs.String("config", "", "config file (json/yaml)")
	aliasF := fs.String("f", "", "alias for --config")
	outJSON := fs.String("json", "", "write JSON to file")
	outJUnit := fs.String("junit", "", "write JUnit to file")
	workers := fs.Int("workers", 0, "override workers")
	duration := fs.Int("duration", 0, "override duration")
	rps := fs.Int("rps", -1, "override rps (-1 not set)")
	urlFlag := fs.String("url", "", "override url")
	method := fs.String("method", "", "override method")
	_ = fs.Parse(os.Args[2:])
	path := *cfgPath
	if path == "" {
		path = *aliasF
	}
	cfg := config.LoadFromEnv()
	limits := cfg.Limits
	foundRPS := false
	fs.Visit(func(f *flag.Flag) { if f.Name == "rps" { foundRPS = true } })
	rpsVal := -1
	if foundRPS {
		rpsVal = *rps
	}
	testCfg, err := cli.LoadTestConfig(path, cli.RunConfig{URL: *urlFlag, Method: *method, Workers: *workers, Duration: *duration, RPS: rpsVal})
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(2)
	}
	if testCfg.URL == "" {
		fmt.Fprintln(os.Stderr, "error: --url or --config with url required; example: api-benchmark run --url https://example.com --workers 50 --duration 10")
		os.Exit(2)
	}
	// rps already handled inside LoadTestConfig via RPS != -1
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	result, err := cli.ExecuteHeadless(testCfg, limits, *outJSON, *outJUnit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "run failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("ID:%s Status:%s Duration:%.1fs Total:%d RPS:%.1f Success:%.2f%% p95:%.1fms p99:%.1fms\n", result.Test.ID, result.Test.Status, result.DurationSec, result.Metrics.TotalRequests, result.Throughput, result.SuccessRate, result.Latency.P95, result.Latency.P99)
	if result.Assertions != nil && !result.Assertions.Passed {
		fmt.Printf("Assertions FAILED: %v\n", result.Assertions.Failures)
		os.Exit(1)
	}
	if result.Assertions != nil && result.Assertions.Passed {
		fmt.Println("Assertions PASSED")
	}
}
