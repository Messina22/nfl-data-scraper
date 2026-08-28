package sources

import (
	"fmt"
	"strings"

	"nfl-data-scraper/internal/models"
)

// Canonical league labels written onto GameSplits.League so the dashboard
// sport filter can group the same sport across publishers.
const (
	LeagueNFL   = "NFL"
	LeagueNCAAF = "NCAA Football"
)

type leagueResult struct {
	games []models.GameSplits
	err   error
	label string
}

// CanonicalLeague maps publisher-specific sport names onto the labels the
// dashboard groups on. Unknown values are returned trimmed, unchanged.
func CanonicalLeague(s string) string {
	raw := strings.TrimSpace(s)
	switch lettersOnly(raw) {
	case "ncaaf", "ncaafootball", "cfb", "collegefootball":
		return LeagueNCAAF
	default:
		return raw
	}
}

func lettersOnly(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func combineLeagueResults(source string, results []leagueResult) ([]models.GameSplits, error) {
	var out []models.GameSplits
	var errs []string
	for _, r := range results {
		out = append(out, r.games...)
		if r.err != nil {
			label := r.label
			if label == "" {
				label = "league"
			}
			errs = append(errs, label+": "+r.err.Error())
		}
	}
	if len(out) == 0 {
		if len(errs) > 0 {
			return nil, fmt.Errorf("no %s splits found (%s)", source, strings.Join(errs, "; "))
		}
		return nil, fmt.Errorf("no %s splits rows found", source)
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("partial %s collect (%s)", source, strings.Join(errs, "; "))
	}
	return out, nil
}
