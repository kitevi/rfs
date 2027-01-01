package sources

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bogem/id3v2/v2"
)

// episode writes an MP3 file with a tag of this version. Frames are pairs of ID and text.
func episode(t *testing.T, path string, version byte, frames ...string) {
	t.Helper()
	tag := id3v2.NewEmptyTag()
	tag.SetVersion(version)
	for pair := range slices.Chunk(frames, 2) {
		tag.AddTextFrame(pair[0], id3v2.EncodingISO, pair[1])
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := tag.WriteTo(file); err != nil {
		t.Fatal(err)
	}
	file.WriteString("audio of " + filepath.Base(path))
}

// contents lists the episodes as "name|track|title|audio".
func contents(t *testing.T, pod *Podcast) (found []string) {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(pod.Folder, "*"))
	for _, path := range paths {
		tag, err := id3v2.Open(path, id3v2.Options{Parse: true})
		if err != nil {
			t.Fatal(err)
		}
		file, _ := os.ReadFile(path)
		_, audio, _ := strings.Cut(string(file), "audio of ")
		found = append(found, strings.Join([]string{filepath.Base(path), tag.GetTextFrame("TRCK").Text, tag.Title(), audio}, "|"))
		tag.Close()
	}
	return found
}

func TestPodcastNumbersItsEpisodes(t *testing.T) {
	pod := &Podcast{Folder: t.TempDir()}
	// ffmpeg writes version 3, where the day is DDMM and apart from the year.
	episode(t, pod.Folder+"/01 - Old [a].mp3", 3, "TIT2", "Old", "TYER", "2026", "TDAT", "3011", "TRCK", "1/2")
	episode(t, pod.Folder+"/02 - Gone [b].mp3", 3, "TIT2", "Gone", "TYER", "2026", "TDAT", "0112", "TRCK", "2")
	episode(t, pod.Folder+"/10 - reasons [c].mp3", 4, "TIT2", "10 - reasons", "TDRC", "2026-12-09")
	episode(t, pod.Folder+"/Best [d].mp3", 4, "TIT2", "Best", "TDRC", "20261130")
	if err := pod.Number(); err != nil {
		t.Fatal(err)
	}
	want := []string{"01 - Old [a].mp3|1/2|Old|01 - Old [a].mp3", "02 - Best [d].mp3|2|Best|Best [d].mp3",
		"03 - Gone [b].mp3|3|Gone|02 - Gone [b].mp3", "04 - 10 - reasons [c].mp3|4|10 - reasons|10 - reasons [c].mp3"}
	if got := contents(t, pod); !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	os.Remove(pod.Folder + "/03 - Gone [b].mp3")
	if err := pod.Number(); err != nil {
		t.Fatal(err)
	}
	want = append(want[:2], "03 - 10 - reasons [c].mp3|3|10 - reasons|10 - reasons [c].mp3")
	if got := contents(t, pod); !slices.Equal(got, want) {
		t.Errorf("after a deletion: %q\nwant %q", got, want)
	}
}

func TestNumberingKeepsTheDescription(t *testing.T) {
	pod := &Podcast{Folder: t.TempDir()}
	// ffmpeg writes a description in UTF-16: here it is named "n" and says "Ä".
	text := "\x01\xff\xfen\x00\x00\x00\xff\xfe\xc4\x00"
	frame := "TXXX\x00\x00\x00" + string(rune(len(text))) + "\x00\x00" + text
	tag := "ID3\x03\x00\x00\x00\x00\x00" + string(rune(len(frame))) + frame
	if err := os.WriteFile(pod.Folder+"/a.mp3", []byte(tag), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pod.Number(); err != nil {
		t.Fatal(err)
	}
	if file, _ := os.ReadFile(pod.Folder + "/01 - a.mp3"); !strings.Contains(string(file), "\x03n\x00Ä") {
		t.Errorf("%q", file)
	}
}

func TestPodcastDownloads(t *testing.T) {
	dir := t.TempDir()
	pod := &Podcast{Folder: dir + "/show", YTDLP: dir + "/yt-dlp"}
	script := "#!/bin/sh\nfor link; do :; done\ncase $link in *bad) echo 'ERROR: unavailable' >&2; exit 1;; esac\necho \"$@\" >>" + dir + "/runs\n"
	if err := os.WriteFile(pod.YTDLP, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runs := func() []string {
		lines, _ := os.ReadFile(dir + "/runs")
		os.Remove(dir + "/runs")
		return strings.Split(strings.TrimSpace(string(lines)), "\n")
	}
	if err := pod.Download(t.Context(), "https://v/good"); err != nil {
		t.Error(err)
	}
	if run := runs()[0]; !strings.Contains(run, dir+"/show/.download-archive") || !strings.HasSuffix(run, "-- https://v/good") {
		t.Error(run)
	}
	if err := pod.Download(t.Context(), "https://v/bad"); err == nil || !strings.Contains(err.Error(), "ERROR: unavailable") {
		t.Error(err)
	}

	r := read(t, youTube(pod))
	videos := func(ids ...string) site {
		page := `<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015">`
		for _, id := range ids {
			page += "<entry><yt:videoId>" + id + "</yt:videoId><title>" + id + "</title></entry>"
		}
		return site{"https://www.youtube.com/feeds/videos.xml?channel_id=UCvF7Ll_WOgQWOw0KZJsVNXQ": page + "</feed>"}
	}
	r.finds(videos("e", "d", "c", "b", "a"), "e", "d", "c")
	if got := runs(); len(got) != 3 || !strings.HasSuffix(got[2], "watch?v=c") {
		t.Errorf("the first poll downloads %q", got)
	}
	os.WriteFile(pod.Folder+"/broken.mp3", []byte("ID3\x02\x00\x00\x00\x00\x00\x00"), 0o644) // a version from 1998
	r.finds(videos("bad", "f", "e", "d", "c", "b"), "f")
	if got := runs(); len(got) != 1 {
		t.Errorf("the second poll downloads %q", got)
	}
	r.waits("youtube:numbers", "youtube:video:bad")
}
