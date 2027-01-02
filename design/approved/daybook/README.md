# Daybook, refined

**Design approved by the owner on 2 January 2027. Not built.** The app still follows [the DESIGN.md at the root](../../../DESIGN.md) until the first step of the [build plan](docs/08-build-plan.md) replaces it.

## Open it

```sh
design/approved/daybook/run.sh
```

Then open the address it prints. It needs only Python 3. Add a port if 4700 is in use: `run.sh 4710`.

| | |
| --- | --- |
| [index.html](index.html) | The whole app, on made-up data. Reload to reset |
| [DESIGN.md](DESIGN.md) | The specification, approved |
| [design-system/index.html](design-system/index.html) | Every part, live |
| [docs/](docs/) | Direction, ideas, synthesis, rounds, scorecard, coverage, open decisions |

## Try other conditions

Add these to the address, before the `#`.

| Add | Shows |
| --- | --- |
| `?scenario=new`, `light`, `heavy`, `messy` | First day; a few records; 410 records; missing and very long data |
| `?theme=dark`, `?text=120` | Dark; larger text |
| `?now=15:00` | Later the same day, after the interview |
| `?client=none` | No AI client |
| `?save=full`, `locked`, `readonly` | A save that fails, waits, or is refused |

## Check it

With `run.sh` running and Playwright installed (set `PLAYWRIGHT` to its folder if it is not global):

```sh
node tools/tasks.cjs     # the 14 tasks from the brief
node tools/flows.cjs     # 24 behaviours
node tools/options.cjs   # pictures of the Leads summary, AI pages and paging
node tools/gaps.cjs      # what the app does that the prototype once left out
node tools/profile.cjs   # Profile
node tools/quality.cjs   # contrast, names, sizes and overflow
node tools/capture.cjs   # retake the 29 comparison pictures
node tools/states.cjs    # retake the 14 states
```
