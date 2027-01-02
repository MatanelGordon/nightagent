# Connect an AI session (MCP)

NightAgent is an MCP server. A Claude Code session, or another MCP client, on any computer that reaches your NightAgent can look at runs, read answers and reports, wait until a step is done, and add or start prompts after you agreed.

What a session needs to know, which it also reads when it connects:

1. NightAgent runs Markdown prompts by itself, mostly at night.
2. Prompts wait in sources. Adding one copies it into the chain, and from there it starts by itself when its turn comes in the [working hours](CONFIG.md#when-a-prompt-runs). A run takes what can start; each prompt becomes a step with an answer and, later, a report.
3. `night_wait` returns when a step or run finishes.
4. Changes take two calls: `night_plan` shows what would happen, `night_confirm` does it.

It is off until you switch it on, and it has its own access tokens, apart from the password of the page.

## Set it up

1. Open **Settings › Connect an AI**, at `#settings/mcp`. Switch on **Let AI sessions connect** and save.
2. Press **Make a token**. **Read** can look and wait. **Read and change** can also change the chain and runs. The token is shown once.
3. Run the command that the page shows on the computer where the session runs. It has your address and the new token filled in.
4. **Test** on the same page asks the endpoint for its tools with the token, through the address that you opened the page with.

### Claude Code

```sh
claude mcp add --transport http nightagent https://night.example.com/mcp \
  --header "Authorization: Bearer YOUR_TOKEN"
```

Add `--scope user` to have it in every project. Then ask in the session, for example "What did NightAgent do last night?" or "Tell me when step 02a is done". `/mcp` in the session shows whether it is connected.

With `server.base_path` set, the address has it too: `https://example.com/night/mcp`.

For a project that several people share, put this in `.mcp.json`. Everybody sets `NIGHTAGENT_TOKEN` in their own environment, so the file holds no token:

```json
{
  "mcpServers": {
    "nightagent": {
      "type": "http",
      "url": "https://night.example.com/mcp",
      "headers": {"Authorization": "Bearer ${NIGHTAGENT_TOKEN}"}
    }
  }
}
```

### A client that starts a command

`nightagent mcp` is a bridge for clients that know only local commands, and keeps the token in a file instead of the client's settings. It is the same program as the service, needs no configuration file, and passes messages on to the address.

```sh
umask 077; cat > ~/.nightagent-token      # paste the token, Enter, Ctrl-D
claude mcp add nightagent -- nightagent mcp --url https://night.example.com/mcp --token-file ~/.nightagent-token
```

The file is read again for each request, so a new token needs no restart. For a certificate from your own authority, set `SSL_CERT_FILE` to its file.

## The tools

| Tool            | Token           | What it does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| --------------- | --------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `night_look`    | Read            | Reads one thing, chosen by `what`: `status`, `runs`, `run`, `step`, `queue`, `sources`, `waiting`, `history`, or the text of a `prompt`, `answer` or `report`, in pages. A step of a run with `waits_for: "lane"` is ready and starts when a lane gets free; one with `waits_for: "folder"` is running and goes on when its output folder answers; one with `waits_for: "project"` is ready and waits because another step works in its folder, and `behind` names that step (`run`, `step`, `label`, `project`). The `label` is such as `1a`, or the file name without `.md` for a prompt that runs by its file name. `run` may be `latest`. |
| `night_wait`    | Read            | Returns when a step, report or run finishes. Also for one `run` or `step`, or for chosen `events`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `night_ask`     | Read            | Takes plain words. A model of NightAgent looks things up and answers in a few lines, or prepares a plan. See [The helper model](#the-helper-model).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `night_plan`    | Read and change | Prepares one change and says what it would do: `add`, `remove`, `start`, `rerun`, `pause`, `resume` or `cancel`. Changes nothing.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `night_confirm` | Read and change | Does the change of a plan, once.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |

A plan holds for 15 minutes, belongs to the token that made it, and is lost at a restart. `night_confirm` refuses when what the plan showed has changed since: another entry in the chain, another set of prompts that can start, another waiting file, other text or files, or a step that went on. Confirming the same plan twice does it once and returns the same result, so a client may safely try again.

`night_plan` with `add` takes the prompt as text in `name` and `content`, with up to 50 `files` that travel with it, a waiting file as `source` and `file`, or a past prompt as `run` and `step`. The limits are `files.max_mb` and 1,000,000 characters of text. One request may be 4 MiB, so put larger files into a source instead. `after` names the entries that must finish first. Several prompts may wait for the same entry: they then run side by side while lanes are free, and the plan names the prompts that the new one runs beside. `requires_success` (true or false) says whether the prompt runs only if every step it waits for succeeded; otherwise it is skipped. Without it the prompt's own front matter decides, or the step that History runs again; else it is false: it also runs after a failed step and is told what failed. When the prompt waits for others, the plan says which of the two holds. `night_ask` can set `requires_success` too, when it plans an add. The plan of `remove` names what a prompt then waits for, steps of runs too (`step a.md of run 2026-...`). `rerun` starts a new run; the old answers stay, and it is not the **Rerun** of the run page. **An added prompt starts by itself** when its turn comes in the working hours, right away while they are open; the plan says when. `start` takes what can run of the chain now, also outside the working hours, and the plan names what stays.

An error has a `code`, a `message` and usually `next`, which says what to do about it.

NightAgent also offers resources that a client can show or attach: `nightagent://v1/status`, `nightagent://v1/runs/{run}`, and `nightagent://v1/runs/{run}/steps/{step}/answer` and `/report`.

## Be told when something happens

The events are `step_finished` (any end, also `moved`: the working hours closed before the step began, so it went back to the chain), `step_done`, `step_failed`, `limit_hit`, `run_started`, `run_finished`, `start_failed` and `report_ready`.

### night_wait, in every client

The session calls `night_wait` and gets the events, plus a `cursor` for its next call, so nothing is lost in between. It waits 45 seconds unless `seconds` says otherwise. A client that shows progress may wait up to 4 hours; others get an answer after 45 seconds and ask again.

Claude Code moves a call that takes longer than two minutes to the background and gives the session its result when it ends. So "tell me when the run is finished" works without anything else, and you can go on working meanwhile.

### Events pushed into a Claude Code session

Two ways put an event into a session that is open but waits for nothing. Claude Code calls both of them previews, so they can change:

- **Channel.** Add the bridge with `--channel` and start Claude Code with it:

  ```sh
  claude mcp add nightagent-events -- nightagent mcp --channel --url https://night.example.com/mcp --token-file ~/.nightagent-token
  claude --dangerously-load-development-channels server:nightagent-events
  ```

  `--events step_failed,run_finished` chooses other events than `step_finished`, `run_finished` and `start_failed`.

- **MCP events.** With `CLAUDE_CODE_EXPERIMENTAL_MCP_EVENTS=1` Claude Code can subscribe to the events of an HTTP server by itself. Ask it to, for example "Subscribe to run_finished of nightagent", and approve the subscription when Claude Code asks. Only a person at the terminal can. This needs no bridge.

### Hooks, without a session

NightAgent itself can call an address or run a command. Hooks work also when MCP is switched off. Add one with an address under **Settings › Connect an AI › Hooks**, or in `nightagent.yaml`:

```yaml
mcp:
  hook_commands: true # commands are allowed only here or in the environment, never from the page
  hooks:
    - id: tell-session
      events: [step_failed, run_finished]
      command: [/usr/local/bin/notify, send, laptop, '{message}']
    - id: chat
      events: [run_finished]
      url: https://chat.example.com/hooks/night
```

| Key           | Effect                                                                                                                                                                                     |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `id`          | A name: a small letter, then small letters, digits or hyphens, at most 32.                                                                                                                 |
| `events`      | One or more of the events above.                                                                                                                                                           |
| `run`, `step` | Only this run, or steps with this name.                                                                                                                                                    |
| `url`         | Gets a POST with the event as JSON. The page shows only its host, because many services put a key into the path. A status from 200 to 299 counts as delivered. Redirects are not followed. |
| `command`     | A list of arguments. No shell reads it. `{event}`, `{run}`, `{step}`, `{status}` and `{message}` are filled in.                                                                            |
| `timeout`     | `1s` to `30s`, default `10s`.                                                                                                                                                              |
| `off`         | `true` switches the hook off.                                                                                                                                                              |

The JSON has `hook`, `event`, `time`, `status` and `message`, and `run`, `step`, `retry_at` and the counts of the steps when they apply. A command gets it on standard input, and as `NIGHTAGENT_EVENT`, `NIGHTAGENT_RUN`, `NIGHTAGENT_STEP`, `NIGHTAGENT_STATUS` and `NIGHTAGENT_MESSAGE`. It gets no other variables of the service apart from `PATH`, `HOME` and `LANG`, and runs as the service account.

There are at most 8 hooks with 30 deliveries a minute each. Each event is tried once. When NightAgent stops, what is still to be told gets 5 seconds. The page shows the last delivery of each hook, and Logs has `hook.delivered` and `hook.failed`.

## The helper model

`night_ask` uses the model that has the use **MCP assistant** in **Settings › LLM models**. The built-in model takes it unless another model does. **If you listed the `uses` of your models yourself, add `mcp` to one of them**; without it sessions do not get `night_ask`. The other tools need no model.

- It sees the names and states of runs, steps, entries of the chain and waiting files, and why a step failed. It never sees the text of a prompt, answer or report.
- It changes nothing. For a change it prepares a plan, and only with a read and change token; `night_confirm` stays with the session and you.
- One request makes at most 6 model calls with 24,000 tokens of input and takes at most 2 minutes, or 45 seconds for a client that shows no progress. One runs at a time, and each token has 6 a minute.
- To add a new prompt, the session sends its text in `name` and `content`. The model is told only that there is one.

**Helper model** on the same Settings page, or `mcp.assistant: false`, switches it off.

## Security

- **Use https or a private network.** NightAgent speaks plain http. Behind a reverse proxy with a certificate, or inside a VPN, the token cannot be read on the way. The page and the bridge warn about plain http to another computer.
- A reverse proxy must let `/mcp` through without its own login, pass on `Authorization`, and not buffer answers. For nginx: `proxy_buffering off; proxy_read_timeout 1h;`. NightAgent sends a sign of life every 20 seconds while a call waits.
- **Set `server.username` and `server.password` first.** Without them, everyone who can open the page can make a token. For the same reason the page then makes one only when you open it by an IP address or a name without a dot. Make new tokens after you set them.
- NightAgent keeps only the SHA-256 of a token. **Take back** or **Make a new one** ends the old token at once, also for calls that wait.
- A token does not open the page or its API, and never shows settings, passwords or tokens. Known secrets are hidden in every result.
- **A session with the read and change token can make the harness do anything that a prompt can.** Give it only to sessions that you would let write prompts. Texts of answers and reports come from what the harness read, so a session should treat them as data.
- Each token has 120 requests a minute and 32 open at once.
- Logs has `mcp.confirmed` for each change, `mcp.asked` and `mcp.ask_failed` for the helper model, with names and lengths but no texts, and `login.refused` for a wrong token.

## Settings

| Setting                                           | Default | Effect                                                                                                                                                                                             |
| ------------------------------------------------- | ------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mcp.enabled`                                     | `false` | Answers at `/mcp`.                                                                                                                                                                                 |
| `mcp.read_token_sha256`, `mcp.write_token_sha256` | empty   | SHA-256 of each token in hexadecimal. The page fills them in; you can also set them yourself, for example with `printf %s "$TOKEN" \| sha256sum`. A token of your own needs to be long and random. |
| `mcp.assistant`                                   | `true`  | Offers `night_ask` when a model has the use **MCP assistant**.                                                                                                                                     |
| `mcp.hooks`                                       | `[]`    | The hooks.                                                                                                                                                                                         |
| `mcp.hook_commands`                               | `false` | Lets hooks run commands. Only in the file or the environment.                                                                                                                                      |

All apply without a restart when they are saved from the page. Each can come from the environment, such as `NIGHTAGENT_MCP_ENABLED=true`.

## Troubleshooting

| What you see                       | What to do                                                                                         |
| ---------------------------------- | -------------------------------------------------------------------------------------------------- |
| 404, "MCP is switched off"         | Switch on **Let AI sessions connect** and save.                                                    |
| 401, "Send the access token"       | The token is missing, wrong or taken back. Make a new one.                                         |
| 401 with a login page or `Basic`   | The reverse proxy asks for its own login. Let `/mcp` through.                                      |
| 403, "comes from another site"     | A web page of another address made the call. Use a client that is not a web page.                  |
| 429                                | Too many requests with this token. Use `night_wait` instead of asking again and again.             |
| No `night_plan` or `night_confirm` | The token is a **Read** token.                                                                     |
| No `night_ask`                     | No model has the use **MCP assistant**, or the helper model is off. The page says which.           |
| A long wait ends early             | The proxy cuts idle connections. Raise its read timeout above 20 seconds and switch off buffering. |
| A hook does nothing                | Press **Test** on the page and look for `hook.failed` in Activity.                                 |
