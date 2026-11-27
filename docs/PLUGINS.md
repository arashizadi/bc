# Plugins

A plugin is a folder with a `plugin.yaml` inside `<config dir>/plugins/` (the config dir
is `$XDG_CONFIG_HOME/bc`, else `~/.config/bc`, on every OS). bc loads plugins at start-up,
in folder-name order. A plugin can add:

- **commands**: like `commands:` in `config.yaml`, listed in the Ctrl+R palette and the
  command palette (Ctrl+E), optionally on a key;
- **previewers**: a program whose output becomes the preview (F3 / Enter) of matching
  files — Tab still shows the file itself;
- **hooks**: programs run after an operation (copy, move, delete, trash, extract, zip)
  finishes, successfully or not.

`bc doctor` lists the plugins it found and any that failed to load; so does the
"Plugins (installed)" entry of the command palette.

## Example

`~/.config/bc/plugins/json/plugin.yaml`:

```yaml
name: json
description: Pretty JSON previews and a jq command
version: "1.0"

commands:
  - name: Validate JSON
    key: alt+9
    run: [jq, empty, "{path}"]

previewers:
  - match: ["*.json", "*.geojson"]
    run: [jq, -C, ., "{path}"]   # -C keeps jq's colors; bc keeps colors and drops other escapes
    timeout: 3s

hooks:
  - on: [copy, move]
    run: ["{plugin}/log-transfer.sh"]  # reads BC_EVENT, BC_STATUS, BC_PATHS, BC_TARGET
    timeout: 30s
```

## Reference

| Field | Meaning |
|---|---|
| `name` | Plugin name (default: the folder name). Names must be unique. |
| `description`, `version` | Shown in the plugin list. |
| `commands[]` | `name`, `run`, and optionally `key`, `terminal` (run in the foreground terminal), `confirm`, `timeout` — exactly like `commands:` in `config.yaml`. |
| `previewers[].match` | File name patterns (`*.json`, `Dockerfile`), matched without case against the file name. The first matching previewer of the first plugin wins. |
| `previewers[].run` | The program and its arguments. Its standard output is the preview (at most 512 KB). |
| `previewers[].timeout` | Default `3s`. A previewer that fails or times out falls back to bc's own preview, and the error shows under File Info. |
| `hooks[].on` | Operation kinds: `copy`, `move`, `delete`, `trash`, `extract`, `zip`, or `*`. |
| `hooks[].run` | The program and its arguments. Hooks run in the background; only failures are reported (their output is in the Ctrl+R palette). |
| `hooks[].timeout` | Default `1m`. |

Unknown fields are errors, so a typo is reported instead of silently ignored.

### Placeholders and environment

| Placeholder | Variable | Commands | Previewers | Hooks |
|---|---|---|---|---|
| `{path}` | `BC_PATH` | item under the cursor | the previewed file | — |
| `{paths}` | `BC_PATHS` (one per line) | selected items | — | items the operation finished |
| `{name}` | `BC_NAME` | cursor item's name | file name | — |
| `{dir}` | `BC_DIR` | active folder | the file's folder | active folder |
| `{other}` | `BC_OTHER` | other pane's folder | — | other pane's folder |
| `{plugin}` | `BC_PLUGIN` | plugin folder | plugin folder | plugin folder |
| `{event}` | `BC_EVENT` | — | — | `copy`, `move`, ... |
| `{status}` | `BC_STATUS` | — | — | `ok`, `failed` or `canceled` |
| `{target}` | `BC_TARGET` | — | — | destination folder |

A placeholder that is a whole argument (`"{paths}"`) expands to as many arguments as it
has values; inside a longer argument it takes the first value. `{plugin}` works in the
program position too (`"{plugin}/script.sh"`).

## Safety

Plugins run with your permissions, like `config.yaml` commands: install only plugins you
trust, and remove or disable (`plugins: disabled: [name]` in `config.yaml`) the others.

Placeholders are passed to the program as separate arguments, never through a shell.
**Do not paste them into a shell command line** (`[sh, -c, "cat {path}"]`,
`[pwsh, -Command, "... {path}"]`): a file named `$(rm -rf ~)` would then run as a
command — and previewers run on whatever file you open. Pass values as arguments, or
read the `BC_*` variables inside a script (`"$BC_PATH"`, quoted).

Previewer output is shown with its colors, but any other terminal escape sequences
(hyperlinks, clipboard writes, screen clears) are removed.
