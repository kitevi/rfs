# The server is bounded, and HTML is escaped

rfs listens on every interface, and its pages show text from strangers. It
protects itself from both instead of counting on a proxy.

## Decision

- **Connections have timeouts** for headers, reading, writing and idling.
  Otherwise a few clients that never finish a request could use up every file
  descriptor.
- **HTML is only made by `html/template` and `feed.Text`**, which escape what
  they are given. An Item's body is a `template.HTML`, so a Flow that puts a
  page's text there without them has to convert it, which stands out in a
  review.

## Considered options

- **Filter the finished HTML** (used until January 2027): an allowlist of
  elements and attributes came after the escaping, for the one renderer that
  made HTML by hand. That renderer is a template now.
