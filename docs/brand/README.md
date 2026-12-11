# omk logo and brand

Observability Migration Kit is an OpsMastery Labs tool. Its logo is built the same way as the other Labs tools (tvt, irb): a small mark that tells the tool's story, in the shared palette, next to a lowercase wordmark drawn as rounded strokes rather than set in a font, so it renders the same everywhere.

**The mark.** Two dashboards, panel for panel, with the green migration arc between them. One panel on the new dashboard is only an outline: the panel nobody views isn't migrated, because omk reads usage evidence before it translates anything.

| File | Use |
| --- | --- |
| `omk-logo-dark.svg` | Horizontal logo on dark backgrounds (the default) |
| `omk-logo-light.svg` | Horizontal logo on light backgrounds |
| `omk-logo-stacked-dark.svg`, `omk-logo-stacked-light.svg` | Square spaces: social avatars, slides, stickers |
| `omk-mark.svg`, `omk-mark-light.svg` | The mark alone, when "omk" is already written nearby |
| `omk-logo-mono-black.svg`, `omk-logo-mono-white.svg` | One-color print, engraving, embroidery |
| `favicon.svg` | Browser tabs and app icons; solid, heavier lines so it reads at 16 px |
| `omk-logo-animated.svg` | Self-playing intro (CSS): bars grow, the green line marches, the outline blinks, the letters rise. Respects reduced motion |
| `omk-linkedin-card.svg` | Social share card, 1200 × 627 |
| `png/` | Transparent PNG exports of the logos and mark, the favicon at 512 px, and the card at 1x and 2x |

## Websites and motion graphics

- **Websites:** use the SVGs directly (`<img src="omk-logo-dark.svg">` or inline). `favicon.svg` works as `<link rel="icon" type="image/svg+xml">`; use `png/omk-favicon-512.png` for Apple touch icons.
- **Motion graphics:** every SVG keeps named, separate layers so each part can be animated on its own: `#mark` (with `#bar-1`, `#bar-2` and so on, `#outline`, `#trace` for the green line, `#frame-1` for the outline shape) and `#wordmark` (with one path per letter, `#letter-1-…`). Import the SVG into After Effects (File > Import, or convert with a shape-layer script), Figma, Rive or Jitter, or animate the ids with CSS or Lottie. `omk-logo-animated.svg` shows the standard intro the Labs tools share.
- **Video and stills:** the PNGs in `png/` have transparent backgrounds. For other sizes, export from the SVG, for example `rsvg-convert -h 1080 omk-logo-dark.svg > omk-1080.png`, or on a Mac `qlmanage -t -s 1080 -o . omk-logo-dark.svg`.

## Colors

The same palette as every Labs tool.

| Role | On dark | On light |
| --- | --- | --- |
| Bars | `#5794F2` blue, `#A352CC` purple | `#3D71D9`, `#8F3BB8` |
| The highlighted bar and the outline | `#FF9830` orange | `#E0752D` |
| The dashed line | `#73BF69` green | `#37872D` |
| Wordmark | `#FFFFFF` | `#111217` |
| Background | `#111217` | `#F4F5F5` |

## Use

- Keep clear space around the logo of at least one bar's width (about 15% of the mark's height).
- Minimum size: the horizontal logo 24 px tall on screen, 10 mm in print; below that, use `favicon.svg`.
- Don't recolor the mark, stretch the logo, add effects, or rearrange the mark and the wordmark.
- Social cards: logo top left, the full name, one plain sentence, and "AN OPSMASTERY LABS TOOL · OPEN SOURCE" in green.
