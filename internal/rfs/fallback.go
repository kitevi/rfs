package rfs

import (
	"context"
	"errors"
	"log"
)

// FallbackFlow is an AnnouncementFlow with a second page that lists the same
// items, for a Source whose own URL sometimes fails. rfs reads that page once
// per poll, and only when the Source's page could not be fetched or extracted.
// Only an announcement Flow may have one: its checkpoint knows what was already
// published, so a page that lists more, or says less, repeats nothing.
type FallbackFlow interface {
	AnnouncementFlow

	// FallbackURL names the second page.
	FallbackURL() string

	// ExtractFallback is Extract for the second page. An item keeps the GUID
	// Extract gives it.
	ExtractFallback(Page) ([]ExtractedItem, error)
}

// pollFallback finishes a poll whose Source page failed. When the Flow has no
// fallback page, or that page fails too, the poll ends the way the first
// failure would have ended it, so a throttled Source still backs off.
func (p Poller) pollFallback(ctx context.Context, source Source, cache FetchCache, failure error) (PollResult, error) {
	flow, ok := source.Flow.(FallbackFlow)
	if !ok || ctx.Err() != nil {
		return pollFailure(failure)
	}
	items, err := p.extractFallback(ctx, flow)
	if err != nil {
		log.Printf("rfs: %s: fallback page: %v", source.ID, err)
		if !quarantinable(err) {
			failure = errors.Join(failure, err)
		}
		return pollFailure(failure)
	}
	log.Printf("rfs: %s: using the fallback page: %v", source.ID, failure)
	return p.pollAnnouncements(ctx, source, flow, items, cache)
}

func (p Poller) extractFallback(ctx context.Context, flow FallbackFlow) ([]ExtractedItem, error) {
	page, err := p.fetchFollowUp(ctx, flow.FallbackURL(), "fallback page")
	if err != nil {
		return nil, err
	}
	return flow.ExtractFallback(page)
}
