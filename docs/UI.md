# UI foundations

The Svelte UI uses the terms in `web/src/lib/words.ts`. Import `words` from
`lib/words`, for example `words.queue`, `words.answer`, `words.report`,
`words.outputLog`, `words.runSummary`, `words.activity`, `words.byPrompt`
and `words.usageLimitWait`. Route identifiers and addresses are independent of labels.

## Tokens

Use the Tailwind utilities backed by `web/src/app.css`.

| Purpose                           | Utility or token                                                      |
| --------------------------------- | --------------------------------------------------------------------- |
| Small text                        | `text-xs` (12 px)                                                     |
| Body, controls                    | `text-sm` (14 px)                                                     |
| Section heading                   | `text-base` (16 px)                                                   |
| Detail heading                    | `text-xl` (20 px)                                                     |
| Largest heading                   | `text-2xl` (24 px)                                                    |
| Main, secondary and faint text    | `text-fg`, `text-muted`, `text-faint`                                 |
| Page, raised and overlay surfaces | `bg-ink-900`, `bg-ink-800`, `bg-ink-850`                              |
| Primary action or selection       | `accent`, with `accent-ink` on a filled button                        |
| Links                             | `link`                                                                |
| Success, danger, running, warning | `ok`, `bad`, `running`, `warn`                                        |
| Keyboard focus                    | `focus`                                                               |
| Controls                          | `h-control` (36 px), `h-control-compact` (28 px), 44 px touch targets |
| Corners                           | `rounded-ctl`; chips and status pills use `rounded-full`              |
| UI and names, IDs, code           | `font-sans`, `font-mono`                                              |

The shell's `page-container` provides the gutter, top spacing and maximum
width for every route. Page sections begin at its content edge.

## Components

Import components from `web/src/lib/ui/<Name>.svelte`.

- `Button`: `label`, `variant="primary|secondary|quiet|danger"`, `size="default|compact"`, `disabled`, `onclick`.
- `IconButton`: `label`, `icon`, the same sizes, `disabled`, `onclick`.
- `Field`: `id`, `label`, `value`, `type`, `onchange`, `unit`, `help`, `error` (also named slots), `size`, `required`, `readonly` and `mono`; `on:blur` is passed on.
- `Pick`: labelled native select with `options`, `value`, `onchange`.
- `Segmented`, `Tabs`: `label`, `value`, `options` or `tabs`, `onchange`.
- `Chip`: `label`, `pressed`, `removable`, `onremove`.
- `Status`: `state` (a `FlowState`), optional `detail`, `live` and `label` (words in place of the state's own).
- `Table`: `label`, `columns`, `rows`; optional `keys` (what each row is, such as its ID), `selected` (keys),
  `onselect` (keys), `onrowclick` (index); cell slot receives `row`, `cell`, `column`, `index`.
  It has sticky headers, cards below 640 px, and `loading`, `error`, `empty` slots.
- `Drawer`: `open`, `title`, `onclose`; `Sheet` uses the wider drawer.
- `Dialog`: `title`, `cancel`, `confirm`, `danger`, `onclose`, `onconfirm`,
  `busy`, `disabled`, `error` (why the answer failed, shown above the buttons). A custom actions slot can mark its safe button with `data-autofocus`.
- `Empty`: `title`, `description`, `state="empty|loading|error"`, optional action slot.
- `Breadcrumb`: `items` of `{ label, href }`, plus `current`.
- `TimeZone`: `mode="rule|display"`, `id`, `value`, `zones`, `onchange`.
- Messages use `notify` from `lib/notices` with a `tone`: `success`, `info`, `warning` or `error`. The app's `NoticeHost`
  shows each as a Windows 98 message box (`MessageBox`) at the end of the body, over drawers and dialogs, and blocks nothing.
  Success and info close after six seconds, but not under the pointer, during a drag or with the focus inside; warnings and
  errors stay until **OK** or Esc. A box moves by its title bar (pointer, or the arrow keys, 32 px with Shift) and never out
  of sight; the next one opens where it was left. Its look is `lib/notices/win98.css`, a small part of
  [98.css](https://github.com/jdan/98.css), the same in every theme.

## Formatters

Import from `web/src/lib/format`.

- `duration(ms)`: 40 ms, 7 s, 7.2 s, 1 m 24 s, 2 h 05 m. `elapsed(start, finish)` uses it.
- `instant(value, { timeZone })`: 24 Dec 16:02 UTC. `clock` gives the time,
  `nightly` adds the weekday, and `near` uses the clock for today.
  The shell sets `displayZone` from the service. In a component, pass
  `{ timeZone: $displayZone }` so a zone change updates rendered values.
- `relative(value, now)`: 3 days ago or in 5 hours.
- `cost(usd)`: 0.0004826, at most four significant digits.
- `bytes(value)`: 512 B, 1.5 KB, 1.0 MB.

Go uses `humanDuration` and `humanCost` for generated reports. Both languages
test the same examples in `testdata/display-format.json`.

The Queue progress bar fills as steps finish and pulses over part of the track while a step is running.

Finished Queue steps show the first line of the saved answer and the state of their report. A newly finished step offers **View answer** in a message box.
