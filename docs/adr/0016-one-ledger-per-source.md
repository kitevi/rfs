# One Ledger per Source

rfs had four ways to remember what it had published: a snapshot of the page, a
history of threads, a baseline to compare with and a checkpoint of what was
announced. Each had its own tables, interfaces and rules for failures, and
changing a Flow meant raising a version so that stored data was rebuilt. Yet
all Sources need the same thing: publish what is new, once.

This record replaces 0001, 0003, 0006 to 0011, 0013 and 0014.

## Decision

- **A Flow is one function.** It reads the pages it needs and returns the Items
  it finds. It may return the same ones on every poll.
- **rfs publishes an Item once**, when no earlier poll knew its GUID or any of
  its Aliases. After that the Item never changes.
- **A Source's Ledger is all that rfs knows about it.** A poll replaces the
  Ledger in one write, so a poll counts as a whole or not at all. The Ledgers
  are JSON in one SQLite table, and in memory for readers.
- **An Item is dated when rfs finds it.** Readers sort by date, so a match
  that Wikipedia lists three weeks late would be buried. Only a Source's first
  poll keeps the publisher's dates.
- **Lists that are edited are compared.** SeaDex and the MyAnimeList stacks have
  no news of their own, so their Flows remember the list and return an Item for
  each anime that changed. They read all of it or fail, because a missing page
  would look like removals. The GUID holds the time of the poll, because an
  anime can change back.
- **One bad Item does not hold up the others.** It waits, and the next poll
  tries it again.
- **What fails is visible.** A page says since when its Source could not be read
  and which Items wait. What has failed for a day is announced in
  `/feeds/rfs.xml`. Before, a feed that broke looked like one with no news.
- **Stopping cancels polls.** A cancelled poll leaves no trace and is repeated
  after the restart. A poll may take until the next one is due: Città Fiera
  alone needs minutes, because requests to one host are spaced out (0002).

## Considered options

- **Keep the publisher's dates** (the earlier rule): the feed could then be
  rebuilt from the page alone, but late Items were buried in it. An essay that
  moved to a new address came back as new; now its title is an Alias.
- **Correct published Items when a Flow improves** (the earlier rule): it needed
  versions, saved inputs and migrations to change texts that people had read. A
  Flow that changes what it remembers changes the key it uses, and starts
  afresh.
- **JSON files instead of SQLite** (not now): the Ledgers would fit, but the
  tables of older versions have to be imported.

## Consequences

- Deleting the database makes the next poll of each Source its first one.
- `sources.Import` turns the tables of older versions into Ledgers when there
  are none yet. The tables stay, so the program before an update still runs. The
  import can go once every server has run a version with it.
- A Wikipedia editor who corrects a match changes its GUID. The Meltzer Flow
  therefore compares what appeared with what vanished. Of the 91 rows that
  appeared in 69 weeks, 18 were corrections.
