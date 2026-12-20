# C · Exploratory visual notes

- **Surfaces** — A warm reading sheet (#fffef8), slightly darker index (#f3f2eb) and ink (#191c21). Thin rules between items, two-pixel rules for sections. No floating containers except temporary feedback and modal forms.
- **Colour** — Yellow (#ffdd42) holds selection or the date of interest. Blue (#2247cf) identifies the active destination and build action. A notch, underline, tick, count or label accompanies each cue. Dark mode uses charcoal with pale blue, retaining dark ink on yellow.
- **Type** — System Liberation Sans for tools and row labels, Liberation Serif for reading and italic subheads, Liberation Mono for dates, quantities and keys. Typical text ranges from 13px metadata to 19.6px reading copy. The company name is the strongest type on the page.
- **Proportion** — A third for browsing, 20vw for the action margin, remaining width for reading. At most 61ch of copy. Horizontal gutters generally span 2.2–3vw. Tighten vertical rhythm by 1344px, move actions below reading by 1200px, stack index and reading below 912px. Larger type moves the margin down earlier.
- **Interaction** — Native selects narrow a view. Slash finds a company or title in that view. Arrow keys browse or switch reading tabs outside inputs. Numbers 1–6 select destinations. The footer shows common keys and Undo availability. A small stretch on hover is omitted under reduced motion.
- **Feedback** — Empty search offers a reset. Edit shows text errors. Move previews the selected destination and warns about incomplete documents. Build is disabled without a written document awaiting build, then shows progress and a reversible completion message.

All dimensions and behaviours are proposals. The reusable pieces are row, paired meter, reading section, date strip, document action and native dialog. In a Go implementation each could render independently, preserving keyboard focus and scroll positions during updates.
