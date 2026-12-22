# au — agent usage in your terminal

`au` shows how much usage you have left on your AI coding agents (Claude Code, Codex, Amp, Gemini CLI, Factory Droid, Cursor), all on one screen. Type `au` in any terminal to see it.

```
 agent usage  fetched 6 agents in 0.8s · 3 connected                    updated 19:18:45

 AGENTS                      ╭───────────────────────────────────────────────────────╮
                             │ ✻ Claude                                              │
› ✻ Claude            ● 92%  │                                                       │
 ──────────────────────────  │ Plan                                      Claude Team │
                             │ ───────────────────────────────────────────────────── │
  ◎ Codex             ● 93%  │ 5h Limit                     ━━━━━━━━━━ 92% remaining │
 ──────────────────────────  │ Resets In                                      4h 41m │
                             │ ───────────────────────────────────────────────────── │
  » Amp          not set up  │ Weekly Limit                 ━━━━━━━━━━ 99% remaining │
 ──────────────────────────  │ Resets In                                     12h 11m │
                             ╰───────────────────────────────────────────────────────╯
  ◆ Cursor           ● 100%  ╭───────────────────────────────────────────────────────╮
 ──────────────────────────  │ Claude                            ● connected · 423ms │
                             │ plan      Claude Team                                 │
 ● plenty — over 50% left    │ source    Keychain                                    │
 ● watch — 20–50% left       │ headroom  92% left on the tightest limit              │
 ● low — under 20% left      │ url       https://claude.ai/settings/usage            │
                             ╰───────────────────────────────────────────────────────╯
↑↓ move   J/K reorder   x hide   h show hidden   r refresh   o open   q quit
```

There's nothing to set up. `au` reads the logins your agents' CLIs already keep on your machine and asks each provider's usage endpoint directly. It has no server and no API keys of its own, and it sends no telemetry.

## Install

Download the prebuilt binary (macOS and Linux, Intel and ARM; about 3 MB, no Go needed):

```sh
mkdir -p ~/.local/bin
curl -fsSL "https://github.com/iraosandeep/agent-usage/releases/latest/download/au_$(uname -s | tr A-Z a-z)_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" | tar -xz -C ~/.local/bin au
```

Make sure `~/.local/bin` is on your `PATH`. Archives and checksums are also on the [releases page](https://github.com/iraosandeep/agent-usage/releases).

### With Go

You need Go 1.26 or newer.

```sh
go install github.com/iraosandeep/agent-usage/cmd/au@latest
```

Make sure `$(go env GOPATH)/bin` (usually `~/go/bin`) is on your `PATH`.

To build from source:

```sh
git clone https://github.com/iraosandeep/agent-usage.git
cd agent-usage
make install        # builds and installs ./cmd/au as `au`
```

## Usage

```sh
au                  # open the dashboard
au claude codex     # only these agents
au --plain          # print a one-shot text summary and exit
au --json           # print results as JSON (for scripts and status bars)
au --all            # include agents you've hidden
au --version        # print the version
```

When stdout isn't a terminal (for example `au | less`), it prints the plain summary automatically.

### Keys

| Key | Action |
| --- | --- |
| `↑` `↓` / `j` `k` / `tab` | move between agents |
| `1`–`9` | jump to an agent |
| `J` / `K` (or `shift+↓` / `shift+↑`) | move the selected agent down / up (saved) |
| `x` | hide the selected agent, or restore it if hidden (saved) |
| `h` | show or hide the hidden agents in the list |
| `r` / `enter` | refresh all agents |
| `R` | refresh only the selected agent |
| `o` | open the agent's usage page in your browser |
| `q` / `esc` | quit |

### Hide and reorder agents

Hide agents you don't use, and put the ones you check most at the top. Changes are saved and apply to every later run. You can make them in the TUI with `x` and `J`/`K`, or from the command line:

```sh
au hide amp gemini           # stop showing and fetching these
au show gemini               # bring one back
au order claude codex        # put these first; the rest follow in default order
au config                    # print the current order and hidden agents
au reset                     # back to defaults
```

Settings live in `~/.config/au/config.json` (or `$XDG_CONFIG_HOME/au/config.json`):

```json
{
  "order": ["claude", "codex", "cursor", "amp", "gemini", "droid"],
  "hidden": ["amp"]
}
```

## Supported agents

| Agent | What you see | Where the login comes from | Log in with |
| --- | --- | --- | --- |
| **Claude** (`claude`) | plan, 5-hour and weekly limits, per-model weekly limits, extra usage | macOS Keychain `Claude Code-credentials`, or `~/.claude/.credentials.json` | `claude` |
| **Codex** (`codex`) | plan, 5-hour and weekly limits, code review limit, credits | `~/.codex/auth.json` (`$CODEX_HOME`) | `codex login` |
| **Amp** (`amp`) | Amp Free, subscription usage, credits | output of `amp usage` | `amp login` |
| **Gemini** (`gemini`) | tier, newest Pro and Flash model quotas | `~/.gemini/oauth_creds.json` | `gemini` (Google login) |
| **Droid** (`droid`) | billing period, standard and premium token allowance | `~/.factory/auth.v2.*` | `droid` |
| **Cursor** (`cursor`) | plan, billing cycle, total/auto/API usage, on-demand spend | Cursor app's `state.vscdb` | sign in to the Cursor app |

The number in the list is the percent left on the **tightest** limit for that agent. For Claude, for example, that's the lower of the 5-hour and weekly windows.

An agent you haven't installed or logged into shows **not set up**, with the command to fix it.

## Things to know

- **`au` only reads your logins.** It never refreshes or rewrites another tool's saved login, because rotating a refresh token could sign that CLI out. If a login has expired, `au` tells you which command to run (for example `codex`) to renew it.
  - The one exception is Gemini: Google refresh tokens don't rotate, so `au` gets a new access token in memory and never saves it.
- **macOS may ask once** to let `au` read the `Claude Code-credentials` Keychain item. Choose *Always Allow*.
- **Cached fallback.** The last good result for each agent is kept in your user cache folder (`~/Library/Caches/au/` on macOS). If a later fetch fails, for example because a provider rate-limits you (HTTP 429), `au` shows the cached numbers marked "cached from Xm ago".
- **Unofficial endpoints.** Most of these usage APIs are the private endpoints the vendors' own apps use. They can change without notice. If an agent suddenly errors, please open an issue.
- **Platform:** built and tested on macOS. Claude (via the file fallback), Codex, Amp, Gemini and Droid should also work on Linux. Cursor and the `o` key currently use macOS paths and commands.

## Adding an agent

Each agent is one file in `internal/provider/`. It's a function that returns a `Result`: a plan, a headline percent, and groups of `Text`/`Bar` rows. Register it in `provider.All()` and the TUI, `--plain` and `--json` output all pick it up.

## Releasing

Push a version tag. GitHub Actions runs GoReleaser, which builds the binaries and publishes the release:

```sh
git tag v0.1.0
git push origin v0.1.0
```

## Credits

`au` started as a terminal take on the [Agent Usage](https://www.raycast.com/thuggyduck/agent-usage) Raycast extension, which documents how each provider's usage endpoint works. The layout is inspired by [devsweep](https://github.com/Sstark97/dev_sweep). Built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) and [Lip Gloss](https://github.com/charmbracelet/lipgloss).

## License

MIT
