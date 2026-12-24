package main

type queueAPIEntryView struct {
	queueEntryView
	Detached bool `json:"detached,omitempty"`
}

type queueAPIListView struct {
	Revision string              `json:"revision"`
	Chains   []queueChainView    `json:"chains"`
	Entries  []queueAPIEntryView `json:"entries"`
	ByName   map[string]any      `json:"by_name"`
	Issue    any                 `json:"issue"`
}

func queueAPIEntryViewOf(s *settings, q *queueState, id string) (queueAPIEntryView, bool) {
	view, found := queueEntryViewOf(s, q, id)
	if !found {
		return queueAPIEntryView{}, false
	}
	return queueAPIEntryView{queueEntryView: view, Detached: queueEntryIsDetached(s, id)}, true
}

func queueAPIView(s *settings, q *queueState) queueAPIListView {
	view := queueView(s, q)
	entries := make([]queueAPIEntryView, 0, len(view.Entries))
	for _, entry := range view.Entries {
		apiEntry, _ := queueAPIEntryViewOf(s, q, entry.ID)
		entries = append(entries, apiEntry)
	}
	return queueAPIListView{Revision: view.Revision, Chains: view.Chains, Entries: entries, ByName: view.ByName, Issue: view.Issue}
}
