package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kitevi/rfs/internal/rfs"
	"github.com/kitevi/rfs/internal/sources"
	"github.com/kitevi/rfs/internal/sources/youtube"
)

func shouldEnableSelfUpdate(buildVersion string, flagEnabled bool) bool {
	return flagEnabled && buildVersion != "dev"
}

type pollSchedule struct {
	interval time.Duration
	sources  []rfs.Source
}

func buildPollSchedules(sources []rfs.Source, defaultInterval time.Duration) []pollSchedule {
	schedules := make([]pollSchedule, 0)
	byInterval := make(map[time.Duration]int)
	for _, source := range sources {
		interval := source.Interval
		if interval <= 0 {
			interval = defaultInterval
		}
		index, exists := byInterval[interval]
		if !exists {
			index = len(schedules)
			byInterval[interval] = index
			schedules = append(schedules, pollSchedule{interval: interval})
		}
		schedules[index].sources = append(schedules[index].sources, source)
	}
	return schedules
}

func pollCycleDetails(sources []rfs.Source) string {
	sourceDetail := fmt.Sprintf("%d source polls", len(sources))
	if len(sources) == 1 {
		sourceDetail = fmt.Sprintf("source poll %s", sources[0].ID)
	}
	return sourceDetail
}

func logNextPollCycle(started time.Time, interval time.Duration, sources []rfs.Source) {
	next := started.Add(interval)
	remaining := max(time.Until(next).Round(time.Second), 0)
	log.Printf("next poll cycle in %s at %s (%s)", remaining, next.Format("15:04:05"), pollCycleDetails(sources))
}

// Connection timeouts bound how long one client may hold a socket while
// sending nothing useful. The listener is reachable on every interface, so
// without them a handful of slow or silent clients can pin every goroutine and
// file descriptor the process has and take all feeds down with it.
const (
	defaultReadHeaderTimeout = 10 * time.Second
	defaultReadTimeout       = 60 * time.Second
	defaultWriteTimeout      = 60 * time.Second
	defaultIdleTimeout       = 120 * time.Second
)

// newHTTPServer builds the feed server with bounded connection lifetimes.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}
}

