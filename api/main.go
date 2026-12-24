package main

import (
	"log"
	"net/http"
	"time"

	"github.com/joaop/psiencontra/api/config"
	"github.com/joaop/psiencontra/api/handler"
	"github.com/joaop/psiencontra/api/router"
)

func main() {
	if err := config.Init(); err != nil {
		log.Fatalf("Failed to initialize config: %v", err)
	}

	handler.Init()

	port := config.GetEnv("PORT", "8080")
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           router.New(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Submitting answers can wait 60s for each of the two AI providers.
		WriteTimeout: 150 * time.Second,
		IdleTimeout:  2 * time.Minute,
	}

	config.Log.Info.Printf("Server starting on port %s", port)
	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
