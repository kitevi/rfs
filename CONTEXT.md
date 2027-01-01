# rfs

rfs watches a set of hardcoded web resources and serves each one as its own RSS feed, so you can subscribe to publishers that provide no feed of their own.

## Language

**Source**:
A specific upstream web resource rfs watches for changes; each source maps to exactly one RSS feed. Its fetched representation may be HTML or JSON, while its metadata links to a human-facing page when one exists.
_Avoid_: thing, site, endpoint

**Flow**:
The function that reads a Source and returns the Items it finds, each with a stable identity. What counts as an Item is the Flow's decision, not rfs's. The Flow names the pages it needs; rfs does the fetching.
_Avoid_: adapter, scraper, connector, pipeline

**Item**:
A single entry in a Source's RSS feed. rfs publishes it once and never changes it. Its identity becomes the RSS GUID (by which readers detect additions).
_Avoid_: entry, record, row, post

**Alias**:
Another name for an Item, such as its title. An Item is known once its GUID or any Alias is, so one that moved, or that is listed twice, is not news.
_Avoid_: key, fingerprint

**Poll**:
One reading of a Source by its Flow. It counts as a whole or not at all.
_Avoid_: run, sync, crawl, refresh

**Ledger**:
All that rfs knows about one Source: the Items in its feed, the names of every Item it has settled, what is waiting or failing, and what its Flow remembers.
_Avoid_: snapshot, checkpoint, baseline, history