func main() {
	addr := flag.String("addr", ":14298", "HTTP listen address")
	interval := flag.Duration("interval", time.Hour, "default source polling interval")
	domainSpacing := flag.Duration("domain-spacing", 10*time.Second, "minimum spacing between requests to the same domain")
	dbPath := flag.String("db", "", "SQLite database path; defaults to the OS user cache dir, or use :memory:")
	showVersion := flag.Bool("version", false, "print build version and exit")
	selfUpdate := flag.Bool("self-update", true, "enable self-update checks for non-dev builds")
	selfUpdateInterval := flag.Duration("self-update-interval", 10*time.Minute, "how often to check for a self-update")
	selfUpdateTimeout := flag.Duration("self-update-timeout", 30*time.Second, "maximum duration of one self-update check")
	ytDlp := flag.Bool("yt-dlp", true, "enable managed yt-dlp provisioning and YouTube downloads")
	ytDlpPath := flag.String("yt-dlp-path", "", "path to an existing yt-dlp binary; empty uses a managed download")
	ytDlpInterval := flag.Duration("yt-dlp-interval", 12*time.Hour, "how often to check for a yt-dlp update")
	flag.Parse()
	if *showVersion {
		fmt.Println(buildInfo.String())
		return
	}
	if *interval <= 0 {
		log.Fatalf("interval must be positive, got %s", *interval)
	}
	if *domainSpacing < 0 {
		log.Fatalf("domain-spacing must not be negative, got %s", *domainSpacing)
	}
	if *selfUpdateInterval <= 0 {
		log.Fatalf("self-update-interval must be positive, got %s", *selfUpdateInterval)
	}
	if *selfUpdateTimeout <= 0 {
		log.Fatalf("self-update-timeout must be positive, got %s", *selfUpdateTimeout)
	}
	if *ytDlpInterval <= 0 {
		log.Fatalf("yt-dlp-interval must be positive, got %s", *ytDlpInterval)
	}

	log.Print(buildInfo.String())

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := openStore(*dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer store.Close()

	var ytRunner *rfs.YTDlpRunner
	if *ytDlp {

		ytRunner = &rfs.YTDlpRunner{Path: *ytDlpPath}

		if *ytDlpPath != "" {
			log.Printf("yt-dlp enabled: using %s (managed updates disabled)", *ytDlpPath)
		} else {
			log.Printf("yt-dlp enabled: managed download, checking for updates every %s", *ytDlpInterval)
		}
	} else {
		log.Printf("yt-dlp disabled: -yt-dlp=false")
	}
	var ytDownloader *youtube.Downloader
	if ytRunner != nil {

		ytDownloader = youtube.NewDownloader(ytRunner)
	}
	var ytDownloaderIface rfs.AnnouncementDownloader
	if ytDownloader != nil {

		ytDownloaderIface = ytDownloader
	}
	registeredSources := sources.AllWithDownloader(ytDownloaderIface)
	if err := rfs.ValidateSources(registeredSources); err != nil {
		log.Fatalf("sources: %v", err)
	}
	registeredIDs := make([]string, 0, len(registeredSources))
	for _, source := range registeredSources {
		registeredIDs = append(registeredIDs, source.ID)
	}
	if pruned, err := store.PruneUnregistered(context.Background(), registeredIDs); err != nil {
		log.Printf("rfs: prune unregistered sources: %v", err)
	} else if pruned > 0 {
		log.Printf("rfs: pruned %d stored rows of unregistered sources", pruned)
	}
	pollSchedules := buildPollSchedules(registeredSources, *interval)
	gate := rfs.NewDomainGate(nil, rfs.DomainGateConfig{
		MinSpacing:     *domainSpacing,
		InitialBackoff: time.Minute,
		MaxBackoff:     time.Hour,
	})
	poller := rfs.Poller{
		Fetcher:        rfs.NewHTTPFetcher(nil),
		Store:          store,
		SecondaryFetch: gateGuard(gate),
	}

	// Self-update (ADR 0004) is independent of source polling: a deployed build
	// checks immediately and then on its own cadence with a short deadline. A
	// "dev" local build always skips self-update — there is no point swapping a
	// `go run` temp binary, and it lets local development run without hitting
	// the GitHub API. Use -self-update=false to disable it for a release-like
	// local build.
	var updateMonitor *rfs.UpdateMonitor
	if shouldEnableSelfUpdate(version, *selfUpdate) {
		updateMonitor, err = rfs.NewUpdateMonitor(version, rfs.UpdateMonitorConfig{
			CheckInterval: *selfUpdateInterval,
			CheckTimeout:  *selfUpdateTimeout,
		})
		if err != nil {
			log.Printf("self-update disabled: %v", err)
		} else {
			log.Printf("self-update enabled: current version %s; checking every %s with a %s timeout", version, *selfUpdateInterval, *selfUpdateTimeout)
		}
	} else if version == "dev" {
		log.Printf("self-update disabled: dev build")
	} else {
		log.Printf("self-update disabled: -self-update=false")
	}

	log.Printf("serving feeds on %s", *addr)
	logFeeds(*addr, registeredSources)
	for _, schedule := range pollSchedules {
		log.Printf("poll schedule: first cycle starts immediately, then every %s (%s)", schedule.interval, pollCycleDetails(schedule.sources))
	}

	var pollLoops sync.WaitGroup
	for _, schedule := range pollSchedules {
		pollLoops.Go(func() {
			loop := rfs.Loop{
				Poll: func(ctx context.Context) {
					started := time.Now()
					pollAll(ctx, schedule.sources, poller, gate)
					logNextPollCycle(started, schedule.interval, schedule.sources)
				},
				Interval: schedule.interval,
			}
			loop.Run(ctx)
		})
	}
	pollsDone := make(chan struct{})
	go func() {
		pollLoops.Wait()
		close(pollsDone)
	}()

	server := newHTTPServer(*addr, rfs.NewHTTPHandler(store, registeredSources, buildInfo))
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("shutdown server: %v", err)
		}
	}()

	// Signals cancel ctx directly. An applied self-update enters the same path
	// through transition.RequestReexec. Wait joins both completion signals before
	// main performs the explicit re-exec effect below.
	transition := newProcessTransition(stop, pollsDone, serverDone)
	if updateMonitor != nil {
		go func() {
			for event := range updateMonitor.Run(ctx) {
				if event.Err != nil {
					log.Printf("self-update: %v", event.Err)
				} else if event.Result.Latest == "" {
					log.Printf("self-update: no releases found; current %s", event.Result.Current)
				} else if event.Result.Applied {
					log.Printf("self-update: installed release %s over current %s; draining and re-executing", event.Result.Latest, event.Result.Current)
					transition.RequestReexec(event.ReexecPath)
				} else {
					log.Printf("self-update: latest release %s, current %s; no update", event.Result.Latest, event.Result.Current)
				}
			}
		}()
	}

	if ytDownloader != nil {
		// Renumber on startup and then every poll interval, so tracks
		// deleted after listening are renumbered (gaps closed) without
		// waiting for a restart or the next new video. A download racing
		// a sweep just renumbers again when it finishes. Only failures
		// log; a steady folder needs no changes.
		go func() {
			loop := rfs.Loop{
				Interval: *interval,
				Poll: func(pollCtx context.Context) {
					if err := ytDownloader.RenumberTracks(pollCtx); err != nil {
						log.Printf("youtube: track numbering sweep: %v", err)
					}
				},
			}
			loop.Run(ctx)
		}()
	}
	if ytRunner != nil && *ytDlpPath == "" {
		go func() {
			loop := rfs.Loop{
				Interval:    *ytDlpInterval,
				PollTimeout: 6 * time.Minute,
				Poll: func(pollCtx context.Context) {
					result, err := ytRunner.CheckForUpdate(pollCtx)
					switch {
					case err != nil:
						log.Printf("yt-dlp update: %v", err)
					case result.Applied:
						log.Printf("yt-dlp update: installed %s over %s", result.Latest, result.Current)
					case result.Latest != "":
						log.Printf("yt-dlp update: latest %s, current %s; no update", result.Latest, result.Current)
					}
				},
			}
			loop.Run(ctx)
		}()
	}

	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}

	reexecPath, reexecute := transition.Wait()
	if reexecute {
		// FileSwapper captured this install path before renaming the running
		// executable; on Linux os.Executable points at the .bak after the swap.
		if reexecPath == "" {
			log.Fatalf("self-update: missing re-exec path")
		}
		if err := syscall.Exec(reexecPath, os.Args, os.Environ()); err != nil {
			log.Fatalf("self-update: re-exec %s: %v", reexecPath, err)
		}
	}
}

