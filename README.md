# rfs

rfs watches a set of hardcoded web resources and serves each one as its own RSS 2.0 feed, so you can subscribe to publishers that provide no feed of their own.

## Run

```sh
go run ./cmd/rfs
```

It builds on Linux and macOS, not on Windows. rfs listens on `:14298` and reads every Source once an hour. `/` lists the feeds. Each is at `/feeds/ID.xml` for a reader and at `/feeds/ID.html` for a browser.

| ID | What it announces |
|---|---|
| `youtube-elisha-long` | Videos by Elisha Long, also as a podcast for Plex |
| `citta-fiera` | Films at Cine Città Fiera in Udine |
| `visionario` | Films at Visionario and Cinema Centrale in Udine |
| `acloserlisten` | Releases that A Closer Listen recommends |
| `coached-essays` | Essays by Rohan Mahtani |
| `seadex` | Changes to SeaDex's recommendations |
| `meltzer-5-star-matches` | Wrestling matches of this decade that Dave Meltzer rated five stars or more |
| `ptg`, `film` | 4chan's Private Trackers General and Arthouse & Classics threads |
| `one-piece` | One Piece chapters from TCB Scans |
| `mal-stack-82158` | Changes to the MyAnimeList stack *New Anime IPs with Exceptional Production Value* |
| `mal-stack-38814` | Changes to the MyAnimeList stack *The Next Sakuga Shows* |
| `rfs` | What rfs has not been able to read for a day |

## What is published

Each poll publishes what no earlier poll knew, once, dated when rfs found it. The first poll of a Source publishes what is there, with the publisher's dates. An Item that cannot be read yet waits, and every poll tries it again. The pages show what waits and since when a Source could not be read.

Some Sources need more care:

- **The cinemas** often have one page for a film's preview and one for its run, so a film is known by its title too. Città Fiera lists films months ahead. They are announced two weeks before their first screening. Visionario's first poll announces nothing, and an *evento* is never announced.
- **A Closer Listen** embeds players and names albums in its text. A release is announced once, whether it appears as an album, as one of its tracks or by name. The site turns programs away, so rfs reads the same page from WordPress's API.
- **Coached** moves essays to new addresses, so an essay is known by its title too. The first poll takes about eight minutes, because it reads each essay's date from its page.
- **SeaDex and the stacks** have no news of their own, so rfs compares them with the last poll. The first poll announces nothing. After that, an Item shows the lines that an anime gained (`+`) or lost (`-`). Edits that were undone before the next poll are not seen. These feeds hold the last 200 changes.
- **Meltzer's list** is on Wikipedia. A match whose name, event or date gets corrected is not new.
- **ptg and film** hold the last ten threads that reached 100 replies. Younger ones have nothing worth reading yet, and duplicates die before that. What every opening post repeats is left out. To open a thread that is gone, use a browser extension that redirects to an archive.
- **One Piece** starts with the newest chapter.

## The podcast

rfs downloads each of Elisha Long's videos as MP3 and announces it when it is there. The first poll takes the newest three. YouTube's feed fails in streaks. Then rfs reads the channel's page instead, which has no descriptions.

- The episodes are in `/home/pun/podcast_backlog/elisha-long`, or in `/tmp/podcast_backlog/elisha-long` if there is no `/home/pun/podcast_backlog`.
- They are numbered as they come, as in `01 - Title [id].mp3`, and keep their numbers. If you renamed one, Plex would take it for a new one and forget what you played. Delete one after listening, and `.download-archive` keeps it from coming back.
- In Plex, add `podcast_backlog` as a Music library with the *Plex Personal Media* agent, and switch on *Store track progress*. Without it, Plex forgets where you stopped, and an episode counts as played after half of it.
- Plex shows `album.jpg`, `artist.jpg` and `background.jpg` from the folder of the episodes. Choose *Refresh All Metadata* after you add one.
- `ffmpeg` and `node` (22 or newer) have to be installed. `deno` will do instead of `node`. rfs downloads yt-dlp itself, and before a download it looks for a newer one, at most every 12 hours.
- `-yt-dlp-path` uses another yt-dlp. `-yt-dlp=false` only announces the videos.

## Storage and updates

Everything is in one SQLite database, `~/.cache/rfs/rfs.sqlite` on Linux and `~/Library/Caches/rfs/rfs.sqlite` on macOS. `-db` chooses another file. Without the database, every feed starts again with a first poll.

GitHub releases `main` every two hours if it has changed, its tests pass and the new program starts. To release at once, run the `release` workflow by hand. After 60 days without activity GitHub stops the schedule, until someone enables the workflow again.

A released rfs looks for a newer release every ten minutes, installs it and restarts itself. So what is pushed to `main` soon runs on the server. The program before it stays as `rfs.bak`. To go back to that, start it with `-self-update=false`, or it installs the same release again.

`go run ./cmd/rfs -h` lists all flags.

## Work on it

[AGENTS.md](AGENTS.md) says how, for people as well as for agents. [CONTEXT.md](CONTEXT.md) has the words that the code uses.
