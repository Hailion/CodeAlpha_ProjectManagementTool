package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	"github.com/hailion/codealpha-project-management-tool/internal/auth"
	"github.com/hailion/codealpha-project-management-tool/internal/config"
	"github.com/hailion/codealpha-project-management-tool/internal/database"
	"github.com/hailion/codealpha-project-management-tool/internal/email"
	"github.com/hailion/codealpha-project-management-tool/internal/users"
	"github.com/hailion/codealpha-project-management-tool/internal/verification"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load environment: %w", err)
	}

	appConfig, err := config.LoadAppConfig(
		os.Getenv("APP_ENV"),
		os.Getenv("APP_BASE_URL"),
		os.Getenv("RATE_LIMIT_SECRET"),
		os.Getenv("OUTBOX_ENCRYPTION_KEY"),
	)
	if err != nil {
		return fmt.Errorf("application configuration: %w", err)
	}

	if appConfig.Environment == "production" {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 5*time.Second)
	db, err := database.Connect(startupCtx)
	cancelStartup()
	if err != nil {
		return fmt.Errorf("database initialization failed: %w", err)
	}
	defer db.Close()

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())

	userRepository := users.NewRepository(db)
	userService := users.NewService(userRepository)

	verificationRepository := verification.NewRepository(db)
	verificationService := verification.NewService(
		verificationRepository,
		appConfig.OutboxEncryptionKey,
	)

	emailSender, err := email.NewResendSender(
		os.Getenv("RESEND_API_KEY"),
		os.Getenv("RESEND_FROM_EMAIL"),
	)
	if err != nil {
		return fmt.Errorf("initialize email sender: %w", err)
	}

	outboxWorker, err := email.NewOutboxWorker(
		db,
		emailSender,
		appConfig.OutboxEncryptionKey,
	)
	if err != nil {
		return fmt.Errorf("initialize email outbox worker: %w", err)
	}

	workerCtx, cancelWorker := context.WithCancel(context.Background())
	workerDone := make(chan struct{})

	go func() {
		defer close(workerDone)
		outboxWorker.Run(workerCtx)
	}()

	defer func() {
		cancelWorker()
		<-workerDone
	}()

	registrationService := auth.NewRegistrationService(
		db,
		userService,
		userRepository,
		verificationService,
		appConfig.BaseURL,
	)

	authHandler := auth.NewHandler(
		registrationService,
		verificationService,
		appConfig.BaseURL,
		appConfig.RateLimitSecret,
	)

	router.POST("/api/v1/auth/register", authHandler.Register)
	router.POST(
		"/api/v1/auth/resend-verification",
		authHandler.ResendVerification,
	)
	router.GET("/api/v1/auth/verify-email", authHandler.VerifyEmailPage)
	router.POST("/api/v1/auth/verify-email", authHandler.ConfirmEmail)

	router.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":  "healthy",
			"service": "project-management-api",
		})
	})

	router.GET("/ready", func(c *gin.Context) {
		if err := db.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status":   "not ready",
				"database": "disconnected",
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"status":   "ready",
			"database": "connected",
		})
	})

	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	serverErrors := make(chan error, 1)

	go func() {
		log.Printf("API server listening on port %s", port)
		serverErrors <- server.ListenAndServe()
	}()

	shutdownCtx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server failed: %w", err)
		}
		return nil

	case <-shutdownCtx.Done():
		log.Println("shutdown signal received")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(ctx); err != nil {
		_ = server.Close()
		return fmt.Errorf("graceful server shutdown failed: %w", err)
	}

	return nil
}
