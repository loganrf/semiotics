# Built-in theme: design tokens

The built-in theme takes its colors, icons and general style from a private
design system (tokens file version 2). The theme uses no logo, mark or name
from that design system. This file records which theme value comes from which
token, so that a person can update the theme when the tokens change.

All values are in `static/css/main.css`, in the `:root` blocks at the top.

## Colors

The light scheme uses the token theme "Paper". The dark scheme uses the token
theme "Night". The device-only theme "Helm" is not used.

| Custom property | Token | Paper | Night | Use in the theme |
|---|---|---|---|---|
| `--paper` | `paper` | `#f6f3ee` | `#121110` | Page background (`--bg`) |
| `--paper-raised` | `paper-raised` | `#ffffff` | `#1c1a18` | Code, callouts, cards, inputs, table headers, hover (`--bg-soft`, `--bg-muted`, `--code-bg`) |
| `--ink` | `ink` | `#141312` | `#f2ede5` | Text (`--text`), checked task boxes (`--check`), selected search result (`--selected`) |
| `--ink-muted` | `ink-muted` | `#5c5751` | `#a39c92` | Secondary text, dates, labels (`--text-muted`), comments in code |
| `--rule` | `rule` | `#d8d1c6` | `#3a3632` | Hairlines, table cells, tag boxes (`--border`) |
| `--rule-strong` | `rule-strong` | `#8a8279` | `#7a7268` | Inputs, buttons, callout frames (`--border-strong`) |
| `--signal` | `signal` | `#d65d2a` | `#d65d2a` | Fills only: 3px bar on the current tree item and the active table of contents item (`--accent`); base of the highlight colors |
| `--signal-ink` | `signal-ink` | `#b04a1c` | `#e57a4c` | Links, breadcrumbs, eyebrow labels (`--link`), focus ring (`--focus`), code keywords |
| `--sea` | `sea` | `#1e4e5c` | `#7fb3c2` | Code function and attribute names |
| `--alert-normal` | `alert-normal` | `#2a8a7a` | `#4fb8a4` | Circle shape and left bar of the `success` callout |
| `--alert-warning` | `alert-warning` | `#f0a81c` | `#f0a81c` | Triangle shape and left bar of the `warning` callout; the `[!]` task box |
| `--alert-alarm` | `alert-alarm` | `#d63a28` | `#ff5a48` | Square shape and left bar of the `failure`, `danger` and `bug` callouts; code errors |
| `--data-1` … `--data-8` | `data-1` … `data-8` | | | Mermaid pie and git series colors; `data-3`, `data-4`, `data-6` (Paper) and `data-2`, `data-4` (Night) in code |
| `--on-signal`, `--on-alert`, `--mark-black` | same names | `#000000` | `#000000` | Edges and glyphs of the status shapes |

Derived values (not tokens):

| Custom property | Value | Reason |
|---|---|---|
| `--mark` | `signal` 24 % on `paper` (Night: 40 %) | Highlighted text (`==text==`). The tokens have no highlight color. Text contrast is 11:1 or more. |
| `--target` | `signal` 14 % on `paper` (Night: 24 %) | The block that a `#^block` link targets; highlighted code lines. |

### Code highlight

`static/css/syntax.css` uses five `--syn-*` properties. Each one is 4.5:1 or
more on `paper-raised` in its scheme.

| Property | Paper | Night |
|---|---|---|
| `--syn-keyword` | `signal-ink` | `signal-ink` |
| `--syn-string` | `data-4` | `data-4` |
| `--syn-number` | `data-3` | `data-2` |
| `--syn-function` | `sea` | `sea` |
| `--syn-type` | `data-6` | `data-seq-700` |

## Type

| Theme value | Token |
|---|---|
| `--font` | `sans`: Archivo |
| `--font-mono` | `mono`: IBM Plex Mono |
| Body text, 17px / 27px | `body` |
| Note title, 40px / 44px, 700 | `h1` |
| Content `h1` and `h2`, 28px / 34px | `h2` |
| Content `h3` and site title, 20px / 26px, 600 | `h3` |
| Callout titles, table cells, search input, 15px | `ui`, `ui-strong` |
| Breadcrumbs, tags, table headers, nav and section labels, code language, content `h5` and `h6` | `label`: mono 500 12px, 0.08em, uppercase |
| Dates, counts, page metadata | `data`: mono 14px |
| Code blocks, 14px / 22px | `code` |
| Text column width, `68ch` | `measure` |

The font files are local, in `static/vendor/fonts/` (SIL Open Font License),
because the theme loads nothing from other hosts (DEF-5).

## Space and shape

| Theme value | Token |
|---|---|
| `--space-1` … `--space-24` | `space-1` … `space-24` (4px steps) |
| `--control-h`, 40px | `control-h`: search input, icon buttons |
| `--radius`, 0 | `radius-0`: square corners everywhere |
| `--radius-sm`, 2px | `radius-sm`: inline code, tags and keys only |

The theme has no drop shadows. Panels are `paper-raised` with a 1px border.
Motion is 150ms color transitions only.

## Icons

All icons use the design system icon geometry: 24px grid, 2px stroke, butt
ends, mitered corners, straight lines and true circles, in `currentColor`.

| Theme icon | Design system icon |
|---|---|
| Menu button | `menu` |
| Search box | `search` |
| Color scheme: automatic, light, dark | `display`, `brightness`, `mode-night` |
| Callout `note`, `abstract`, `info`, `todo` | `edit`, `receipt`, `info`, `check` |
| Callout `tip`, `question`, `example` | `bolt`, `help`, `menu` |
| Callout `quote` | New icon, drawn to the same rules (the set has no quote icon) |
| Callout `success`, `warning`; `failure`, `danger`, `bug` | Status shapes: normal circle, warning triangle, alarm square |
| Folder tree, breadcrumbs, folded callouts | `chevron-right` |
| External link | `arrow-up-right` |
| File embed, folder cards | `file`, `folder` |

The favicon is a new drawing in `ink`, `paper` and `signal`. It is not the
design system mark.

## Graph view

The graph uses `--graph-edge` (`rule-strong`), `--graph-node` (`ink-muted`), `--graph-current` (`signal`, a fill), and `--graph-text` (`ink`). `static/js/graph.js` reads them, and reads them again when the color scheme changes.
