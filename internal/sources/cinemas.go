package sources

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/kitevi/rfs/internal/feed"
)

// The two cinemas of Udine list every film they have a page for. A film is announced
// once, also when its preview and its run have a page each.

var (
	opening   = regexp.MustCompile(`(?i)dal \d{1,2} (?:gen|feb|mar|apr|mag|giu|lug|ago|set|ott|nov|dic) \d{4}`)
	filmID    = regexp.MustCompile(`scheda-film/\?id_pro=(\d+)`)
	screening = regexp.MustCompile(`[?&]d=(\d{4}-\d\d-\d\d)`)
	months    = [...]string{"", "Gen", "Feb", "Mar", "Apr", "Mag", "Giu", "Lug", "Ago", "Set", "Ott", "Nov", "Dic"}
)

// film is an Item for a film, known by its title too.
func film(source, id, title, link string) feed.Item {
	return feed.Item{
		GUID:    source + ":film:" + id,
		Title:   title,
		Link:    link,
		Aliases: []string{titleAlias(source, title)},
	}
}

// visionario announces a film as soon as its page says when it opens. The films that are
// there on the first poll are old.
func visionario() feed.Source {
	const films = "https://visionario.movie/films/"
	return feed.Source{
		ID:          "visionario",
		Title:       "Visionario and Cinema Centrale",
		Description: "New films at Visionario and Cinema Centrale in Udine, announced once per film.",
		Link:        "https://visionario.movie/",
		Lang:        "it",
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			list, err := p.HTML(films)
			if err != nil {
				return nil, err
			}
			var items []feed.Item
			for _, link := range list.Find(".type-films .entry-title a").EachIter() {
				id := strings.Trim(strings.TrimPrefix(link.AttrOr("href", ""), films), "/")
				item := film("visionario", id, text(link), films+id+"/")
				item.Old = p.First
				if !p.First && !p.Known(item.GUID) {
					item.Err = readVisionarioFilm(p, &item)
				}
				items = append(items, item)
			}
			return some(items)
		},
	}
}

func readVisionarioFilm(p *feed.Poll, item *feed.Item) error {
	page, err := p.HTML(item.Link)
	if err != nil {
		return err
	}
	// The cinema keeps inventing badges, but only this one is not for a film.
	if strings.Contains(strings.ToLower(text(page.Find(".primaVisione"))), "evento") {
		item.Old = true
		return nil
	}
	details := []string{opening.FindString(text(page.Find(".inizio")))}
	if details[0] == "" {
		return errors.New("its page has no opening date")
	}
	for _, info := range page.Find(".innerInfo").EachIter() {
		hall := strings.TrimPrefix(text(info), "Cinema ")
		if (hall == "Visionario" || hall == "Centrale") && !slices.Contains(details, hall) {
			details = append(details, hall)
		}
	}
	item.Body = feed.Text(strings.Join(details, ", "))
	return nil
}

// cittaFiera announces a film two weeks before its first screening. The cinema lists some
// films months ahead and moves their dates, so it reads those pages on every poll.
func cittaFiera() feed.Source {
	const site = "https://www.cine-cittafiera.com/"
	return feed.Source{
		ID:          "citta-fiera",
		Title:       "Cine Città Fiera",
		Description: "New films at Cine Città Fiera in Udine, announced once the first screening is within two weeks.",
		Link:        site + "programmazione/",
		Lang:        "it",
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			list, err := p.HTML(site)
			if err != nil {
				return nil, err
			}
			list.Find(".properties").Remove()
			limit := p.Now.AddDate(0, 0, 14).Format(time.DateOnly)
			seen := map[string]bool{}
			var items []feed.Item
			for _, link := range list.Find("a").EachIter() {
				id := filmID.FindStringSubmatch(link.AttrOr("href", ""))
				title := text(link)
				if id == nil || seen[id[1]] || title == "" || strings.EqualFold(title, "scopri di più") {
					continue
				}
				seen[id[1]] = true
				item := film("citta-fiera", id[1], title, site+"scheda-film/?id_pro="+id[1])
				if !p.Known(item.GUID) {
					var first string
					if first, item.Err = readCittaFieraFilm(p, &item); first > limit {
						continue
					}
				}
				items = append(items, item)
			}
			if len(seen) == 0 {
				return some(nil)
			}
			return items, nil
		},
	}
}

// readCittaFieraFilm returns the day of the first screening.
func readCittaFieraFilm(p *feed.Poll, item *feed.Item) (first string, err error) {
	page, err := p.HTML(item.Link)
	if err != nil {
		return "", err
	}
	for _, link := range page.Find("a").EachIter() {
		if day := screening.FindStringSubmatch(link.AttrOr("href", "")); day != nil && (first == "" || day[1] < first) {
			first = day[1]
		}
	}
	day, err := time.Parse(time.DateOnly, first)
	if err != nil {
		return "", errors.New("its page has no screening day")
	}
	details := []string{fmt.Sprintf("%d %s %d", day.Day(), months[day.Month()], day.Year())}
	for _, label := range []string{"Regista:", "Durata:"} {
		line := page.Find("strong").FilterFunction(func(_ int, s *goquery.Selection) bool { return text(s) == label }).First().Parent()
		if value := strings.TrimSpace(strings.TrimPrefix(text(line), label)); value != "" {
			details = append(details, value)
		}
	}
	item.Body = feed.Text(strings.Join(details, ", "))
	return first, nil
}
