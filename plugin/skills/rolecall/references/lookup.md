# Look up Applications

Call `list_applications` with the requested filters. Use `query` for an employer or title,
`status` for a saved Status, `track` for a Track and `follow_up_due: true` for due follow-ups.
Use `get_application` with the returned ID for status history, Document progress or details.
Use `read_application_file` only when the Owner asks for content or it explains the answer.
Ask which Application the Owner means when several match. A lookup changes nothing.

For “this week” or another date range, call `list_applications` without
`follow_up_due: true` (that filter is for today). Inspect each returned `follow_up`.
Use `due_on` to include actionable follow-ups already overdue or scheduled through
the end of the requested week. List Applications whose `held_by` next step puts them
on hold separately if relevant. Report the timing and reason, and do not draft a
message unless the Owner asks for one.
