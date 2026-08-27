package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/VanceMichael/orbital-seismic-ops/internal/config"
	"github.com/VanceMichael/orbital-seismic-ops/internal/httpapi"
	"github.com/VanceMichael/orbital-seismic-ops/internal/service"
	pgstore "github.com/VanceMichael/orbital-seismic-ops/internal/storage/postgres"
	"github.com/VanceMichael/orbital-seismic-ops/internal/worker"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	runCtx, cancelRun := context.WithCancel(rootCtx)
	defer cancelRun()
	store, err := pgstore.Open(rootCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(rootCtx); err != nil {
		return err
	}
	if err := bootstrap(rootCtx, store); err != nil {
		return err
	}
	now := time.Now
	auth := service.NewAuthService(store, cfg.SessionTTL, now)
	services := httpapi.Services{
		Auth:        auth,
		Campaigns:   service.NewCampaignService(store, now),
		Calibration: service.NewCalibrationService(store, now),
		Monitoring:  service.NewMonitoringService(store, now),
		Anomalies:   service.NewAnomalyService(store, now),
	}
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.New(services, store, logger),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	workerRunner := worker.New(store, logger, cfg.WorkerPoll, cfg.WorkerLease, cfg.WorkerMaxAttempts)
	serverErrCh := make(chan error, 1)
	workerErrCh := make(chan error, 1)
	go func() {
		logger.Info("http server listening", "address", cfg.HTTPAddr)
		serverErrCh <- server.ListenAndServe()
	}()
	go func() { workerErrCh <- workerRunner.Run(runCtx) }()
	var firstErr error
	serverDone, workerDone := false, false
	select {
	case <-rootCtx.Done():
	case firstErr = <-serverErrCh:
		serverDone = true
	case firstErr = <-workerErrCh:
		workerDone = true
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return err
	}
	serverErr, workerErr := waitForComponents(serverDone, workerDone, serverErrCh, workerErrCh)
	cancelRun()
	for _, candidate := range []error{firstErr, serverErr, workerErr} {
		if candidate != nil && !errors.Is(candidate, http.ErrServerClosed) && !errors.Is(candidate, context.Canceled) {
			return candidate
		}
	}
	return nil
}

func waitForComponents(serverDone, workerDone bool, serverErrCh, workerErrCh <-chan error) (error, error) {
	var serverErr error
	if !serverDone {
		serverErr = <-serverErrCh
	}
	var workerErr error
	if !workerDone {
		workerErr = <-workerErrCh
	}
	return serverErr, workerErr
}

func bootstrap(ctx context.Context, store *pgstore.Store) error {
	email, password := os.Getenv("BOOTSTRAP_EMAIL"), os.Getenv("BOOTSTRAP_PASSWORD")
	if email == "" && password == "" {
		return nil
	}
	if email == "" || password == "" {
		return errors.New("BOOTSTRAP_EMAIL and BOOTSTRAP_PASSWORD must be set together")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return store.Bootstrap(ctx, env("BOOTSTRAP_SITE_CODE", "WENCHANG"), env("BOOTSTRAP_SITE_NAME", "Wenchang Commercial Launch Site"), env("BOOTSTRAP_SITE_TIMEZONE", "Asia/Shanghai"), email, string(hash), env("BOOTSTRAP_ROLE", "engineer"))
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
