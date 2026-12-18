package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/towolf/fronius-exporter/internal/collector"
	"github.com/towolf/fronius-exporter/internal/config"
	"github.com/towolf/fronius-exporter/internal/modbusclient"
	"github.com/towolf/fronius-exporter/internal/solarapi"
	"github.com/towolf/fronius-exporter/internal/surplus"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	cfg, err := config.Parse(os.Args[1:], os.LookupEnv, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(2)
	}

	logger := newLogger(cfg.LogLevel, cfg.LogFormat)
	logger.Info("Starting fronius-exporter",
		"version", version,
		"commit", commit,
		"date", date,
	)
	logConfiguration(logger, cfg)

	var mc *modbusclient.Client
	if cfg.Modbus.Enabled {
		mc, err = modbusclient.New(modbusclient.Options{
			Addr:           cfg.Modbus.Addr,
			Timeout:        cfg.Modbus.Timeout,
			BaseAddress:    cfg.Modbus.BaseAddress,
			InverterUnitID: cfg.Modbus.InverterUnitID,
			MeterUnitIDs:   cfg.Modbus.MeterUnitIDs,
			Logger:         logger.With("component", "modbus"),
		})
		if err != nil {
			logger.Error("Failed to initialize Modbus client", "err", err)
			os.Exit(1)
		}
		defer func() {
			if err := mc.Close(); err != nil {
				logger.Debug("Error closing Modbus client", "err", err)
			}
		}()
	}

	var sc *solarapi.Client
	if cfg.SolarAPI.Enabled || cfg.InternalAPI.Enabled {
		sc = solarapi.New(solarapi.Options{
			BaseURL:            cfg.SolarAPI.BaseURL,
			Timeout:            cfg.SolarAPI.Timeout,
			FallbackInverterID: cfg.SolarAPI.InverterID,
			Headers:            cfg.SolarAPI.Headers,
			AuthUser:           cfg.InternalAPI.AuthUser,
			AuthPassword:       cfg.InternalAPI.AuthPassword,
			ConfigCacheTTL:     cfg.InternalAPI.ConfigCacheTTL,
			Logger:             logger.With("component", "solar_api"),
		})
	}

	invLabelID := cfg.SolarAPI.InverterID
	if cfg.Modbus.Enabled {
		invLabelID = strconv.Itoa(int(cfg.Modbus.InverterUnitID))
	}

	var surplusEval *surplus.Evaluator
	if cfg.Surplus.Path != "" {
		surplusEval = surplus.NewEvaluator(surplus.Config{
			OnWatts:        cfg.Surplus.OnWatts,
			OffWatts:       cfg.Surplus.OffWatts,
			OffImportWatts: cfg.Surplus.OffImportWatts,
			OnSoCPercent:   cfg.Surplus.OnSoCPercent,
			OffSoCPercent:  cfg.Surplus.OffSoCPercent,
			MinOn:          cfg.Surplus.MinOn,
			MinOff:         cfg.Surplus.MinOff,
			OnDelay:        cfg.Surplus.OnDelay,
			OffDelay:       cfg.Surplus.OffDelay,
			MaxAge:         cfg.Surplus.MaxAge,
		})
	}

	colOpts := collector.Options{
		EnableSolarAPI:  cfg.SolarAPI.Enabled,
		EnableInternal:  cfg.InternalAPI.Enabled,
		ScrapeTimeout:   cfg.ScrapeTimeout,
		InverterLabelID: invLabelID,
		Surplus:         surplusEval,
		Logger:          logger.With("component", "collector"),
	}
	if mc != nil {
		colOpts.Modbus = mc
	}
	if sc != nil {
		colOpts.SolarAPI = sc
	}
	col := collector.New(colOpts)

	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		collectors.NewGoCollector(),
		col,
	)
	buildInfo := prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: "fronius",
		Name:      "exporter_build_info",
		Help:      "[exporter] Build metadata for fronius-exporter.",
		ConstLabels: prometheus.Labels{
			"version": version,
			"commit":  commit,
			"date":    date,
		},
	})
	buildInfo.Set(1)
	reg.MustRegister(buildInfo)

	mux := http.NewServeMux()
	mux.Handle(cfg.MetricsPath, promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		EnableOpenMetrics: true,
	}))
	if cfg.Surplus.Path != "" {
		mux.Handle(cfg.Surplus.Path, surplus.NewHandler(col))
	}
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		surplusLink := ""
		if cfg.Surplus.Path != "" {
			surplusLink = fmt.Sprintf(` | <a href="%s">Surplus</a>`, cfg.Surplus.Path)
		}
		_, _ = fmt.Fprintf(w, `<!doctype html><html><head><title>Fronius Exporter</title></head>`+
			`<body><h1>Fronius Exporter</h1><p><a href="%s">Metrics</a>%s | <a href="/healthz">Health</a></p></body></html>`,
			cfg.MetricsPath, surplusLink)
	})

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      cfg.ScrapeTimeout + 10*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("HTTP server error", "err", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("Shutting down gracefully")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("Graceful shutdown error", "err", err)
		}
	}
}

func logConfiguration(logger *slog.Logger, cfg config.Config) {
	if cfg.LogFormat == "json" {
		type jsonSetting struct {
			Value   string `json:"value"`
			Default string `json:"default,omitempty"`
			Custom  bool   `json:"custom"`
		}
		all := make(map[string]jsonSetting)
		custom := make(map[string]jsonSetting)
		for _, s := range cfg.Settings() {
			entry := jsonSetting{Value: s.Value, Custom: s.Custom}
			if s.Custom {
				entry.Default = s.Default
				custom[s.Name] = entry
			}
			all[s.Name] = entry
		}
		logger.Info("Effective configuration", "custom", custom, "settings", all)
		return
	}
	fmt.Fprint(os.Stderr, cfg.FormatSettings())
}

func newLogger(levelStr, format string) *slog.Logger {
	var level slog.Level
	switch levelStr {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}
