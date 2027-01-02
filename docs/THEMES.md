# Themes

A theme changes how NightAgent's pages look: the colours, the fonts, the corners and the shadow. Each theme is one CSS file. Without a theme the pages have the built-in look, which Settings calls **NightAgent**: the night palette, deep blue-black grounds, moonlight text and a pale cyan accent. Yellow is used only as the colour of a warning.

Five themes come with a release:

| File                | Look                                                                               |
| ------------------- | ---------------------------------------------------------------------------------- |
| `hanukkah.css`      | Night blue and silver, lit by candle light, with nine small flames under the name. |
| `christmas.css`     | Deep evergreen and warm cream, with cranberry and a little gold.                   |
| `yellow-jacket.css` | Real black and strong yellow, with one thin band along the top edge.               |
| `cyber.css`         | A terminal: near black, phosphor green, one monospace, sharp corners.              |
| `dusk.css`          | The built-in look of the releases before the night palette: violet-grey and amber. |

## Switch

Open **Settings › Appearance** and click a theme. The whole page shows it at once, so you can try each one. **Save** keeps it; **Discard**, or leaving Settings, brings the saved one back.

The setting is `ui.theme`: the name of the file without `.css`, or empty for the built-in look. `NIGHTAGENT_UI_THEME` sets it from the environment, and then Settings shows the choice without letting you change it.

```yaml
ui:
  theme: cyber
```

## Where the files are

In the folder `themes` beside the configuration file: `/opt/nightagent/config/themes` on a systemd install, `/config/themes` in the Docker image. **Settings › Appearance** shows the path.

The installer, and the Docker image when it starts, put the themes of the release there. A file that is already there is never replaced, so your changes survive an upgrade. To get a theme of a new release back as it ships, delete your file and install again, or copy it from `themes/` in the release.

## Change a theme, or make your own

Open a file in an editor and change its values. Or copy a file to a new name and change the copy: the new theme appears in **Settings › Appearance** the next time you open it. Nothing needs a restart, and a reload of the page shows a change of the chosen file.

- **The name** of the file is the name of the theme: small letters, digits and hyphens, at most 40 characters, then `.css`. Other files in the folder are ignored.
- **The title** that Settings shows is the first comment of the file, such as `/* Christmas */`. Without one it is the name.
- **The sample** in Settings is drawn from four colours and one corner of the file: `--color-ink-900`, `--color-ink-800`, `--color-fg`, `--color-accent` and `--radius-ctl`. Write these as `#rrggbb` and as `0` or pixels such as `6px`, or the sample shows the built-in value in their place.
- A file is at most 256 KB. A larger file, a link and a folder are not themes.

A theme sets variables in one `:root` block. It need not set all of them: what it leaves out keeps its built-in value.

```css
/* Harbour */

:root {
  --color-ink-900: #06202b;
  --color-accent: #ff8a5c;
  --radius-ctl: 2px;
}
```

