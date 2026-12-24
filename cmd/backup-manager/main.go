// Command backup-manager is the Go server of Backup Manager Pro. It serves the UI and the API in
// docs/API.md (see docs/PLAN-GO-TAILWIND.md).
package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // schedules follow TZ even in a minimal image

	"github.com/boystyle2010/backup-manager/internal/auth"
	"github.com/boystyle2010/backup-manager/internal/config"
	"github.com/boystyle2010/backup-manager/internal/docker"
	"github.com/boystyle2010/backup-manager/internal/engine"
	"github.com/boystyle2010/backup-manager/internal/history"
	"github.com/boystyle2010/backup-manager/internal/httpapi"
	"github.com/boystyle2010/backup-manager/internal/schedule"
	"github.com/boystyle2010/backup-manager/internal/settings"
	"github.com/boystyle2010/backup-manager/web"
)

func main() {
	cfg := config.FromEnv()
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" { // Docker HEALTHCHECK (the image has no curl)
		os.Exit(healthcheck(cfg.Addr))
	}
	if err := privateDirs(cfg); err != nil {
		log.Fatalf("BACKUP_ROOT: %v", err)
	}

	a, err := auth.New(auth.Options{DataDir: cfg.BackupRoot, AdminUser: cfg.AdminUser, AdminPass: cfg.AdminPass,
		Disabled: cfg.AuthDisabled, TrustedProxies: cfg.TrustedProxy, ProxyHeader: cfg.ProxyHeader, LockSeconds: cfg.LockSeconds})
	if err != nil {
		log.Fatalf("auth: %v", err)
	}
	st := settings.NewStore(cfg.BackupRoot)
	hist := history.New(filepath.Join(cfg.BackupRoot, "history.json"))
	eng, err := engine.New(cfg, st, hist, docker.New(cfg.DockerHost))
	if err != nil {
		log.Fatalf("engine: %v", err)
	}
	// A damaged settings file, or a damaged .auth.json when that file is the account
	// (not while ADMIN_PASS / AUTH_DISABLED is set), must not start cron or retention.
	// The process stays up so /api/health is 200 and the 503 page can name the file.
	if a.Damaged() || st.Damaged() {
		log.Print("config damaged: scheduler and retention are not started")
	} else {
		eng.Sched = schedule.New()
		eng.ReloadScheduler()
		go eng.ScheduleRetention()
	}

	var webFS fs.FS = web.FS
	if cfg.WebRoot != "" {
		webFS = os.DirFS(cfg.WebRoot)
	}
	srv := &http.Server{
		Addr: cfg.Addr, Handler: httpapi.New(cfg, a, eng, webFS),
		ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second,
	}
	go func() {
		log.Printf("Backup Manager %s listening on %s", cfg.Version, cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	// docker stop / image update: no new tasks, cancel the running one and let it clean up (restart
	// the app it stopped, remove temp files) before exiting. docker-compose.yml gives 30 s.
	if eng.Sched != nil {
		eng.Sched.Stop()
	}
	if !eng.Tasks.Shutdown(25 * time.Second) {
		log.Print("shutdown: the running task did not finish its cleanup in time")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// privateDirs creates the folders that hold secrets as 0700. apps/ belongs to this app alone, so an
// older 0755 one is tightened too: files that rclone pulls from the Cloud are 0644. BACKUP_ROOT and the
// rclone folder keep their mode when they exist, the user may share them (the secrets in them are 0600).
func privateDirs(cfg config.Config) error {
	if err := os.MkdirAll(cfg.AppsDir(), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(cfg.AppsDir(), 0o700); err != nil {
		log.Printf("cannot make %s private: %v", cfg.AppsDir(), err) // e.g. a network share
	}
	_ = os.MkdirAll(filepath.Dir(cfg.RcloneConfig), 0o700)
	return nil
}

// healthcheck asks the running server for /api/health: 0 = healthy.
func healthcheck(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	c := &http.Client{Timeout: 5 * time.Second}
	r, err := c.Get("http://127.0.0.1:" + port + "/api/health")
	if err != nil {
		return 1
	}
	r.Body.Close()
	if r.StatusCode != 200 {
		return 1
	}
	return 0
}
