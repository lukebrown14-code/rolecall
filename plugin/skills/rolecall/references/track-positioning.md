# Explore Tracks and positioning

Read `rolecall://profile` for professional facts and `list_tracks` for existing
Tracks, titles and search terms. Use the Owner's stated interests to choose
directions worth exploring. Ask about uncertain evidence where the answer would
change your proposal.

Present each suggestion as a separate choice. Show the new or existing Track,
related titles and aliases, example search terms, the Profile evidence behind
the direction, and any gaps or uncertainty. Propose emphasis, tone and
restrictions for presenting those same facts. For an existing Track, read
`get_track_positioning` and show any changes to its current positioning.

Keep proposals in the conversation until the Owner explicitly approves them.
For each approved suggestion, call `apply_track_suggestion` with the reviewed
role family and full positioning, including its revision. Set `create_track`
only when the Owner approved a new Track. Skip declined or undecided proposals.
If a revision changed, read the current settings and show the revised proposal
before writing. Report what was saved.

For an explicit manual positioning edit, read `get_track_positioning`, carry
forward any fields the Owner did not ask to change, and save the complete result
with `save_track_positioning`. The Owner can also use Settings → Tracks →
the Track → How to present you in Desktop. Treat these fields as presentation guidance for
one Track. Keep the shared Profile factual and follow its rules on using evidence.
