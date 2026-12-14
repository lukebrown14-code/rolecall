package sweep

// Which Sources a Sweep fetches and which the Owner searches by hand: the source plan of
// plugin/scripts/sweep.py and the manual-search records of manualsweep.py.

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// platformDefaults are the registered platforms and the boards swept when workspace.json
// has no `sources`, in the order a Sweep reads them.
var platformDefaults = []struct {
	name    string
	targets []string
}{
	{"greenhouse", Greenhouse},
	{"ashby", Ashby},
	{"lever", Lever},
	{"smartrecruiters", SmartRecruiters},
	{platformMichaelPage, MichaelPage},
}

// PlatformNames are the platforms a Sweep can read.
func PlatformNames() []string {
	out := make([]string, len(platformDefaults))
	for i, p := range platformDefaults {
		out[i] = p.name
	}
	return out
}

func isPlatform(name string) bool { return slices.Contains(PlatformNames(), name) }

// planned is one platform's boards to fetch.
type planned struct {
	platform string
	targets  []string
}

// sourcePlan is what the Sweep fetches: the enabled api Sources of `sources`, which wholly
// replace the defaults, else the defaults extended by the catalogue's additional_sources.
func sourcePlan(settings store.SweepSettings, roles *catalogue) []planned {
	var out []planned
	add := func(platform string, targets []string) {
		i := slices.IndexFunc(out, func(p planned) bool { return p.platform == platform })
		if i < 0 {
			out, i = append(out, planned{platform: platform}), len(out)
		}
		for _, target := range targets {
			if !slices.Contains(out[i].targets, target) {
				out[i].targets = append(out[i].targets, target)
			}
		}
	}
	if settings.SourcesSet {
		for _, src := range settings.Sources {
			if src.Type == store.SourceAPI && src.On() {
				add(src.Platform, src.Targets)
			}
		}
		return out
	}
	for _, p := range platformDefaults {
		add(p.name, p.targets)
		if roles != nil {
			add(p.name, roles.additional[p.name])
		}
	}
	return out
}

// SearchLink is a manual Source's search page for one Place of the Search area.
type SearchLink struct {
	Place, URL string
}

// ManualSource is a Source the Sweep cannot fetch, for the Owner or Harness to search.
type ManualSource struct {
	store.RegistrySource
	// Searched is the latest day (YYYY-MM-DD) it was searched by hand, or "".
	Searched    string
	SearchLinks []SearchLink
}

// manualSources are the registry's browser and manual entries, then the catalogue's older
// free-text ones; with neither, Seek and LinkedIn, which refuse any fetch.
func manualSources(settings store.SweepSettings, roles *catalogue, runs [][]byte) []ManualSource {
	var out []ManualSource
	for _, src := range settings.Sources {
		if src.Type != store.SourceAPI {
			out = append(out, ManualSource{RegistrySource: src})
		}
	}
	byHand := func(name, kind, access string) ManualSource {
		return ManualSource{RegistrySource: store.RegistrySource{Source: store.Source{Name: name, Type: kind, Access: access}}}
	}
	if roles != nil {
		for _, name := range roles.manual {
			out = append(out, byHand(name, store.SourceManual, store.AccessUnknown))
		}
	}
	if len(out) == 0 {
		out = []ManualSource{byHand("Seek", store.SourceBrowser, "403"), byHand("LinkedIn", store.SourceBrowser, "403")}
	}
	swept := lastSwept(runs)
	for i := range out {
		out[i].Searched = max(out[i].LastSwept, swept[strings.ToLower(out[i].Name)])
		if out[i].SearchURL == "" {
			continue
		}
		for _, place := range settings.Places {
			place = strings.TrimSpace(place)
			out[i].SearchLinks = append(out[i].SearchLinks, SearchLink{Place: place, URL: searchLink(out[i].SearchURL, place)})
		}
	}
	return out
}

// searchLink fills a search page template with a Place, percent-encoding everything but
// the unreserved characters, as Python's quote(safe="") does.
func searchLink(template, place string) string {
	const hex = "0123456789ABCDEF"
	var encoded strings.Builder
	for _, b := range []byte(place) {
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9', strings.IndexByte("_.-~", b) >= 0:
			encoded.WriteByte(b)
		default:
			encoded.Write([]byte{'%', hex[b>>4], hex[b&0x0f]})
		}
	}
	return strings.ReplaceAll(template, "{location}", encoded.String())
}

// lastSwept is the latest successful search day per Source name, lower case, from the
// recorded runs. A damaged record is skipped whole.
func lastSwept(runs [][]byte) map[string]string {
	dates := map[string]string{}
	for _, data := range runs {
		var run struct {
			Date    string `json:"date"`
			Results []struct {
				Source *string `json:"source"`
				Status *string `json:"status"`
			} `json:"results"`
		}
		if json.Unmarshal(data, &run) != nil || run.Results == nil {
			continue
		}
		day, err := time.Parse("2006-1-2", run.Date)
		if err != nil {
			continue
		}
		var searched []string
		whole := true
		for _, r := range run.Results {
			switch {
			case r.Status == nil || (*r.Status == "searched" && r.Source == nil):
				whole = false
			case *r.Status == "searched":
				searched = append(searched, strings.ToLower(*r.Source))
			}
		}
		if !whole {
			continue
		}
		for _, name := range searched {
			dates[name] = max(dates[name], day.Format(time.DateOnly))
		}
	}
	return dates
}
