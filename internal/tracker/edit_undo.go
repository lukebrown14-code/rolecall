package tracker

import (
	"context"
	"errors"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// editUndo takes back one saved Edit: meta.yml, and jd.md when it was replaced, as they were
// before it and as it left them.
type editUndo struct{ before, after store.EditFiles }

// SaveEdit saves an Edit of the Application in folder, and can be undone. With the Session
// and the Workspace lock held, decide is given the Store to read through and returns the
// plan to write, or nil to write nothing; it must not write. wrote says something was
// written, which an error can follow when only part of the plan went in: Undo then takes
// back that part.
func (s *Session) SaveEdit(ctx context.Context, folder string, decide func(tx *store.Store) *EditPlan) (wrote bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.store.Exclusively(ctx, func(tx *store.Store) error {
		plan := decide(tx)
		if plan == nil || plan.Empty() {
			return nil
		}
		jd := plan.Ad != nil
		before, err := tx.ReadEditFiles(folder, jd)
		if err != nil {
			return err
		}
		applied := plan.Apply(tx, folder)
		after, err := tx.ReadEditFiles(folder, jd)
		if err != nil {
			// What was written cannot be told, so it is not offered to undo.
			return errors.Join(applied, err)
		}
		if jd {
			// Undo holds only what Rolecall wrote. What jd.md has now can be another program's.
			ad := plan.adBytes()
			if applied == nil || store.Made(applied) || after.Same(after.WithJD(ad)) {
				after = after.WithJD(ad)
			} else {
				before, after = before.WithoutJD(), after.WithoutJD()
			}
		}
		if !after.Same(before) {
			wrote = true
			s.pushKeeping(undoEntry{folder: folder, edit: &editUndo{before: before, after: after}})
		}
		return applied
	})
	return wrote, err
}

// undoEdit puts back the files an Edit changed. Its Application is known to be there.
func (s *Session) undoEdit(tx *store.Store, e *undoEntry) (Undone, error) {
	u := Undone{Folder: e.folder, Edit: true}
	err := tx.PutEditBack(e.folder, e.edit.before, e.edit.after)
	var changed *store.EditChangedError
	if errors.As(err, &changed) {
		u.Changed, u.ChangedFile = true, changed.File
		return u, nil
	}
	u.Wrote = err == nil || store.Made(err)
	return u, err
}
