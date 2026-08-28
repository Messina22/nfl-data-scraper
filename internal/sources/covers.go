package sources

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"nfl-data-scraper/internal/httpx"
	"nfl-data-scraper/internal/models"
)

// CoversConsensus scrapes Covers contest consensus / public-money pages.
// These figures reflect Covers contestant picks (reported consensus), which
// is a different population than sportsbook handle, but is a commonly cited source.
type CoversConsensus struct {
	client *httpx.Client
}

func NewCoversConsensus() *CoversConsensus {
	return &CoversConsensus{client: httpx.New(45 * time.Second)}
}

func (c *CoversConsensus) ID() string   { return "covers-consensus" }
func (c *CoversConsensus) Name() string { return "Covers Consensus" }

type coversLeague struct {
	Slug   string
	League string
}

var coversLeagues = []coversLeague{
	{Slug: "nfl", League: LeagueNFL},
	{Slug: "ncaaf", League: LeagueNCAAF},
}

func coversURL(slug string) string {
	return "https://contests.covers.com/consensus/topconsensus/" + slug + "/overall"
}

func (c *CoversConsensus) Collect(ctx context.Context) ([]models.GameSplits, error) {
	results := make([]leagueResult, len(coversLeagues))
	var wg sync.WaitGroup
	for i, lg := range coversLeagues {
		wg.Add(1)
		go func(i int, lg coversLeague) {
			defer wg.Done()
			games, err := c.collectLeague(ctx, lg)
			results[i] = leagueResult{games: games, err: err, label: lg.League}
		}(i, lg)
	}
	wg.Wait()
	return combineLeagueResults("Covers Consensus", results)
}

func (c *CoversConsensus) collectLeague(ctx context.Context, lg coversLeague) ([]models.GameSplits, error) {
	page := coversURL(lg.Slug)
	body, finalURL, err := c.client.Get(ctx, page)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse covers html: %w", err)
	}
	now := time.Now().UTC()
	out := parseCoversDocument(doc, now, finalURL, c.ID(), c.Name(), CanonicalLeague(lg.League))
	return out, nil
}

func parseCoversDocument(doc *goquery.Document, now time.Time, pageURL, id, name, league string) []models.GameSplits {
	var out []models.GameSplits
	doc.Find("tr").Each(func(_ int, s *goquery.Selection) {
		if s.Find(".covers-CoversConsensus-table--matchupColumn").Length() == 0 {
			return
		}
		if g, ok := parseCoversTableRow(s, now, pageURL, id, name, league); ok {
			out = append(out, g)
		}
	})
	if len(out) > 0 {
		return out
	}
	doc.Find(".covers-CoversConsensusDetails-gameBox, .covers-CoversConsensus-gameBox, .cmg_game_data").Each(func(_ int, s *goquery.Selection) {
		if g, ok := parseCoversGameBox(s, now, pageURL, id, name, league); ok {
			out = append(out, g)
		}
	})
	return out
}

func parseCoversTableRow(s *goquery.Selection, now time.Time, pageURL, id, name, league string) (models.GameSplits, bool) {
	away := coversTeamName(s.Find(".covers-CoversConsensus-table--teamBlock").First())
	home := coversTeamName(s.Find(".covers-CoversConsensus-table--teamBlock2").First())
	if away == "" || home == "" {
		return models.GameSplits{}, false
	}
	var pcts []float64
	s.Find(".covers-CoversConsensus-consensusTable--low, .covers-CoversConsensus-consensusTable--high").Each(func(_ int, n *goquery.Selection) {
		if p := parsePct(strings.TrimSpace(n.Text())); p != nil {
			pcts = append(pcts, *p)
		}
	})
	if len(pcts) < 2 {
		pcts = leafPercents(s)
	}
	if len(pcts) < 2 {
		return models.GameSplits{}, false
	}
	awayPct, homePct := pcts[0], pcts[1]
	if awayPct+homePct < 95 || awayPct+homePct > 105 {
		return models.GameSplits{}, false
	}
	gs := models.GameSplits{
		SourceID:   id,
		SourceName: name,
		Book:       "Covers Contest Consensus",
		League:     league,
		AwayTeam:   away,
		HomeTeam:   home,
		FetchedAt:  now,
		URL:        pageURL,
		Markets: []models.MarketSplit{{
			Market: models.MarketSpread,
			Sides: []models.SideSplit{
				{Label: away, Side: models.SideAway, BetPct: &awayPct},
				{Label: home, Side: models.SideHome, BetPct: &homePct},
			},
		}},
	}
	if t := parseCoversGameTime(coversRowDateText(s), now); t != nil {
		gs.StartTime = t
	}
	return gs, true
}

