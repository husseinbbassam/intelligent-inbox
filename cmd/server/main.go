package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/husseinbbassam/intelligent-inbox/internal/api"
	"github.com/husseinbbassam/intelligent-inbox/internal/infrastructure"
	"github.com/husseinbbassam/intelligent-inbox/internal/repository"
	"github.com/husseinbbassam/intelligent-inbox/internal/usecase"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

// run wires the application together and serves until ctx is cancelled.
func run(ctx context.Context) error {
	dsn := os.Getenv("POSTGRES_DSN")
	if dsn == "" {
		return errors.New("environment variable POSTGRES_DSN is not set")
	}
	port := getEnv("PORT", "8080")
	ollamaURL := getEnv("OLLAMA_URL", "http://127.0.0.1:11434")
	ollamaModel := getEnv("OLLAMA_MODEL", "llama3.2")

	db, err := repository.NewDB(dsn)
	if err != nil {
		return fmt.Errorf("database init failed: %w", err)
	}

	recordsRepo := repository.NewIngestedRecordRepository(db)
	feedbackRepo := repository.NewHumanFeedbackRepository(db)
	judge := infrastructure.NewOllamaJudge(ollamaURL, ollamaModel)

	aiJudgeUC := usecase.NewAIJudgeUseCase(recordsRepo, feedbackRepo, judge)
	router := api.NewRouter(api.NewHandler(
		usecase.NewIngestionUseCase(recordsRepo),
		usecase.NewFeedbackUseCase(recordsRepo, feedbackRepo),
		recordsRepo,
	))

	// The worker also stops when the server fails, not only on a signal.
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		aiJudgeUC.StartWorker(workerCtx)
	}()
	defer func() {
		stopWorker()
		<-workerDone
	}()

	serverErr := make(chan error, 1)
	go func() { serverErr <- router.Start(":" + port) }()

	select {
	case err := <-serverErr:
		return fmt.Errorf("server stopped: %w", err)
	case <-ctx.Done():
	}

	log.Println("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := router.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
