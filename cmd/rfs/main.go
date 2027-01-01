// Command rfs serves feeds for Sources that have none, or none worth reading.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/kitevi/rfs/internal/feed"
	"github.com/kitevi/rfs/internal/release"
	"github.com/kitevi/rfs/internal/sources"
	"github.com/kitevi/rfs/internal/web"
)

var version = "dev" // the release workflow sets it

func main() {
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	cache = filepath.Join(cache, "rfs")

	// A running rfs starts the next release with the flags it has. So none of them may go.
	addr := flag.String("addr", ":14298", "HTTP listen address")
	interval := flag.Duration("interval", time.Hour, "how often to read the Sources")
	spacing := flag.Duration("domain-spacing", 10*time.Second, "time between two requests to one host")
	db := flag.String("db", filepath.Join(cache, "rfs.sqlite"), "SQLite database, or :memory:")
	showVersion := flag.Bool("version", false, "print the version and exit")
	selfUpdate := flag.Bool("self-update", true, "install new releases of rfs")
	updateInterval := flag.Duration("self-update-interval", 10*time.Minute, "how often to look for a new release")
	updateTimeout := flag.Duration("self-update-timeout", 30*time.Second, "how long looking for one may take")
	ytDLP := flag.Bool("yt-dlp", true, "download YouTube videos as podcast episodes")
	ytDLPPath := flag.String("yt-dlp-path", "", "the yt-dlp to use; empty for one that rfs keeps up to date")
	ytDLPInterval := flag.Duration("yt-dlp-interval", 12*time.Hour, "how often to look for a new yt-dlp")
	flag.Parse()
	if *showVersion {
		info, _ := debug.ReadBuildInfo()
		fmt.Printf("rfs %s\n%s", version, info)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(filepath.Dir(*db), 0o700); err != nil {
		log.Fatal(err)
	}
	store, err := feed.Open(*db, sources.Import)
	if err != nil {
		log.Fatal(err)
	}
	var podcast *sources.Podcast
	if *ytDLP {
		podcast = &sources.Podcast{Folder: podcastFolder(), YTDLP: *ytDLPPath}
		if *ytDLPPath == "" {
			podcast.YTDLP = filepath.Join(cache, "tools", "yt-dlp", "yt-dlp")
			podcast.Renew = *ytDLPInterval
		}
	}
	list := sources.List(podcast)
	problems := store.Problems(list)
	client := web.NewClient(*spacing)

	var work sync.WaitGroup // what has to finish before rfs does
	work.Go(func() {
		every(ctx, *interval, func(cycle context.Context) {
			var polls sync.WaitGroup
			for _, source := range list {
				polls.Go(func() {
					if err := store.Poll(cycle, source, client.Get); err != nil {
						log.Printf("%s: %v", source.ID, err)
					}
				})
			}
			polls.Wait()
			// Not within the cycle, because running out of time is a problem too.
			if err := store.Poll(ctx, problems, client.Get); err != nil {
				log.Printf("%s: %v", problems.ID, err)
			}
		})
	})
	program, err := os.Executable()
	if err != nil {
		log.Printf("self-update: %v", err) // better an old rfs than none
		*selfUpdate = false
	}
	updated := false
	if *selfUpdate && version != "dev" {
		work.Go(func() {
			every(ctx, *updateInterval, func(ctx context.Context) {
				ctx, cancel := context.WithTimeout(ctx, *updateTimeout)
				defer cancel()
				var err error
				if updated, err = release.Update(ctx, program, version); err != nil {
					log.Printf("self-update: %v", err)
				} else if updated {
					stop()
				}
			})
		})
	}
	// The timeouts keep clients that never finish from using up every file descriptor.
	server := &http.Server{
		Addr:              *addr,
		Handler:           store.Handler(append(list, problems), version),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	work.Go(func() {
		<-ctx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		server.Shutdown(ctx)
	})
	log.Printf("rfs %s serves %d feeds on %s", version, len(list), *addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	work.Wait()
	store.Close()
	if updated {
		log.Fatal(syscall.Exec(program, os.Args, os.Environ()))
	}
}

// every runs f now and then once per interval. Each run must end before the next begins.
func every(ctx context.Context, interval time.Duration, f func(context.Context)) {
	tick := time.Tick(interval)
	for ctx.Err() == nil {
		run, cancel := context.WithTimeout(ctx, interval)
		f(run)
		cancel()
		select {
		case <-tick:
		case <-ctx.Done():
		}
	}
}

// podcastFolder is where Plex looks for the podcast, or a temporary folder on a machine
// without Plex.
func podcastFolder() string {
	root := "/home/pun/podcast_backlog"
	if _, err := os.Stat(root); err != nil {
		root = "/tmp/podcast_backlog"
	}
	return filepath.Join(root, "elisha-long")
}
