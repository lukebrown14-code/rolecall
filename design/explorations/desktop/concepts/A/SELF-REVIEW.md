# A · Review notes

Inspected Chromium file URL captures at 1440 × 900 and 1280 × 800, including dark and larger text. Changed the Draft glyph to half filled, stacked the expanded calendar caption, removed a dark theme transition that briefly obscured text and made missing document steps explicit.

The counter keys, cell chart and compact document meters give the work a consistent visual rhythm. The strongest daily use case is comparing a single section across many rows. The week strip is useful for nearby deadlines. Distant dates rely on the caption alone. Dot numerals and dense uppercase labels need legibility testing. The full reader has generous unused space for short records. At larger text the search hint shortens and some titles truncate. Long titles remain readable in detail.

Ran capture.cjs locally with Playwright and Chromium. Exercised navigation, theme and size, keyboard selection, warning and undo, build and download preview, note entry, validation and correction, adding, empty search recovery, follow-up, filters, Stats and narrow navigation. The script is a local smoke check with environment-specific paths. It is separate from the offline prototype.

Remaining risks include focus restoration after dynamic updates, long user-entered metadata, overlapping actions during the simulated build, and colour differentiation in Stats. No screen reader, exhaustive contrast, cross-browser, owner or sustained-use testing. Compare reading speed and missed reminders with real users before adopting.
