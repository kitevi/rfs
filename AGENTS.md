# AGENTS.md

rfs watches a dozen web resources that have no feed of their own, and serves each one as RSS and HTML. It is one Go program with one SQLite file. Read [CONTEXT.md](CONTEXT.md) first: it has the words that the code uses.

## Working here

1. Pick the file from the table and read it whole. They are short.
2. Put a test in the `_test.go` of its package, then edit. `go test ./...` takes seconds and needs no network.
3. Finish with `gofmt -l .`, `go vet ./...` and `go test ./...`.
4. To see whether the Sources can still be read, run `go run ./cmd/rfs -db :memory: -yt-dlp=false` and open `http://localhost:14298/`.

| To change | Edit |
|---|---|
| What a feed announces | its Flow in `internal/sources/`; `list.go` lists them all |
| How SeaDex and the MyAnimeList stacks are compared with the last Poll | `internal/sources/changes.go` |
| The podcast that is made from the videos | `internal/sources/podcast.go` |
| When an Item is published; the database | `internal/feed/store.go` |
| The pages and the RSS | `internal/feed/pages.go` |
| How rfs fetches: spacing, pauses, limits | `internal/web/web.go` |
| How rfs and yt-dlp are updated | `internal/release/release.go` |
| Flags, start and stop | `cmd/rfs/main.go` |
| Releases | `.github/workflows/release.yml` |

## What is pushed to main runs on the server

GitHub releases main every two hours if it has changed, and rfs on the server installs the release within ten minutes. Nothing there restarts a program that stops or goes back to an older one. So:

- Keep work that is not ready on a branch.
- rfs has to start whatever it finds in its database.
- No flag may go. The old program starts the new one with the flags it has.
- `rfs_<version>_<os>_<arch>.tar.gz` and `checksums.txt` keep their names, and a later version is higher. Running programs look for them.
- If a release is bad, start `rfs.bak` on the server with `-self-update=false`, or it installs the same release again. Then push a fix or a revert.

## Rules

- Never change how a GUID is made. Readers would get every Item again.
- Never rename an episode of the podcast. Plex would forget what was played.
- A Flow fails when it does not recognize a page. If it returned nothing, the Source would look like one without news.
- A Flow that compares a list reads all of it or fails. A missing page would look like removals.
- A Flow that changes what it remembers changes the key too, and starts afresh.
- Text from a page comes from a stranger. Make HTML only with `html/template` or `feed.Text`, which escape it.
- The pages have to work on a phone, with large type and with a screen reader. Bodies set no colors, because a reader's background may be dark.
- Flows fetch through the Poll, so that one client keeps its distance from every host.
- rfs says who it is. It does not pose as a browser, solve challenges or run a page's scripts. If a site turns Go's TLS handshake away whatever the request says, revert `9f36e35`, which removed the imitation of Chrome's.
- The less code of our own, the better. Look in the standard library and for a maintained module before you write a helper.
