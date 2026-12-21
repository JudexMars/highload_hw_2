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

	"github.com/JudexMars/highload_hw_2/handlers"
	"github.com/JudexMars/highload_hw_2/services"
	"github.com/JudexMars/highload_hw_2/utils"
	"github.com/prometheus/client_golang/prometheus"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	initCtx, cancelInit := context.WithTimeout(ctx, 15*time.Second)
	mailbox, err := services.NewMailbox(initCtx, os.Getenv("MINIO_ENDPOINT"), os.Getenv("MINIO_ROOT_USER"), os.Getenv("MINIO_ROOT_PASSWORD"))
	cancelInit()
	if err != nil {
		return fmt.Errorf("connect to MinIO: %w", err)
	}
	registry := prometheus.NewRegistry()
	queue := services.StartNotificationQueue(mailbox.Send, registry)
	defer func() {
		drain, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := queue.Close(drain); err != nil {
			log.Printf("notification drain: %v", err)
		}
	}()
	server := &http.Server{
		Addr:              ":8080",
		Handler:           handlers.NewRouter(services.NewUserService(queue), mailbox, registry),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	switch scope := os.Getenv("LIMIT_SCOPE"); scope {
	case "connection":
		server.ConnContext = utils.ConnectionLimit
	case "global", "":
	default:
		return fmt.Errorf("invalid LIMIT_SCOPE %q", scope)
	}
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
	case err := <-serverErr:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}

	return nil
}
