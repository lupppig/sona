# ADR 0005: The app looks like a patch bay

Status: accepted

## Context

The first version of the desktop app was functional but generic: cards
with rounded corners, a row of pill-shaped device chips per app, an
indigo accent and a gradient logo, the look of many recent apps. Its owner
asked for a redesign with an identity of its own and no gradients.

The chips also scaled poorly. With three or four outputs, each app card
repeated every device name, and seeing where everything played meant
reading every card.

## Decision

- The UI takes its forms from audio equipment. The Apps page is a
  **routing grid**, a patch bay: apps are rows, devices are columns, and
  each crossing is a jack showing MAIN, COPY or nothing. Devices are
  **channel strips** with LED meters. Volume is a fader, mute an "M" key.
- The palette is warm graphite (or paper) with **one signal colour,
  amber**, and hot red only for clipping, mute and danger. There are no
  gradients, glows or shadows, and corners are nearly square.
- Text is **IBM Plex Sans**, with **Plex Mono** capitals for labels, like
  hardware printing. The fonts are embedded (SIL Open Font License, about
  1.2 MB), so the app no longer depends on Go's default fonts or the
  system's.
- The app shows **live levels**, read from Windows' meters
  (`wasapi.Meters`), and each **application's own icon**, read from its
  executable, with its initial when it has none.
- The logo becomes flat: an amber source and light branches on graphite.

The details are in [DESIGN.md](../DESIGN.md).

## Consequences

- The grid shows every route at a glance, and patching a copy is one
  click in the right column. With many devices the columns narrow to 100
  dp; beyond what fits, the grid scrolls sideways, header and rows
  together, with a scrollbar under it and Shift+wheel.
- Browser tabs' levels come from the extension, which measures each
  routed tab and reports its peak 20 times a second while it plays. With
  an older extension, tab rows leave the meter out rather than show a
  dark one.
- Meters redraw the window up to 30 times a second while anything is
  playing, and 8 times a second when all is silent; reading levels takes
  about a millisecond.
- The embedded fonts and icons add to the executable's size, and the
  semantic descriptions of controls became part of what the tests check.
