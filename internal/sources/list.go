package sources

import "github.com/kitevi/rfs/internal/feed"

// List returns every Source, in the order the index shows them. podcast downloads the
// videos of Elisha Long; without one they are only announced.
func List(podcast *Podcast) []feed.Source {
	return []feed.Source{
		youTube(podcast),
		cittaFiera(),
		visionario(),
		aCloserListen(),
		coached(),
		seaDex(),
		meltzer(),
		ptg(),
		filmBoard(),
		onePiece(),
		malStack("82158", "New Anime IPs with Exceptional Production Value"),
		malStack("38814", "The Next Sakuga Shows"),
	}
}
