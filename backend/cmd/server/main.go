package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/agent"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/config"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/httpapi"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/notify"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/scheduler"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/usage"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/web"
)

const (
	cardLinkTTL     = 7 * 24 * time.Hour
	guestsPerIPADay = 8
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	clk := clock.Real{}
	sessions := auth.NewSessions(db, clk, cfg.SessionSecret)
	posts := post.NewRepo(db, clk)
	convs := agent.NewConversations(db, clk)
	use := usage.New(db, clk, cfg.GuestDailyLimit, cfg.GlobalDailyLimit)
	llm := agent.NewOpenAI(cfg.OpenAIAPIKey, cfg.OpenAIModel)
	ag := agent.New(llm, convs, agent.NewToolExecutor(posts), posts, use, clk)

	if n, err := convs.ResetRunning(ctx); err != nil {
		return err
	} else if n > 0 {
		logger.Warn("reset conversations left running", "count", n)
	}

	var email scheduler.Notifier
	cardSecret := []byte(cfg.SessionSecret)
	cards := card.NewRenderer(cfg.ChromePath)
	defer cards.Close()
	if cfg.ResendAPIKey != "" && cfg.OwnerEmail != "" {
		email = &notify.Email{APIKey: cfg.ResendAPIKey, From: cfg.MailFrom, To: cfg.OwnerEmail, AppBaseURL: cfg.AppBaseURL,
			CardURL: func(p post.Post) string {
				if p.Card == nil || p.PublishAt == nil {
					return ""
				}
				// Derived from the scheduled time so every retry sends the same body.
				return card.SignURL(cardSecret, cfg.AppBaseURL, p.ID, p.PublishAt.Add(cardLinkTTL))
			}}
		logger.Info("owner reminders go by email")
	} else {
		logger.Warn("RESEND_API_KEY or OWNER_EMAIL not set: owner reminders are in-app only")
	}
	// Only the owner gets email; guests and unknown sessions get the in-app reminder.
	pick := func(ctx context.Context, p post.Post) scheduler.Notifier {
		if email == nil {
			return scheduler.InAppNotifier{}
		}
		role, err := sessions.Principal(ctx, p.SessionID)
		if err != nil || role != auth.Owner {
			return scheduler.InAppNotifier{}
		}
		return email
	}
	worker := scheduler.NewWorker(posts, pick, clk, logger)
	var bg sync.WaitGroup
	bg.Add(1)
	go func() {
		defer bg.Done()
		worker.Run(ctx, 5*time.Second)
	}()
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			if n, err := sessions.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
				logger.Error("delete expired sessions", "err", err)
			} else if n > 0 {
				logger.Info("deleted expired sessions", "count", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()

	mux := http.NewServeMux()
	mux.Handle("/api/", httpapi.New(httpapi.Deps{
		Sessions:      sessions,
		LoginLimiter:  auth.NewLimiter(5, time.Minute, clk),
		GuestLimiter:  auth.NewLimiter(guestsPerIPADay, 24*time.Hour, clk),
		Usage:         use,
		Posts:         posts,
		Agent:         ag,
		Convs:         convs,
		OwnerPassword: cfg.OwnerPassword,
		CookieSecure:  cfg.CookieSecure,
		Cards:         cards,
		CardSecret:    cardSecret,
		Clock:         clk,
		Log:           logger,
	}))
	mux.Handle("/", web.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ok":true}`))
	})

	srv := &http.Server{Addr: cfg.Addr, Handler: httpapi.SecurityHeaders(mux), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 4 * time.Minute}
	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	// Let an in-flight reminder record its outcome before the database closes.
	bg.Wait()
	return err
}
