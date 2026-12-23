# Web UI

## Reactivity in legacy mode

These Svelte 5 components use legacy syntax. A `$:` statement, `{@const}`, or rendered expression reacts only to component variables named in that expression. State read only inside a called helper is invisible to the compiler and can leave rendered state stale.

For example, do not derive editor state with `$: dirty = selected !== '' && content() !== originalContent` when `content()` closes over the editor fields. Pass them explicitly: `$: dirty = selected !== '' && compose(model, maxRetries, timeout, workdir, body) !== originalContent`.

The same rule applies in templates. `{@const value = valueFor(key)}` will not redraw when `valueFor` reads `draft` internally. Make the dependency visible instead: `{@const value = valueIn(draft, key)}`.

Prefer pure helpers whose changing inputs are arguments. If an effect deliberately runs from a trigger, such as `$: if (open) load()`, name the trigger in the reactive statement and keep that intent clear.

## Deterministic tests

Synchronize tests with the completion signal from mocked work instead of polling for call counts. When a component lazy-loads a large module such as Monaco or the flow canvas, import or mock that module at test-module scope so loading finishes before the individual test's timeout starts.
