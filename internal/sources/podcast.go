package sources

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bogem/id3v2/v2"

	"github.com/kitevi/rfs/internal/release"
)

// Podcast makes episodes for Plex out of videos.
type Podcast struct {
	Folder  string
	YTDLP   string        // the yt-dlp to run
	Renew   time.Duration // how often to look for a newer one; 0 is never
	renewed time.Time
}

// Download adds a video to the folder, unless it has been there before.
func (pod *Podcast) Download(ctx context.Context, link string) error {
	if pod.Renew > 0 && time.Since(pod.renewed) > pod.Renew {
		if err := release.YTDLP(ctx, pod.YTDLP); err != nil {
			log.Printf("renew yt-dlp: %v", err) // the one that is there may still work
		} else {
			pod.renewed = time.Now()
		}
	}
	if err := os.MkdirAll(pod.Folder, 0o755); err != nil {
		return err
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
		"--parse-metadata", "%(upload_date>%Y-%m-%d)s:%(meta_date)s",
		"--parse-metadata", "Retardmaxx Podcast:%(meta_album)s",
		"--parse-metadata", "Elisha Long:%(meta_artist)s",
		"--parse-metadata", "Elisha Long:%(meta_album_artist)s",
		"--parse-metadata", "Self-Improvement:%(meta_genre)s",
		"--download-archive", filepath.Join(pod.Folder, ".download-archive"),
		"--output", filepath.Join(pod.Folder, "%(title)s [%(id)s].%(ext)s"),
		"--", link).CombinedOutput()
	if err != nil {
		return fmt.Errorf("yt-dlp: %w: %s", err, output)
	}
	return nil
}

// Number numbers the episodes from the oldest on, in their tags and in their names,
// because Plex sorts by these. It closes the gaps that deleted episodes leave.
func (pod *Podcast) Number() error {
	paths, err := filepath.Glob(filepath.Join(pod.Folder, "*.mp3"))
	if err != nil {
		return err
	}
	type episode struct {
		path, date string
		*id3v2.Tag
	}
	var episodes []episode
	for _, path := range paths {
		tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		defer tag.Close()
		episodes = append(episodes, episode{path, tagDate(tag), tag})
	}
	slices.SortStableFunc(episodes, func(a, b episode) int { return strings.Compare(a.date, b.date) })
	for i, e := range episodes {
		var before int
		fmt.Sscan(e.GetTextFrame("TRCK").Text, &before)
		if before != i+1 {
			e.AddTextFrame("TRCK", id3v2.EncodingISO, fmt.Sprint(i+1))
			for _, frame := range e.GetFrames("TXXX") { // id3v2 garbles the description in UTF-16
				text := frame.(id3v2.UserDefinedTextFrame)
				text.Encoding = id3v2.EncodingUTF8
				e.AddUserDefinedTextFrame(text)
			}
			if err := e.Save(); err != nil {
				return err
			}
		}
		name := strings.TrimPrefix(filepath.Base(e.path), fmt.Sprintf("%02d - ", before))
		if err := os.Rename(e.path, filepath.Join(pod.Folder, fmt.Sprintf("%02d - %s", i+1, name))); err != nil {
			return err
		}
	}
	return nil
}

// tagDate returns the date of a tag as YYYYMMDD. Version 2.3 keeps the year and DDMM apart.
func tagDate(tag *id3v2.Tag) string {
	day := tag.GetTextFrame("TDAT").Text
	if len(day) == 4 {
		day = day[2:] + day[:2]
	}
	return strings.ReplaceAll(tag.GetTextFrame("TDRC").Text, "-", "") + tag.GetTextFrame("TYER").Text + day
}
