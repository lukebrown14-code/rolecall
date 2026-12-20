package web

import "github.com/lukebrown14-code/rolecall/internal/store"

type selectionSource int

const (
	selectedDefault selectionSource = iota
	selectedRow
	selectedPacket
	selectedExpired
	selectedClosed
)

// selectRecord resolves an explicit choice before falling back to the first
// visible row. A ready packet can also appear as a deadline for the same role.
func (l listing) selectRecord(folder string, packet, board bool) (*store.Application, selectionSource) {
	if folder != "" {
		if packet {
			if app := listedApplication(l.ready, folder); app != nil {
				return app, selectedPacket
			}
		}
		if app := listedApplication(l.rows, folder); app != nil {
			return app, selectedRow
		}
		if app := listedApplication(l.expired, folder); app != nil {
			return app, selectedExpired
		}
		if app := listedApplication(l.closed, folder); app != nil {
			return app, selectedClosed
		}
	}
	switch {
	case len(l.rows) == 0:
		return nil, selectedDefault
	case board:
		return firstBoardCard(l.rows), selectedDefault
	default:
		return &l.rows[0].app, selectedDefault
	}
}

func listedApplication(rows []entry, folder string) *store.Application {
	for i := range rows {
		if rows[i].app.Folder == folder {
			return &rows[i].app
		}
	}
	return nil
}

func (a *app) movedNotice(apps []store.Application, wanted string) *paneNotice {
	for i := range apps {
		if apps[i].Folder == wanted {
			where := a.home(apps[i])
			return &paneNotice{Text: name(a.id(wanted), apps[i]) + " is no longer in this list · now in", Where: &where}
		}
	}
	return nil
}
