package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"arcticexpress/internal/app"
	"arcticexpress/internal/config"
	"arcticexpress/internal/httpapi"
	"arcticexpress/internal/persistence"
	"arcticexpress/internal/worker"
)

func main() {
	cfg := config.Load("")

	store := persistence.New()
	svc := app.New(store)

	sched := worker.New(svc, time.Duration(cfg.WorkerIntervalS)*time.Second)
	sched.Start()
	defer sched.Stop()

	handler := httpapi.New(svc)
	srv := &http.Server{
		Addr:         cfg.HTTPAddr,
		Handler:      handler.Routes(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	go func() {
		log.Printf("arctic-express booking coordination service listening on %s", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}
