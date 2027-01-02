# Rolecall desktop

**The design is Daybook**, approved by the owner on 2 January 2027. It ships in v1.0.

- [Specification](design/approved/daybook/DESIGN.md): layout, type, colour, components, behaviour and words
- [Tokens](design/approved/daybook/styles/tokens.css): the source of every colour, size and space. `app.css` holds a copy, and a test compares the two
- [Prototype](design/approved/daybook/index.html): every screen with fictional data. Match it, do not copy its code
- [Build plan](design/approved/daybook/docs/08-build-plan.md): the steps, and what must keep working

The [file contract](docs/reference/SCHEMA.md) stays in force over any design.

## What is built

| Step | Screens | State |
| --- | --- | --- |
| 1 | Colours, fonts, controls and the side menu (the spine) | Built |
| 2 | Today | Built |
| 3 | The record and the briefing | Built |
| 4 | Lists | Built |
| 5 | Leads and Search | Built |
| 6 | How it's going, and Compare | Built |
| 7 | Profile and Settings | Built |
| 8 | Help, first run, recovery, notices, adding a Lead and every dialog | Built |
| 9 | Merge in `v1` again, give anything new there its place in this design, then the full design review | Not yet |

The [layout before Daybook](docs/archive/desktop-design-before-daybook.md) is kept as a record.

[`design/app.cjs`](design/app.cjs) checks the running app in both themes. `design/review.cjs`, `design/check.cjs` and `design/components/` measure the layout before Daybook, so they no longer match the app.
