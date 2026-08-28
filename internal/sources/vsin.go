package sources

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"nfl-data-scraper/internal/httpx"
	"nfl-data-scraper/internal/models"
)

// VSiN scrapes published sportsbook betting splits (handle % + bets %)
// for spread, total, and moneyline from data.vsin.com.
type VSiN struct {
	BookCode string
	BookName string
	client   *httpx.Client
}

func NewVSiN(bookCode, bookName string) *VSiN {
	return &VSiN{
		BookCode: bookCode,
		BookName: bookName,
		client:   httpx.New(45 * time.Second),
	}
}

func (v *VSiN) ID() string {
	return "vsin-" + strings.ToLower(v.BookCode)
}

func (v *VSiN) Name() string {
	return "VSiN (" + v.BookName + ")"
}

type vsinSport struct {
	Code   string
	League string
}

var vsinSports = []vsinSport{
	{Code: "NFL", League: LeagueNFL},
	{Code: "CFB", League: LeagueNCAAF},
}

func (v *VSiN) pageURL(sport string) string {
	if sport == "" {
		sport = "NFL"
	}
	q := url.Values{}
	q.Set("source", v.BookCode)
	q.Set("sport", sport)
	q.Set("display", "table")
	return "https://data.vsin.com/betting-splits/?" + q.Encode()
}

func (v *VSiN) Collect(ctx context.Context) ([]models.GameSplits, error) {
	results := make([]leagueResult, len(vsinSports))
	var wg sync.WaitGroup
	for i, sp := range vsinSports {
		wg.Add(1)
		go func(i int, sp vsinSport) {
			defer wg.Done()
			games, err := v.collectSport(ctx, sp)
			results[i] = leagueResult{games: games, err: err, label: sp.League}
		}(i, sp)
	}
	wg.Wait()
	return combineLeagueResults("VSiN "+v.BookName, results)
}

func (v *VSiN) collectSport(ctx context.Context, sp vsinSport) ([]models.GameSplits, error) {
	page := v.pageURL(sp.Code)
	body, finalURL, err := v.client.Get(ctx, page)
	if err != nil {
		return nil, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}

	now := time.Now().UTC()
	out := parseVSiNDocument(doc, now, finalURL, v.ID(), v.Name(), v.BookName, CanonicalLeague(sp.League))
	return out, nil
}

func parseVSiNDocument(doc *goquery.Document, now time.Time, finalURL, sourceID, sourceName, book, league string) []models.GameSplits {
	var out []models.GameSplits
	doc.Find("table.sp-table tbody").Each(func(_ int, tbody *goquery.Selection) {
		var pending *vsinRow
		tbody.Find("tr.sp-row").Each(func(_ int, row *goquery.Selection) {
			parsed := parseVSiNRow(row)
			if parsed.team == "" {
				return
			}
			if pending == nil {
				pending = &parsed
				return
			}
			away, home := *pending, parsed
			pending = nil
			if away.gameCode != "" && home.gameCode != "" && away.gameCode != home.gameCode {
				// Misaligned row; start a new pair from the current row.
				pending = &home
				return
			}
			gameCode := away.gameCode
			if gameCode == "" {
				gameCode = home.gameCode
			}
			gs := models.GameSplits{
				SourceID:   sourceID,
				SourceName: sourceName,
				Book:       book,
				League:     league,
				ExternalID: gameCode,
				AwayTeam:   away.team,
				HomeTeam:   home.team,
				FetchedAt:  now,
				URL:        finalURL,
				Markets: []models.MarketSplit{
					{
						Market: models.MarketSpread,
						Sides: []models.SideSplit{
							sideFrom(away.team, models.SideAway, away.spreadLine, away.spreadHandle, away.spreadBets, nil),
							sideFrom(home.team, models.SideHome, home.spreadLine, home.spreadHandle, home.spreadBets, nil),
						},
					},
					{
						Market: models.MarketTotal,
						Sides: []models.SideSplit{
							sideFrom("Over", models.SideOver, away.totalLine, away.totalHandle, away.totalBets, nil),
							sideFrom("Under", models.SideUnder, home.totalLine, home.totalHandle, home.totalBets, nil),
						},
					},
					{
						Market: models.MarketMoneyline,
						Sides: []models.SideSplit{
							sideFrom(away.team, models.SideAway, nil, away.mlHandle, away.mlBets, away.mlOdds),
							sideFrom(home.team, models.SideHome, nil, home.mlHandle, home.mlBets, home.mlOdds),
						},
					},
				},
			}
			if t := parseVSiNGameTime(gameCode); t != nil {
				gs.StartTime = t
			}
			out = append(out, gs)
		})
	})
	return out
}

type vsinRow struct {
	gameCode     string
	team         string
	spreadLine   *float64
	spreadHandle *float64
	spreadBets   *float64
	totalLine    *float64
	totalHandle  *float64
	totalBets    *float64
	mlOdds       *int
	mlHandle     *float64
	mlBets       *float64
}

func parseVSiNRow(sel *goquery.Selection) vsinRow {
	var r vsinRow
	if btn := sel.Find("button.sp-act-history"); btn.Length() > 0 {
		r.gameCode, _ = btn.Attr("data-gamecode")
	}
	if r.gameCode == "" {
		if btn := sel.Find("button[data-gamecode]").First(); btn.Length() > 0 {
			r.gameCode, _ = btn.Attr("data-gamecode")
		}
	}
	r.team = strings.TrimSpace(sel.Find("td.sp-cell-team").Text())
	cells := sel.Find("td")
	// Expected order:
	// 0 action, 1 team, 2 spread line, 3 spread handle, 4 spread bets,
	// 5 total line, 6 total handle, 7 total bets, 8 ml odds, 9 ml handle, 10 ml bets
	get := func(i int) string {
		if i >= cells.Length() {
			return ""
		}
		return strings.TrimSpace(cells.Eq(i).Text())
	}
	r.spreadLine = parseLine(get(2))
	r.spreadHandle = parsePct(get(3))
	r.spreadBets = parsePct(get(4))
	r.totalLine = parseLine(get(5))
	r.totalHandle = parsePct(get(6))
	r.totalBets = parsePct(get(7))
	r.mlOdds = parseAmericanOdds(get(8))
	r.mlHandle = parsePct(get(9))
	r.mlBets = parsePct(get(10))
	return r
}

func sideFrom(label string, side models.Side, line, money, bets *float64, odds *int) models.SideSplit {
	return models.SideSplit{
		Label:    label,
		Side:     side,
		Line:     line,
		Odds:     odds,
		BetPct:   bets,
		MoneyPct: money,
	}
}

func parsePct(s string) *float64 {
	s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
	if s == "" || s == "-" || s == "—" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &f
}

func parseLine(s string) *float64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, "½", ".5"))
	s = strings.TrimSpace(strings.ReplaceAll(s, "pk", "0"))
	s = strings.TrimSpace(strings.ReplaceAll(s, "PK", "0"))
	if s == "" || s == "-" || s == "—" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &f
}

func parseAmericanOdds(s string) *int {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" || s == "—" {
		return nil
	}
	s = strings.ReplaceAll(s, "−", "-")
	s = strings.ReplaceAll(s, ",", "")
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &n
}

// game codes look like 20260909NFL00061 or 20260827CFB00247 → date prefix
func parseVSiNGameTime(code string) *time.Time {
	if len(code) < 8 {
		return nil
	}
	t, err := time.Parse("20060102", code[:8])
	if err != nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}
