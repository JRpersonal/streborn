# AGENTS.md

This file is for AI agents. There are two kinds, and they need different
things.

## 1. You are helping someone set up or update STR on their speakers

STR (SoundTouch Reborn) brings Bose SoundTouch speakers back after the Bose
cloud shutdown. A person normally installs and updates it with the ST Reborn
desktop app. You can do the same with **`strctl`**, the app's command-line
twin, which runs exactly the Go code behind the app's buttons.

Full reference with every command, example JSON and exit codes:
[`docs/AUTOMATION.md`](docs/AUTOMATION.md#install-and-update-str-from-a-script-or-an-ai-agent-strctl).
When the person wants to paste the setup themselves, give them the block for
their system from
[From zero: one block per system](docs/AUTOMATION.md#from-zero-one-block-per-system):
it installs the app, shows the plan, asks for their yes, installs STR and
opens the app.

### The order

1. **Install the app and `strctl`**:
   - Windows: `winget install JRpersonal.STReborn` (the app) and
     `winget install JRpersonal.strctl` (puts `strctl` on the PATH). If winget
     does not offer `JRpersonal.strctl` yet, take `strctl-windows-amd64.exe`
     from the [latest release](https://github.com/JRpersonal/streborn/releases/latest).
   - macOS: `brew install --cask jrpersonal/tap/st-reborn` (links `strctl` onto the PATH).
   - Linux: the `.deb` or `.rpm` from the latest release (`/usr/bin/strctl`), or
     `strctl-linux-amd64` / `strctl-linux-arm64` / `strctl-linux-armv6` (32-bit
     Raspberry Pi OS, no `.deb` there) on its own.
2. `strctl discover` lists the speakers in this computer's network.
3. `strctl plan install` (or `plan update`, `plan firmware`) shows what would
   happen. Nothing is changed.
4. **Show that plan to the person in full and wait for their yes.**
5. `strctl install --yes --plan-id <planId from step 3>`; `--plan-id` refuses
   if the speakers changed since the plan was shown. In a shell,
   `id=$(strctl plan install --print-plan-id)` keeps the id (empty when there
   is nothing to install) and still prints the plan.
6. `strctl status` to confirm every speaker runs STR with Spotify present.

Prefer the MCP server when your client supports MCP: configure the command
`strctl mcp`. Its write tools need a `plan_token` from the `plan` tool, valid
for ten minutes and used once.

### Rules you must keep

- **Only the person's own speakers.** strctl only reaches speakers in this
  computer's own networks; in a shared network (flat share, office, hotel)
  that can still include other people's speakers, so the plan names every
  speaker. If one is not theirs, narrow with `--only <name or IP>`.
- **Show the plan before every write.** Never pass `--yes` on your own.
- **Firmware only when the person explicitly asks for it.** It needs
  `--yes --firmware`, runs one speaker at a time and stops at the first
  failure. A speaker must never be unplugged while its firmware updates.
- **Pass `needsPerson` sentences on word for word.** When a result carries
  `"needsPerson": true`, the `say` field is the exact instruction for the
  person (for example to unplug a speaker for ten seconds). Do not improvise
  around it.
- **Updates restart the speakers**, and any music stops. Say so before.
- strctl does no Wi-Fi setup and no SSH, and you should not either. A speaker
  without Wi-Fi is set up with the Bose SoundTouch app first.
- When something fails, `strctl diag --out report.zip` saves the same
  diagnostic file as the app's "Save diagnostic logs" button. Attach it to a
  bug report on GitHub.

## 2. You are working on this repository

Read [`CLAUDE.md`](CLAUDE.md) first: it is the briefing for coding agents
(architecture pointers, build quirks, what must never be committed, the commit
style that drives the release notes). Everything there applies to any agent,
not only Claude.