func coversTeamName(block *goquery.Selection) string {
	if block == nil || block.Length() == 0 {
		return ""
	}
	alt := strings.TrimSpace(block.Find("img").AttrOr("alt", ""))
	alt = strings.TrimSuffix(alt, " Picks")
	alt = strings.TrimSuffix(alt, " picks")
	if alt != "" {
		return compactSpace(alt)
	}
	if title := strings.TrimSpace(block.Find("a").AttrOr("title", "")); title != "" {
		return compactSpace(title)
	}
	return compactSpace(block.Find("a").First().Text())
}

func coversRowDateText(s *goquery.Selection) string {
	// Date lives in the td immediately after the matchup column.
	matchup := s.Find("td.covers-CoversConsensus-table--matchupColumn").First()
	if matchup.Length() == 0 {
		return ""
	}
	dateCell := matchup.Next()
	dateCell.Find("br").ReplaceWithHtml(" ")
	return compactSpace(dateCell.Text())
}

func parseCoversGameTime(s string, now time.Time) *time.Time {
	s = compactSpace(s)
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "ET", "")
	s = strings.ReplaceAll(s, "et", "")
	s = compactSpace(s)
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		loc = time.FixedZone("ET", -5*3600)
	}
	nowET := now.In(loc)
	layouts := []string{
		"Mon. Jan 2 3:04 pm",
		"Mon. Jan 2 3:04pm",
		"Mon. Jan 2 03:04 pm",
		"Mon. Jan 2 3:04 PM",
		"Mon Jan 2 3:04 pm",
	}
	for _, layout := range layouts {
		t, err := time.ParseInLocation(layout, s, loc)
		if err != nil {
			continue
		}
		t = t.AddDate(nowET.Year(), 0, 0)
		if nowET.Sub(t) > 14*24*time.Hour {
			t = t.AddDate(1, 0, 0)
		}
		if t.Sub(nowET) > 320*24*time.Hour {
			t = t.AddDate(-1, 0, 0)
		}
		utc := t.UTC()
		return &utc
	}
	return nil
}

func parseCoversGameBox(s *goquery.Selection, now time.Time, pageURL, id, name, league string) (models.GameSplits, bool) {
	teams := s.Find(".covers-CoversConsensusDetails-teamName, .team-name, .covers-CoversConsensus-team")
	pcts := leafPercents(s)
	if teams.Length() < 2 || len(pcts) < 2 {
		return models.GameSplits{}, false
	}
	away := strings.TrimSpace(teams.Eq(0).Text())
	home := strings.TrimSpace(teams.Eq(1).Text())
	if away == "" || home == "" {
		return models.GameSplits{}, false
	}
	awayPct, homePct := pcts[0], pcts[1]
	// Consensus sides should roughly form a whole; reject obvious nested-text dupes (e.g. 62/62).
	if awayPct+homePct < 95 || awayPct+homePct > 105 {
		return models.GameSplits{}, false
	}
	if league == "" {
		league = LeagueNFL
	}
	return models.GameSplits{
		SourceID:   id,
		SourceName: name,
		Book:       "Covers Contest Consensus",
		League:     league,
		AwayTeam:   away,
		HomeTeam:   home,
		FetchedAt:  now,
		URL:        pageURL,
		Markets: []models.MarketSplit{{
			Market: models.MarketSpread,
			Sides: []models.SideSplit{
				{Label: away, Side: models.SideAway, BetPct: &awayPct},
				{Label: home, Side: models.SideHome, BetPct: &homePct},
			},
		}},
	}, true
}

// leafPercents collects percentage values from leaf elements only.
// Using .Text() on ancestors double-counts nested markup like <div>62%<span>62%</span></div>.
func leafPercents(s *goquery.Selection) []float64 {
	var pcts []float64
	s.Find("*").Each(func(_ int, n *goquery.Selection) {
		if n.Children().Length() > 0 {
			return
		}
		t := strings.TrimSpace(n.Text())
		if strings.HasSuffix(t, "%") && len(t) <= 5 {
			if p := parsePct(t); p != nil {
				pcts = append(pcts, *p)
			}
		}
	})
	return pcts
}
