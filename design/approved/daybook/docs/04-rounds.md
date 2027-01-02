# Refinement rounds

Four rounds. After each one I ran the prototype, looked at the screenshots, ran the 14 tasks and the behaviour checks, and picked the weakest areas for the next.

| | Start (B) | Round 1 | Round 2 | Round 3 | Round 4 |
| --- | --- | --- | --- | --- | --- |
| Aim | | Structure, usability | Visual craft | Character, interaction | Faults found at full size |
| Tasks passed | 14 of 14 | 14 of 14 | not run | 14 of 14 | 14 of 14 |
| Steps, all tasks | 37 | 38 | not run | 38 | 38 |
| Behaviour checks | none | 19 of 19 | not run | 19 of 19 | 19 of 19 |
| Quality faults, 42 screens × 8 conditions | not measured this way | not run | 0 after fixes | 0 | 0 |

The checks are scripts written and run by the designer. They prove that things work and fit. **They do not prove that people find them easy.**

## Round 1: structure and usability

**Weakest before:** rows moved under the pointer, so a double-click recorded two companies. Lists lost their place. Follow-ups never ended.

| Change | Why it helps |
| --- | --- |
| Calendar bar removed, with nothing in its place | You asked. Today's first entry moves up into the space |
| Finished rows stay, with a tick and Undo | No wrong record from a second click |
| Back restores list, filter, scroll and focus | Reading ten records no longer means finding your place ten times |
| Shortlist and Dismiss fixed at the foot of the Leads reader | They no longer scroll away while you read the ad |
| Remind me later; No reply, close it | A follow-up can end |
| Invitation in one dialog | Status, day and place together |
| Escape asks before discarding | Typing is not lost |
| Saves can fail, wait, or be refused | The failure is designed, and can be tried from Help |
| Works with no AI client | No prompt to copy when there is nowhere to paste it |
| Keycaps, single-letter keys and palette removed | An accepted decision ruled them out |

**Found by looking:** at 640 px the main action in Waiting to hear was off the screen. Fixed.

## Round 2: visual craft

**Weakest before:** too many near-identical sizes, 11 px text, two meanings for yellow, dropdowns with no arrow.

- One type scale, one spacing scale, three corner sizes, in a token file.
- One grammar for rows: hover, current, ticked and focus each look different.
- Status as a coloured word, not a pill. Fit as a word, not four bars.
- Red only for a passed date or an error. An offer no longer looks like a fault.
- Forms, dialogs, menus and tables redrawn. Dark theme rebuilt.

**Found by looking:** heavy underlines in the day's sentence, two labels colliding on How it's going, and contract pay overlapping its neighbour. Fixed.

## Round 3: character and interaction

**Weakest before:** without the calendar bar, the page had lost its signature.

- The double margin line, on Today, a record's dates, the briefing, first run and loading.
- The slanted highlighter stroke, cut at the angle of the mark. It wipes across only when it moves.
- Days, not steps, set the spacing of a record's timeline. A closed record ends in a double line.
- The tick draws once.
- The briefing prints on one A4 page, with the date and the full file names.

**Found by looking:** the printed page still said "in 4 h 50 min", showed tick boxes, and ran to two pages. Fixed. Hidden answers now print.

## Round 4: faults found at full size

The score after round 3 was below 9, so I inspected all 29 comparison screens and 14 states at full size.

| Fault | Fix |
| --- | --- |
| Leads wrapped short company names while Pay had spare room | Columns rebalanced. "Nightjar Observatory" now fits on one line |
| "This week" on Today used a different left edge for names | Every name now starts at the margin line |
| Five yellow chips on Compare diluted the highlighter | Ink outline and a tick |
| The pay scale did not say its range | "$130k to $200k" in the row head |
| The offer's own scale sat lower than the rest | Same height, note below |
| The recovery page still showed working navigation and counts | Only the name |
| The follow-up menu had stray lines and tall rows | Fixed |
| Backup link split over two lines; file names looked like links | Fixed |

**One regression, caught:** the new backup link was only 18 px high, which the check reported on 37 screens. It is now 24 px.

## After your first look

You disliked the panel on the right of Leads, and asked for three changes.

| You asked for | What changed |
| --- | --- |
| Different ways to show a quick summary of the job | The panel is gone. Four working versions: opens in the row, always visible, one at a time, and above the list. **You chose the one that opens in the row**; the others are out of the prototype, and their pictures are in `screenshots/options` |
| A section for what the AI uses | Profile and Settings each end with "What your AI uses". It says you can skip it, and it is folded when no AI client is connected |
| No list longer than 20 | Leads, every applications list, search results and reusable answers turn pages. Ticks last across pages, and Back returns to the same page |

The score has not been changed for this work.

## After the independent review

Three reviewers and I reviewed it on 31 December 2026. They found 26 things. You asked for all of them to be fixed.

