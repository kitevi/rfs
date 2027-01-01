package sources

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPodcastDownloads(t *testing.T) {
	dir := t.TempDir()
	pod := &Podcast{Folder: dir + "/show", YTDLP: dir + "/yt-dlp"}
	// This yt-dlp makes an empty episode, named by --paths and --output, and notes how it was called.
	script := `#!/bin/sh
echo "$@" >> ` + dir + `/runs
while [ $# -gt 1 ]; do
	case $1 in home:*) home=${1#home:};; --output) name=${2%%%*};; esac
	shift
done
case $1 in *bad) echo 'ERROR: unavailable' >&2; exit 1;; esac
mkdir -p "$home" && touch "$home/$name${1##*[=/]}.mp3"
`
	if err := os.WriteFile(pod.YTDLP, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	folder := func(want ...string) {
		t.Helper()
		var got []string
		paths, _ := filepath.Glob(pod.Folder + "/*")
		for _, path := range paths {
			got = append(got, filepath.Base(path))
		}
		if !slices.Equal(got, want) {
			t.Errorf("the folder has %q, want %q", got, want)
		}
	}
	if err := pod.Download(t.Context(), "https://v/good"); err != nil {
		t.Error(err)
	}
	folder("01 - good.mp3")
	if err := pod.Download(t.Context(), "https://v/better"); err != nil {
		t.Error(err)
	}
	folder("01 - good.mp3", "02 - better.mp3")
	runs, _ := os.ReadFile(dir + "/runs")
	for _, want := range []string{dir + "/show/.download-archive ", " --paths temp:", " 1:%(meta_track)s ", " 2:%(meta_track)s ", " -- https://v/good\n"} {
		if !strings.Contains(string(runs), want) {
			t.Errorf("%q is not in %s", want, runs)
		}
	}
	if err := pod.Download(t.Context(), "https://v/bad"); err == nil || !strings.Contains(err.Error(), "ERROR: unavailable") {
		t.Error(err)
	}
	os.RemoveAll(pod.Folder)

	r := read(t, youTube(pod))
	videos := func(ids ...string) site {
		page := `<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015">`
		for _, id := range ids {
			page += "<entry><yt:videoId>" + id + "</yt:videoId><title>" + id + "</title></entry>"
		}
		return site{"https://www.youtube.com/feeds/videos.xml?channel_id=UCvF7Ll_WOgQWOw0KZJsVNXQ": page + "</feed>"}
	}
	r.finds(videos("e", "d", "c", "b", "a"), "e", "d", "c")
	folder("01 - c.mp3", "02 - d.mp3", "03 - e.mp3")
	// The others keep their numbers, and the next one follows the highest.
	os.Rename(pod.Folder+"/01 - c.mp3", pod.Folder+"/2026 in review.mp3")
	os.Rename(pod.Folder+"/02 - d.mp3", pod.Folder+"/99 - d.mp3")
	os.Rename(pod.Folder+"/03 - e.mp3", pod.Folder+"/100 - e.mp3")
	r.finds(videos("bad", "f", "e", "d", "c", "b"), "f")
	folder("100 - e.mp3", "101 - f.mp3", "2026 in review.mp3", "99 - d.mp3")
	r.waits("youtube:video:bad")
}
