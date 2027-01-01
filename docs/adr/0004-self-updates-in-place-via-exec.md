# rfs updates itself

rfs runs on a server where its operator has no root and cannot easily update it
by hand. There is no supervisor, and a script beside the program would drift
away from it. So the updater is part of rfs. This record also holds what is left
of 0015.

## Decision

- **rfs follows the latest GitHub release.** Every 10 minutes it reads the
  release's `checksums.txt`. If that lists an archive for this platform with a
  higher version than its own, rfs downloads it, checks its SHA-256, replaces
  its own file and executes it: same process, same flags.
- **Only a higher version is installed.** A version is the UTC time of the
  build as three numbers, `YYYY.MD.HMS`, without leading zeros. A build without
  a version, "dev", never updates itself.
- **main is released every two hours if it has changed.** Each release names its
  commit, so the `release` workflow can tell. Before it publishes anything, it
  runs the tests and starts the new program. Running it by hand releases at once.
- **HTTPS proves the list, and the list proves the archive.** There is no signing
  key. Add one if strangers ever run rfs.
- **There is always a program at the path.** The new one is written beside the
  old one and renamed over it. The old one stays as `rfs.bak`.
- **An update stops rfs as SIGTERM does** (0016) before the new program starts.
- **yt-dlp is kept up to date with the same code**, if rfs manages it.

## Considered options

- **A supervisor that swaps the program** (rejected): it needs a process manager,
  which the server does not have.
- **GitHub's API** (used until January 2027): it lists the releases as JSON, with
  60 requests an hour per address or a token. The files of the latest release
  have fixed addresses, which need neither. They trust what GitHub calls the
  latest, which is safe because only a higher version is installed.
- **go-selfupdate** (used until November 2026): 17 modules and 6 MB for one
  request, and govulncheck found a flaw in it that rfs could reach.
- **GoReleaser** (used until January 2027): a file of configuration for two
  archives and a list of checksums, which a few lines of shell make.

## Consequences

- **What is pushed to main soon runs on the server.** Work that is not ready
  belongs on a branch.
- **There is no automatic rollback.** If a release does not start, rename
  `rfs.bak` by hand and start it with `-self-update=false`, or it installs the
  same release again. Then push a fix or a revert. So rfs must start whatever it
  finds in its database.
- Old programs start new ones with the flags they have, so no flag may go.
- Old programs look for `rfs_<version>_<os>_<arch>.tar.gz`, with `rfs` in it, and
  for `checksums.txt`. Keep these names in the `release` workflow.