| Group | What changed |
| --- | --- |
| Broken | A job typed in by hand now works to the end, without an AI client |
| Lists | The date, the double line and the role lead every list. Facts fold under the role when the window is narrow or the text is large |
| Endings | A rejection takes three clicks. An offer reply starts with nothing chosen. A closed job stops asking. Accepting shows what is still open |
| Finding and comparing | Search takes words in any order and turns pages. Compare keeps names in view and draws a line at your reply date |
| Yellow | Only "here" and "next" |
| How it's going | Sentences first, one chart, figures behind a click |
| Faster | Add a job in one line. Go through follow-ups one at a time |

**Held:** where career history belongs (R-24). You said you would decide that after the build.

**One regression, caught:** the new fixed action column covered the open row menu. The old check looked only at the last item in the menu; it now checks every one.

## After the second review

It scored 7.40, with one broken view and five significant faults. You asked for those six and the record header.

| Finding | What changed |
| --- | --- |
| R-27 Names over reasons in Filtered | "Why" moves under the role in all but the widest windows |
| R-28 Lost keyboard place | Focus returns to the menu, the row's Undo, or the next row |
| R-29 Stale lines on Today | Finished rows are written from the Status now |
| R-30 Offer missing from the first screen | It is in the sentence, and first on the right |
| R-31 Second click, wrong company | Finished rows stay where they were on Waiting to hear |
| R-03 Large text, narrowest window | The action goes under the role |
| R-35 Record header | One date that matters, beside the double line |

A new reviewer then checked only those changes. Six held. The record header could be wrong: after an interview it still said "22 days, silent". That and the reviewer's eight smaller points (N-01 to N-09) are fixed. Nobody independent has checked those last fixes.

## After the third review

It scored 7.38, with no broken view and seven significant faults. You asked for everything to be fixed, including the older points left open.

| Group | What changed |
| --- | --- |
| False facts | An offer no longer borrows an interview's date. Closing silent jobs no longer says "They said no" |
| Silence | "No reply. Close it" in the round and the bulk bar, a "Silent for" filter, and one follow-up count everywhere |
| The interview itself | The briefing stays up for 90 minutes after the start |
| Accepting | Today stops chasing. "Close the search" ends the rest in one step |
| Gaps | Search and the links on How it's going now find them |
| Layout | The margin line stays put between pages. The Role column keeps its room. Bands end together at 1920 px |
| Identity | A sentence with the answer opens each list. The double line runs through dialogs and empty pages |
| Keyboard | Columns, Compare and "They said no" keep or set focus properly |

**Found by looking, after the checks passed:** at 1280 px with 120% text, a button covered a company name on Today. At 640 px the weekly chart ran off the edge. Both are fixed and now have a check.

**Not checked by anyone independent:** all of these fixes. R-24 is still held for after the build.

## After you looked at Settings

| Page | What changed |
| --- | --- |
| Ads to skip | "Warn before an ad expires" moved to Reminders, as it marks Leads with or without AI. It still needs the age limit, so it links to it |
| About your AI | The menu and the page now share this name, in Settings and Profile |
| Connect your AI | Was "Connect it" |
| Reminders | Narrower choices, and each alert says what it is for. The choices now match the app's own |

## After you looked at Profile

The prototype could not do some things today's app can, and the coverage checklist wrongly said it could. No reviewer caught it.

| Fault | What changed |
| --- | --- |
| Projects, Project notes and Education could not be changed | Add, edit, reorder and remove, each with Undo |
| No place for private context | Private notes, under You. The AI client never reads them |
| No page for links to check | A notice on Profile, only when a link is new |
| General CV had one button | Read, download, replace and remove your file. Download the working copy as a PDF |
| Evidence could only be added | It can be edited and removed, and says where it comes from |
| 18 pages, several nearly empty | 14. Old addresses open the page that took them in |
| Key skills filled a screen | Tags. Add several at once, with commas |
| Paragraphs cut mid-sentence | Lines that follow each other are one paragraph, here and in ads |

`node tools/profile.cjs` checks these.

## After comparing every screen with today's app

The Profile faults raised a question: what else was missing? I read the app's code screen by screen. **About 30 things were**, mostly small. All are now in the prototype, and [the coverage list](06-coverage.md) names them.

Most are folded away: a closed "More from the ad" part, an "All files" list, a Filters menu. Updates is the one new page in Settings. `node tools/gaps.cjs` tries 27 of them. Nobody else has reviewed this work.

## After you looked at what your AI uses

| Fault | What changed |
| --- | --- |
| Neither About page said an AI client can read Reusable answers and Tracks | Both are listed. The page also lists applications, and says limits cover changes, not reading |
| Two pages called About your AI | One, in Settings. Profile has 13 pages and links to it |
| Import sat in the part people are told to skip | It is under You |
| Ads to skip did not say its age limit works without AI | It does, and links to the warning |
| "The only facts a document may use" left out Evidence | Corrected there and on Experience |

Career history stays under "What your AI uses". This settles R-24.

## Why I stopped before that review

**More rounds would change it, not improve it.** The last round found alignment faults and one stray rule, not problems of idea or structure. What still holds the score below 9 needs a person using it, or work in the app's storage. See the [scorecard](05-scorecard.md).
