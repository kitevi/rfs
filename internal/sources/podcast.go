package sources

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/kitevi/rfs/internal/release"
)

// Podcast makes episodes for Plex out of videos.
type Podcast struct {
	Folder  string
	YTDLP   string        // the yt-dlp to run
	Renew   time.Duration // how often to look for a newer one; 0 is never
	renewed time.Time
}

// Download adds a video to the folder as the next episode, unless it has been there before.
//
// Plex reads the number of an episode once. If the file is renamed later, Plex takes it for
// a new one and forgets what was played. So an episode comes with its number and keeps it.
func (pod *Podcast) Download(ctx context.Context, link string) error {
	if pod.Renew > 0 && time.Since(pod.renewed) > pod.Renew {
		if err := release.YTDLP(ctx, pod.YTDLP); err != nil {
			log.Printf("renew yt-dlp: %v", err) // the one that is there may still work
		} else {
			pod.renewed = time.Now()
		}
	}
	paths, err := filepath.Glob(filepath.Join(pod.Folder, "*.mp3"))
	if err != nil {
		return err
	}
	number := 1
	for _, path := range paths {
		var taken int
		if _, err := fmt.Sscanf(filepath.Base(path), "%d - ", &taken); err == nil {
			number = max(number, taken+1)
		}
	}
	output, err := exec.CommandContext(ctx, pod.YTDLP,
		"--ignore-config", "--no-playlist", "--quiet",
		"--force-ipv4", // YouTube answers the server's IPv6 address with a 403
		// Some formats get one too: https://github.com/yt-dlp/yt-dlp/issues/18323. With Node,
		// yt-dlp finds more of them, and it takes the best one that works.
		"--js-runtimes", "node", "--check-formats",
		"--format", "(bestaudio/best)[language^=?en]", // never a dubbed one
		"--extract-audio", "--audio-format", "mp3", "--audio-quality", "0",
		"--embed-thumbnail", "--embed-metadata",
		"--parse-metadata", fmt.Sprintf("%d:%%(meta_track)s", number),
		"--parse-metadata", "%(upload_date>%Y-%m-%d)s:%(meta_date)s",
		"--parse-metadata", "Retardmaxx Podcast:%(meta_album)s",
		"--parse-metadata", "Elisha Long:%(meta_artist)s",
		"--parse-metadata", "Elisha Long:%(meta_album_artist)s",
		"--parse-metadata", "Self-Improvement:%(meta_genre)s",
		// Plex shows the description of the first episode as the podcast's.
		"--parse-metadata", "You can't overthink if you're not thinking. The audio of the videos at youtube.com/@ElishaLong.:%(meta_description)s",
		"--download-archive", filepath.Join(pod.Folder, ".download-archive"),
		"--paths", "home:"+pod.Folder,
		"--paths", "temp:.unfinished", // where Plex does not look
		"--output", fmt.Sprintf("%02d - %%(title)s [%%(id)s].%%(ext)s", number),
		"--", link).CombinedOutput()
	if err != nil {
		return fmt.Errorf("yt-dlp: %w: %s", err, output)
	}
	return nil
}
