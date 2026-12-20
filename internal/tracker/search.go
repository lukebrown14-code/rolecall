package tracker

import "github.com/lukebrown14-code/rolecall/internal/store"

// Group narrows Search all to one kind of Application.
type Group string

// The groups, in the order Search all lists them. Every Application is in just one.
const (
	GroupAll       Group = ""
	GroupLeads     Group = "Leads"
	GroupDrafts    Group = "Drafts"
	GroupPipeline  Group = "Pipeline"
	GroupDismissed Group = "Dismissed"
	GroupFiltered  Group = "Filtered"
)

// Groups is the groups after GroupAll.
func Groups() []Group {
	return []Group{GroupLeads, GroupDrafts, GroupPipeline, GroupDismissed, GroupFiltered}
}

// SearchAll is Search all's list: every Application whose company, title or person holds
// q.Search, on q's Track, in every Status (or one Group's). Each group keeps its own view's
// order unless q.Sort asks for another. q's Screen and View are not read.
func (x *Index) SearchAll(q Query, g Group) []store.Application {
	places := map[Group]struct {
		screen Screen
		view   View
	}{
		GroupLeads:     {Leads, ViewLeads},
		GroupDrafts:    {Drafts, ViewDrafts},
		GroupPipeline:  {Pipeline, ViewAll},
		GroupDismissed: {Leads, ViewDismissed},
		GroupFiltered:  {Leads, ViewFiltered},
	}
	groups := Groups()
	if g != GroupAll {
		groups = []Group{g}
	}
	q.People = true
	chosen := q.Sort
	q.Sort = SortDeadline
	var out []store.Application
	for _, group := range groups {
		at := places[group]
		q.Screen, q.View = at.screen, at.view
		out = append(out, x.viewOrder(q)...)
	}
	Reorder(out, func(a store.Application) store.Application { return a }, chosen, q.Env)
	return out
}
