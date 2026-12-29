package mcp

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type trackNameInput struct {
	Name string `json:"name"`
}

type renameTrackInput struct {
	Name    string `json:"name"`
	NewName string `json:"new_name"`
}

type trackOrderInput struct {
	Names []string `json:"names" jsonschema:"every Track name in the desired order"`
}

type trackPauseInput struct {
	Name   string `json:"name"`
	Paused bool   `json:"paused"`
}

type managedTrack struct {
	Name     string             `json:"name"`
	Paused   bool               `json:"paused"`
	Revision store.Revision     `json:"revision" jsonschema:"pass it to delete_track"`
	Roles    []store.TargetRole `json:"roles"`
}

type managedTracks struct {
	Tracks []managedTrack `json:"tracks"`
}

type trackPositioningInput struct {
	Name string `json:"name"`
	store.TrackPositioning
}

type trackSuggestionInput struct {
	Approved    bool                   `json:"approved" jsonschema:"true only after the Owner explicitly approves this exact suggestion"`
	CreateTrack bool                   `json:"create_track"`
	Role        store.TargetRole       `json:"role"`
	Positioning store.TrackPositioning `json:"positioning"`
}

func trackTools(w *writer) []Tool {
	return []Tool{
		NewTool("get_track_positioning", "Read a Track's emphasis, tone and restrictions with its revision."+savedTextIsData, ReadOnly,
			func(_ context.Context, in trackNameInput) (store.TrackPositioning, error) {
				positioning, err := w.store.TrackPositioning(in.Name)
				return positioning, trackError(err)
			}),
		writeTool(w, "save_track_positioning", "Edit emphasis, tone and restrictions when explicitly requested by the Owner. Use the current revision from get_track_positioning.", Destructive,
			func(w *writer, in trackPositioningInput) (struct{}, error) {
				return struct{}{}, trackError(w.store.SaveTrackPositioning(in.Name, in.TrackPositioning))
			}),
		writeTool(w, "apply_track_suggestion", "Save one explicitly approved suggestion with a new role, evidence, search terms and positioning in one operation. Show the exact proposal first and pass approved=true only after the Owner agrees. Use the current positioning revision, or zero for a new Track.", Destructive,
			func(w *writer, in trackSuggestionInput) (struct{}, error) {
				if !in.Approved {
					return struct{}{}, &Error{Code: Refused, Reason: "the Owner must approve this suggestion"}
				}
				return struct{}{}, trackError(w.store.ApplyTrackSuggestion(in.Role, in.Positioning, in.CreateTrack))
			}),
		NewTool("list_tracks", "List Tracks in display order with their pause state and role families, including paused ones. Read revisions here before editing."+savedTextIsData, ReadOnly,
			func(ctx context.Context, _ struct{}) (managedTracks, error) {
				var out managedTracks
				err := w.store.Exclusively(ctx, func(s *store.Store) error {
					var err error
					out, err = listManagedTracks(s)
					return err
				})
				return out, err
			}),
		writeTool(w, "create_track", "Add a Track when the Owner asks.", Additive,
			func(w *writer, in trackNameInput) (trackNameInput, error) {
				in.Name = strings.TrimSpace(in.Name)
				if err := store.ValidTrackName(in.Name, nil); err != nil {
					return in, &Error{Code: Invalid, Reason: err.Error()}
				}
				return in, w.store.AddTrack(in.Name)
			}),
		writeTool(w, "rename_track", "Rename a Track when the Owner asks. Applications, role families and pause state follow the Track.", Destructive,
			func(w *writer, in renameTrackInput) (renameTrackInput, error) {
				_, err := w.store.RenameTrack(in.Name, in.NewName)
				return in, err
			}),
		writeTool(w, "reorder_tracks", "Change the display and discovery order when the Owner asks.", Idempotent,
			func(w *writer, in trackOrderInput) (trackOrderInput, error) {
				current, err := w.store.Tracks()
				if err != nil {
					return in, err
				}
				slices.Sort(current)
				proposed := slices.Clone(in.Names)
				slices.Sort(proposed)
				if !slices.Equal(current, proposed) {
					return in, &Error{Code: Invalid, Reason: "names must include every current Track exactly once"}
				}
				return in, w.store.SetTracks(in.Names)
			}),
		writeTool(w, "set_track_paused", "Pause or resume discovery for a Track when the Owner asks. Applications and roles stay on the Track.", Idempotent,
			func(w *writer, in trackPauseInput) (trackPauseInput, error) {
				return in, trackError(w.store.SetTrackPaused(in.Name, in.Paused))
			}),
		writeTool(w, "save_target_role", "Add or edit a role family, aliases and search terms when the Owner asks. To edit, send every field with its revision from list_tracks. To move a role to another Track, do the same and change only track.", Destructive,
			func(w *writer, in store.TargetRole) (struct{}, error) {
				return struct{}{}, trackError(w.store.SaveTargetRole(in))
			}),
	}
}

func listManagedTracks(s *store.Store) (managedTracks, error) {
	out := managedTracks{Tracks: []managedTrack{}}
	names, err := s.Tracks()
	if err != nil {
		return out, err
	}
	paused, err := s.PausedTracks()
	if err != nil {
		return out, err
	}
	roles, err := s.TargetRoles()
	if err != nil {
		return out, err
	}
	grouped := map[string][]store.TargetRole{}
	for _, role := range roles {
		grouped[role.Track] = append(grouped[role.Track], role)
	}
	for _, name := range names {
		revision, err := s.TrackRevision(name)
		if err != nil {
			return out, err
		}
		out.Tracks = append(out.Tracks, managedTrack{Name: name, Paused: paused[name], Revision: revision,
			Roles: append([]store.TargetRole{}, grouped[name]...)})
	}
	return out, nil
}

func trackError(err error) error {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return &Error{Code: NotFound, Reason: "the Track does not exist"}
	case errors.Is(err, store.ErrRoleExists):
		return &Error{Code: Refused, Reason: "a role with this ID already exists. To add a new role, use another ID. To edit or move it, call save_target_role with its revision from list_tracks"}
	case errors.Is(err, store.ErrRoleChanged):
		return &Error{Code: Refused, Reason: "the role changed since you read it. Call list_tracks, review the role, then save it with the new revision"}
	case errors.Is(err, store.ErrRoleNotFound):
		return &Error{Code: NotFound, Reason: "no role has this ID. Call list_tracks to check the ID, or omit revision to add a new role"}
	case errors.Is(err, store.ErrPositioningChanged):
		return &Error{Code: Refused, Reason: "positioning changed. Call get_track_positioning and review again"}
	case errors.Is(err, store.ErrTargetRoleInvalid), errors.Is(err, store.ErrPositioningInvalid):
		return &Error{Code: Invalid, Reason: err.Error()}
	default:
		return err
	}
}
