# Sona's visual design

The desktop app looks like audio equipment: a **patch bay** for routing,
**channel strips** for devices, and the printed labels of hardware. This
document is the reference for changing the UI. The decision behind it is
[ADR 0005](adr/0005-a-patch-bay-look.md).

## Principles

1. **Take forms from the domain.** Routing is patching, so routes are
   jacks in a grid. Levels are LED meters, volume is a fader, mute is an
   "M" key. Each control should be something a person who has used a
   mixing desk would recognise.
2. **One signal colour.** Amber means live or selected: a patched jack,
   a lit LED, a switch that is on. Nothing else is amber, so it always
   means the same thing. Hot red is reserved for clipping, mute and
   destructive actions.
3. **Flat and quiet.** No gradients, glows, shadows or blurred panels.
   Panels are separated by one-pixel rules, not floating cards. Corners
   are 2–3 px.
4. **State never depends on colour alone.** Jacks write MAIN, COPY or ON
   beside them; meters also differ in length; muted rows say MUTED.
5. **Everything is reachable and described.** Every control is in the
   keyboard order and has a description for screen readers ("Play
   Spotify on Headphones"); the UI tests find controls through those
   descriptions, as an assistive technology would.

## Colour

Defined in `cmd/sona/theme.go` (`darkPalette`, `lightPalette`).

| Role         | Dark      | Light     | Use |
| ------------ | --------- | --------- | --- |
| `Bg`         | `#12110f` | `#f1eee6` | the page |
| `Side`       | `#171613` | `#e8e4d9` | the sidebar |
| `Raised`     | `#24221e` | `#e2ddd0` | tiles, hover, neutral buttons |
| `Line`       | `#2f2c27` | `#d3cdbe` | rules between rows and panels |
| `Socket`     | `#4a463e` | `#a39c8b` | unpatched jacks, quiet outlines |
| `LedOff`     | `#2a2823` | `#d9d3c4` | unlit meter segments |
| `Text`       | `#ede8dc` | `#1b1a17` | text |
| `Muted`      | `#a8a193` | `#5a5549` | secondary text, labels |
| `Signal`     | `#f2a516` | `#f2a516` | amber fills |
| `SignalText` | `#f2b440` | `#8a5200` | amber text |
| `Hot`        | `#ff5a36` | `#d93a12` | clipping, mute on, danger |
| `HotText`    | `#ff7a5c` | `#b52f0c` | red text |

`Text`, `Muted`, `SignalText` and `HotText` meet WCAG AA (4.5:1) on `Bg`,
`Side` and `Raised` in their scheme. Amber fills carry `OnSignal`
(`#1a1406`) marks and text.

## Type

[IBM Plex](https://github.com/IBM/plex), embedded in the app
(`cmd/sona/internal/fonts`, SIL Open Font License), so it looks the same on
every machine:

- **Plex Sans** for names and prose: page titles 26 sp semibold, app
  names 14 sp semibold, body 13 sp.
- **Plex Mono** for labels, in capitals, 10–11 sp, like hardware
  printing (`theme.mono`): column headings, states, buttons. Values keep
  their case (`theme.figure`): "48 kHz · stereo", "+41 ppm", versions.
  Screen readers get mono labels as written, not in capitals.

## Layout

- A 200 dp **sidebar**: the logo, the pages (the current one marked by an
  amber square), and a status footer (apps playing, outputs, version).
- Pages start with a 26 sp title, a one-line description and a rule.
- The **Apps** grid: a source column (at least 220 dp), a level and
  volume column (190 dp), and one column per device (100–132 dp, sharing
  the rest). When the columns don't fit at their narrowest, the grid
  scrolls sideways, header and rows together. Device names drop Windows' generic part ("Speakers (Logi USB
  Headset)" → "Logi USB Headset"); the jacks' descriptions keep the full
  name. Browser tabs hang under their browser on a cable-like branch.
- **Outputs**: strips of at least 230 dp, as many per row as fit, each
  divided from the last by a rule like the strips of a console.
- **Settings**: groups under mono headings, each setting a row with its
  control on the right, at most 900 dp wide.

## Components

All in `cmd/sona/widgets.go`.

| Component | Notes |
| --------- | ----- |
| `jack` | 22 dp socket: empty ring (off), amber disc with a dark centre (MAIN, or ON for tabs), amber ring with a dot (COPY), with its state written beside it. 96×40 dp hit area. |
| `meter` | LED segments lit to a level; the top two light hot. Levels are drawn on a decibel scale from −48 dB, rise at once and fall at 36 dB/s (`meters.go`). |
| `slider` | Fader: hairline track, amber up to the value, flat cap with a centre line. |
| `muteButton` | 26×24 dp "M" key, lit hot when muted. |
| `toggle` | 44×24 dp switch, amber when on. |
| `segmented` | Mono options in one outlined strip; the selected one is inverted. |
| `button` | Mono label; neutral (filled), quiet (outlined) or danger (outlined hot, filled on hover). |
| `tag` | Small mono label, filled or outlined: CONNECTED, +2 TABS, ERROR. |
| `appTile` | The application's own icon, read from its executable, or its initial on a tile. |

## The logo

One source branching to three outputs: an amber source dot, light branches
and outputs, on a graphite square with 14% corners. It is drawn in code
(`cmd/sona/internal/logo`); `make logo` writes `docs/logo.png` and the
extension's icon.

## Checking a change

- `make app-test` runs the UI tests, which click through the semantic
  tree.
- On Windows, `SONA_UI_SNAPSHOTS=<folder> scripts/wintest.sh ./cmd/sona
  -test.run TestRenderPages` renders every page in both themes with the
  GPU renderer, for review.