| Variable              | What it is                                                       | Built-in                        |
| --------------------- | ---------------------------------------------------------------- | ------------------------------- |
| `--color-ink-950`     | The ground of a field, and of the darkest places                 | `#05070f`                       |
| `--color-ink-900`     | The ground of the page                                           | `#080c18`                       |
| `--color-ink-850`     | The ground of the rail                                           | `#0b1120`                       |
| `--color-ink-800`     | The ground of a panel and of what floats                         | `#101830`                       |
| `--color-ink-700`     | A chosen row, and a thing under the pointer                      | `#182342`                       |
| `--color-ink-600`     | A raised part of a chosen thing                                  | `#213058`                       |
| `--color-line`        | A line between things                                            | `#22305a`                       |
| `--color-line-strong` | The border of a field                                            | `#5d74b4`                       |
| `--color-fg`          | Text                                                             | `#e9effc`                       |
| `--color-muted`       | Quieter text                                                     | `#aab7d8`                       |
| `--color-faint`       | The quietest text, and the border of a checkbox                  | `#8b99c2`                       |
| `--color-accent`      | The main button, the chosen tab and the chosen thing             | `#8fdcff`                       |
| `--color-accent-hi`   | The main button under the pointer                                | `#c3ecff`                       |
| `--color-accent-ink`  | Text on the accent                                               | `#04141f`                       |
| `--color-info`        | Running, and links to read                                       | `#a5b4ff`                       |
| `--color-ok`          | Done                                                             | `#5fdcae`                       |
| `--color-bad`         | Failed, and an error                                             | `#ff8592`                       |
| `--color-warn`        | Waiting, and a warning                                           | `#f2cf9a`                       |
| `--color-focus`       | The ring around what the keyboard is on                          | `--color-fg`                    |
| `--color-link`        | Links                                                            | `--color-info`                  |
| `--color-running`     | A step that runs                                                 | a mix of `--color-info`         |
| `--font-sans`         | The font of the pages                                            | Inter                           |
| `--font-mono`         | The font of names, code and logs                                 | JetBrains Mono                  |
| `--font-display`      | The font of the name NightAgent and of large headings            | Space Grotesk                   |
| `--radius-ctl`        | The corner of a button or a field                                | `6px`                           |
| `--radius-panel`      | The corner of a panel                                            | `6px`                           |
| `--radius-float`      | The corner of a dialog or a menu                                 | `6px`                           |
| `--shadow-float`      | The shadow of what floats above the page                         | a dark shadow with a faint edge |

`--radius-in` and `--radius-tight`, the corners of small things inside a control, follow `--radius-ctl` by themselves. Inter, JetBrains Mono and Space Grotesk come with NightAgent; any other font must be one that the computer of the reader has, because the pages load nothing from elsewhere.

The built-in values live in `web/src/tokens.css`, the one file that the classic pages, Moon and the sheep all read; `web/src/lib/theme/contrast.test.ts` checks the pairs of it that the pages draw: the text colours on the grounds `--color-ink-950` to `--color-ink-700`, on the tinted grounds in use and on the selection of the SQL editor, and the distance between the states.

Keep it readable. In the themes of the release, every text colour has a contrast of at least 4.5:1 on every ground from `--color-ink-950` to `--color-ink-700`, the text on the accent too, and the border of a field and the focus ring have 3:1. The states and the accent stay clearly apart from each other (at least 0.10 in Oklab), so that nobody takes a button for an error. The pages always say a state in words as well.

After the variables a file is ordinary CSS and can do more, as the flames of `hanukkah.css` and the band of `yellow-jacket.css` do. A rule of a theme wins over the styles of the pages without `!important`. A few styles are the exception: those of a checkbox, of the flow canvas, and what a page brings along when it is first opened. There the more specific selector decides, or `!important` as in `cyber.css`. The class names of the pages are not a promise and can change with a release; the variables stay. The pages allow pictures only from the file itself, as `url("data:image/svg+xml,…")`.

## When a theme cannot be read

If the chosen file is gone, is too large or cannot be read, the pages have the built-in look, and **Settings › Appearance** says which file is missing. Nothing else stops working. Put the file back or choose another theme.

## A theme from somebody else

A theme is code that runs in your browser on NightAgent's pages. CSS cannot read your prompts or send them anywhere, because the pages load nothing from other sites. But it can hide a button or a warning, show text that NightAgent did not write, or make one control look like another. Read a file from somebody else before you use it, as you would read a script.

Whoever can write to the `themes` folder can change the look for everybody who opens the pages. Keep the folder writable only for the account of the service and its administrator.

## Going back to an older release

A release before this one does not know `ui.theme` and refuses a settings file that has it (`unknown setting ui.theme`). NightAgent writes the setting only while a theme is chosen, so a file that never used a theme is still read by the older release. Before you go back, choose **NightAgent** in **Settings › Appearance** and save, or remove the `ui` section from the file. The older release ignores `NIGHTAGENT_UI_THEME` and the `themes` folder.
