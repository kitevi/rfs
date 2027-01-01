# rfs fetches with one client

A Flow names the pages it needs, and one client fetches them all. So politeness
and limits live in one place, and Flows are tested with saved pages.

## Decision

- **One host gets one request at a time**, `-domain-spacing` (10 seconds) apart.
- **A host that asks for a pause gets it**: Retry-After, or ten minutes after a
  429 without one. A poll that would have to wait longer than a minute for that
  fails instead, and the next one tries again.
- **A 503 alone does not ask for a pause.** YouTube's feed server sends them in
  streaks while the channel's own page keeps working, so its Flow reads that
  page instead.
- **Every request is bounded** by 30 seconds and 16 MiB, because rfs holds
  whole pages in memory.
- **An unchanged page is not sent again** if its host dates it, as 4chan's API
  asks. rfs keeps those pages in memory.
- **rfs names itself.** It does not solve challenges, run page scripts or send a
  browser's User-Agent. A site that refuses it fails the poll, and the feed
  keeps what it had.

## Chrome's handshake, November 2026 to January 2027

boomkat.com answered Go's TLS handshake with a Cloudflare challenge whatever
the request said, and accepted rfs over Chrome's, so rfs used uTLS. The other
Sources served the same page to either. Then Boomkat turned out to refuse the
server's address as well, and its Source was removed. uTLS went too: it brought
five modules, two with known flaws that had to be overridden, and it opened a
new connection for each request. If a site starts to challenge Go's handshake,
revert the commit "web: drop the Chrome handshake".

## Considered options

- **A browser's User-Agent** (rejected): it hides rfs, and the challenge
  follows the handshake, not the header.
- **curl for challenged sites** (rejected): a dependency on the server's curl,
  which passes only with a browser's User-Agent.
- **A library that caches HTTP** (rejected): those found were unmaintained or
  very new, and the part that rfs needs is about fifteen lines.
