package market

import (
	"sort"
	"sync"
)

// DataSource names the Twelve Data REST endpoints used by `field` paths and
// related helpers. Field paths are "endpoint.rest.of.path"; the first segment
// is looked up here so a new fundamentals/news-style endpoint is registered once.
//
// Streaming ticks still come from feed.Worker; news polling uses the "news"
// (press_releases) source via Client.News / app/news.Worker.
type DataSource struct {
	// Name is the first segment of a field path (statistics, earnings, …).
	Name string
	// Description is for docs / OpenAPI.
	Description string
	// CreditCost is REST credits per call (Twelve Data = 1).
	CreditCost int
}

var (
	sourceMu sync.RWMutex
	sources  = map[string]DataSource{}
)

// RegisterDataSource adds an endpoint that FundamentalField / Fundamentals may hit.
func RegisterDataSource(src DataSource) {
	if src.Name == "" {
		panic("market: RegisterDataSource requires Name")
	}
	if src.CreditCost <= 0 {
		src.CreditCost = 1
	}
	sourceMu.Lock()
	sources[src.Name] = src
	sourceMu.Unlock()
}

// KnownDataSources returns sorted registered source names.
func KnownDataSources() []string {
	sourceMu.RLock()
	defer sourceMu.RUnlock()
	out := make([]string, 0, len(sources))
	for k := range sources {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// LookupDataSource returns a registered source.
func LookupDataSource(name string) (DataSource, bool) {
	sourceMu.RLock()
	defer sourceMu.RUnlock()
	s, ok := sources[name]
	return s, ok
}

func init() {
	RegisterDataSource(DataSource{Name: "statistics", Description: "Company statistics / valuations", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "earnings", Description: "Earnings history (surprise_prc, …)", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "income_statement", Description: "Income statement rows", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "balance_sheet", Description: "Balance sheet rows", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "cash_flow", Description: "Cash flow statement", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "profile", Description: "Company profile", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "dividends", Description: "Dividend history", CreditCost: 1})
	RegisterDataSource(DataSource{Name: "splits", Description: "Split history", CreditCost: 1})
	// Polled by app/news (not used as a field path today).
	RegisterDataSource(DataSource{Name: "press_releases", Description: "Company press releases (news alerts)", CreditCost: 1})
}