// gateGuard adapts the domain gate to the poller's follow-up fetch hook, so a
// collection page, identity page, or metadata request shares the same per-domain
// spacing as the source's own fetch instead of bursting past it.
func gateGuard(gate *rfs.DomainGate) func(context.Context, string) error {
	return func(ctx context.Context, rawURL string) error {
		domain, err := hostOf(rawURL)
		if err != nil {
			return err
		}
		return gate.Acquire(ctx, domain)
	}
}

// hostOf returns the host name a URL points at.
func hostOf(rawURL string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	return parsed.Hostname(), nil
}

func pollAll(ctx context.Context, sources []rfs.Source, poller rfs.Poller, gate *rfs.DomainGate) {
	var wg sync.WaitGroup
	for _, source := range sources {
		wg.Go(func() {
			if err := pollOne(ctx, source, poller, gate); err != nil {
				log.Printf("poll %s: %v", source.ID, err)
			}
		})
	}
	wg.Wait()
}

func pollOne(ctx context.Context, source rfs.Source, poller rfs.Poller, gate *rfs.DomainGate) error {
	domain, err := hostOf(source.URL)
	if err != nil {
		return err
	}

	result, err := gate.Run(ctx, domain, func() (rfs.PollResult, error) {
		return poller.Poll(ctx, source)
	})
	if err != nil {
		return err
	}

	switch result.Status {
	case rfs.PollUpdated:
		log.Printf("poll %s: updated", source.ID)
	case rfs.PollUnchanged:
		log.Printf("poll %s: unchanged", source.ID)
	case rfs.PollThrottled:
		log.Printf("poll %s: throttled, retry after %s", source.ID, result.RetryAfter)
	}
	return nil
}

func logFeeds(addr string, sources []rfs.Source) {
	baseURL := feedBaseURL(addr)
	log.Printf("index:  %s/", baseURL)
	log.Printf("feeds:")
	for _, source := range sources {
		log.Printf("  %s\n    %s/feeds/%s.xml\n    %s/feeds/%s.html",
			source.ID, baseURL, source.ID, baseURL, source.ID)
	}
}

func feedBaseURL(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "http://localhost" + addr
	}
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return strings.TrimRight(addr, "/")
	}
	return "http://" + addr
}

func openStore(path string) (*rfs.SQLiteStore, error) {
	if path == "" {
		resolved, err := defaultDBPath()
		if err != nil {
			return nil, err
		}
		path = resolved
	}

	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}
	return rfs.OpenSQLiteStore(path)
}

func defaultDBPath() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolve user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, "rfs", "rfs.sqlite"), nil
}
