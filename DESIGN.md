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
| 4 | Lists | Not yet |
| 5 | Leads and Search | Not yet |
| 6 | How it's going, and Compare | Not yet |
| 7 | Profile and Settings | Not yet |
| 8 | Help, first run, recovery and notices | Not yet |
| 9 | Full design review | Not yet |

A screen marked "Not yet" wears the new colours and fonts on its [earlier layout](docs/archive/desktop-design-before-daybook.md). Until step 8, `app.css` maps the old token names to the new ones between its `legacy` markers. Each step removes the names it no longer needs.

Each Application is now a page of its own, so the lists no longer keep one open beside them. Two parts of the prototype's record wait:

- **The day it was sent**, in Record as applied. The store records a Status at the moment it is saved.
- **Close the search**, on an accepted offer. It comes with step 4, and Compare with step 6.

`design/app.cjs`, `design/review.cjs` and the captures in `design/components/` measure the earlier layout, so they fail during the redesign. Step 8 replaces them.
